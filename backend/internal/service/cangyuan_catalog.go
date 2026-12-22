package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"golang.org/x/sync/singleflight"
)

const (
	CangyuanWeb     = "web"
	CangyuanUpscale = "upscale"
	CangyuanNative  = "native"
)

type CangyuanChannel struct {
	Channel       string               `json:"channel"`
	Qualities     []string             `json:"qualities"`
	Ratios        []string             `json:"ratios"`
	Resolutions   []string             `json:"resolutions"`
	References    bool                 `json:"references"`
	Mask          bool                 `json:"mask"`
	Presets       []cySizePreset       `json:"presets,omitempty"`
	Limits        *cangyuanPixelLimits `json:"pixel_limits,omitempty"`
	QualityLimits *cangyuanPixelLimits `json:"premium_pixel_limits,omitempty"`
	MaxReferences int                  `json:"max_references,omitempty"`
	Formats       []string             `json:"formats,omitempty"`
	Transparent   bool                 `json:"transparent,omitempty"`
	// Provider IDs and purchase prices never appear in user-facing options.
	Code          string               `json:"-"`
	Fixed         float64              `json:"-"`
	Prices        map[string]float64   `json:"-"`
	PixelLimits   *cangyuanPixelLimits `json:"-"`
	PremiumLimits *cangyuanPixelLimits `json:"-"`
}
type CangyuanModel struct {
	Model    string            `json:"model"`
	Channels []CangyuanChannel `json:"channels"`
}
type CangyuanCatalogFunc func(context.Context, *APIKey) ([]CangyuanModel, error)

type cySizePreset struct {
	Label string `json:"label"`
	Size  string `json:"size"`
}

func (ch *CangyuanChannel) applySpecs(l cyListing) {
	if ch.References {
		ch.MaxReferences = cangyuanMaxReferenceImages
		if n := l.Spec.MaxReferences; n > 0 {
			ch.MaxReferences = min(ch.MaxReferences, n)
		}
	}
	if ch.Channel == CangyuanWeb {
		return
	}
	for _, tier := range ch.Resolutions {
		ch.Presets = append(ch.Presets, cySizePreset{tier, CangyuanTierSize(tier, "")})
	}
	ch.Limits = ch.PixelLimits
	if ch.Limits == nil {
		ch.Limits = defaultCangyuanPixelLimits()
	}
	ch.QualityLimits = ch.PremiumLimits
	if ch.Channel != CangyuanNative {
		return
	}
	for _, v := range l.Spec.Formats {
		f := strings.ToLower(strings.TrimSpace(v))
		if (f == "png" || f == "jpeg" || f == "webp") && !slices.Contains(ch.Formats, f) {
			ch.Formats = append(ch.Formats, f)
		}
	}
	ch.Transparent = l.Spec.Transparent && (slices.Contains(ch.Formats, "png") || slices.Contains(ch.Formats, "webp"))
}

type cyListing struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Signature string  `json:"billing_signature"`
	Ratio     float64 `json:"group_ratio"`
	Price     struct {
		Unit     string        `json:"billing_unit"`
		Currency string        `json:"currency"`
		Input    float64       `json:"input_price"`
		Expr     string        `json:"billing_expr"`
		Tiers    []cyPriceTier `json:"tiers"`
	} `json:"price"`
	Spec struct {
		Capability    string   `json:"capability"`
		Modes         []string `json:"modes"`
		Ratios        []string `json:"aspect_ratios"`
		Qualities     []string `json:"qualities"`
		Resolutions   []string `json:"resolutions"`
		References    bool     `json:"supports_image_ref"`
		Mask          bool     `json:"supports_mask"`
		Formats       []string `json:"output_formats"`
		Transparent   bool     `json:"transparent_bg"`
		MaxReferences int      `json:"max_reference_images"`
	} `json:"spec"`
}

var (
	cySourceID     = regexp.MustCompile(`^ID[0-9]{1,12}$`)
	cyModelID      = regexp.MustCompile(`^gpt-image-[2-9][a-z0-9.-]{0,90}$|^gpt-image-[1-9][0-9]+[a-z0-9.-]{0,89}$`)
	cyLegacySuffix = regexp.MustCompile(`-[124]k$`)
)

func isCangyuanBaseModel(model string) bool {
	return cyModelID.MatchString(model) && !cyLegacySuffix.MatchString(model)
}

func isThirdPartyListing(name string) bool {
	name = strings.TrimSpace(name)
	return strings.HasPrefix(name, "三方原生") || strings.HasPrefix(name, "第三方原生")
}

// Only the documented fixed and pixel formulas are recognized. Never evaluate
// an upstream expression or accept an unknown/token-priced source as a fallback.
func parseCangyuanListing(l cyListing) (CangyuanChannel, bool) {
	var ch CangyuanChannel
	if !cySourceID.MatchString(l.Code) || l.Spec.Capability != "image" || !slices.Contains(l.Spec.Modes, "t2i") || l.Price.Currency != "USD" || l.Ratio != 1 {
		return ch, false
	}
	ch.Code = l.Code
	ch.References = l.Spec.References
	ch.Mask = l.Spec.Mask
	switch strings.TrimSpace(l.Signature) {
	case "image:fixed", "call:fixed":
		// Unlike the dedicated signatures, fixed pricing also covers unrelated sources.
		if !strings.HasPrefix(strings.TrimSpace(l.Name), "网页") {
			return ch, false
		}
		ch.Channel = CangyuanWeb
	case "image:fixed:upscale":
		ch.Channel = CangyuanUpscale
	default:
		// Names identify third-party supply; the signature describes pricing.
		// Accept new image price profiles only through the restricted parser
		// below. Older catalogs can omit the name on dedicated pixel listings.
		signature := strings.TrimSpace(l.Signature)
		legacy := signature == "img:tiered_expr:pixel_native" || signature == "img:tiered_expr:pixel_third_party"
		unnamedLegacy := legacy && strings.TrimSpace(l.Name) == ""
		if !strings.HasPrefix(signature, "img:tiered_expr:") || (!isThirdPartyListing(l.Name) && !unnamedLegacy) {
			return ch, false
		}
		ch.Channel = CangyuanNative
	}
	if ch.Channel == CangyuanNative {
		if l.Price.Unit != "per_image" || !ch.loadPixelRates(l.Price.Expr, l.Price.Tiers) {
			return ch, false
		}
	} else {
		if (l.Price.Unit != "per_image" && l.Price.Unit != "per_request") || l.Price.Input <= 0 || l.Price.Expr != "" {
			return ch, false
		}
		ch.Fixed = l.Price.Input
	}
	if ch.Channel != CangyuanWeb {
		for _, q := range l.Spec.Qualities {
			q = strings.ToLower(strings.TrimSpace(q))
			if _, ok := cangyuanFixedImageQualities[q]; ok && !slices.Contains(ch.Qualities, q) {
				ch.Qualities = append(ch.Qualities, q)
			}
		}
		for _, r := range l.Spec.Ratios {
			r = strings.TrimSpace(r)
			if _, ok := cangyuanFixedImageRatios[r]; ok && !slices.Contains(ch.Ratios, r) {
				ch.Ratios = append(ch.Ratios, r)
			}
		}
		for _, res := range l.Spec.Resolutions {
			res = strings.ToUpper(strings.TrimSpace(res))
			if CangyuanTierSize(res, "") != "" && !slices.Contains(ch.Resolutions, res) {
				ch.Resolutions = append(ch.Resolutions, res)
			}
		}
		// The upscale listing advertises 4K via size, without a resolutions array.
		if ch.Channel == CangyuanUpscale && len(l.Spec.Resolutions) == 0 {
			ch.Resolutions = []string{"1K", "2K", "4K"}
		}
		if len(ch.Resolutions) == 0 || len(ch.Qualities) == 0 {
			return ch, false
		}
	}
	ch.applySpecs(l)
	return ch, true
}

type cyPriceFeedEntry struct {
	Model    string            `json:"model_name"`
	Listings []json.RawMessage `json:"listings"`
}

func parseCangyuanCatalog(raw []byte) ([]CangyuanModel, error) {
	var resp struct {
		Success bool               `json:"success"`
		Data    []cyPriceFeedEntry `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil || !resp.Success {
		return nil, errors.New("invalid image price catalog")
	}
	var models []CangyuanModel
	for _, m := range resp.Data {
		if !isCangyuanBaseModel(m.Model) {
			continue
		}
		byChannel := make(map[string][]CangyuanChannel)
		for _, rawListing := range m.Listings {
			var l cyListing
			if json.Unmarshal(rawListing, &l) != nil {
				continue
			}
			if ch, ok := parseCangyuanListing(l); ok {
				byChannel[ch.Channel] = append(byChannel[ch.Channel], ch)
			}
		}
		entry := CangyuanModel{Model: m.Model}
		for _, name := range []string{CangyuanWeb, CangyuanUpscale, CangyuanNative} {
			entry.Channels = append(entry.Channels, byChannel[name]...)
		}
		if len(entry.Channels) > 0 {
			models = append(models, entry)
		}
	}
	if len(models) == 0 {
		return nil, errors.New("no supported image prices")
	}
	sort.Slice(models, func(i, j int) bool { return models[i].Model < models[j].Model })
	return models, nil
}

type cyCatalogCache struct {
	repo   SettingRepository
	client *http.Client
	failed bool
	feed   json.RawMessage
	mu     sync.RWMutex
	group  singleflight.Group
	models []CangyuanModel
	until  time.Time
}

var cyPublicCatalog cyCatalogCache

func (c *cyCatalogCache) load(ctx context.Context) ([]CangyuanModel, error) {
	return c.check(ctx, false)
}

func (c *cyCatalogCache) check(ctx context.Context, force bool) ([]CangyuanModel, error) {
	c.mu.RLock()
	models, fresh := c.models, time.Now().Before(c.until)
	c.mu.RUnlock()
	if !force && fresh {
		if len(models) == 0 {
			return nil, errCyPrice
		}
		return models, nil
	}
	result := c.group.DoChan("pricing", func() (any, error) {
		return c.refresh(force)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		models, ok := r.Val.([]CangyuanModel)
		if !ok {
			return nil, errors.New("invalid cached image prices")
		}
		return models, nil
	}
}

// Manual sync asks the actual key for model IDs. Prices and source IDs come
// from the public directory, which alone does not imply access for a key.
func (s *AccountTestService) SyncCangyuanModels(ctx context.Context, a *Account) (*UpstreamModelCatalog, error) {
	if a == nil || !a.IsOpenAIApiKey() || !isOfficialCangyuanBaseURL(a.GetCredential("base_url")) {
		return nil, errors.New("invalid Cangyuan account")
	}
	ids, err := s.fetchCangyuanModelIDs(ctx, a)
	if err != nil {
		return nil, err
	}
	models, err := s.settingService.cyPrices().load(ctx)
	if err != nil {
		return nil, err
	}
	result := &UpstreamModelCatalog{Models: []string{}, DiscoverySource: "upstream"}
	for _, m := range models {
		if slices.Contains(ids, m.Model) {
			result.Models = append(result.Models, m.Model)
		}
	}
	return result, nil
}

func (s *OpenAIGatewayService) CangyuanCatalogForKey(ctx context.Context, key *APIKey) ([]CangyuanModel, error) {
	group := codexDedicatedImageGroupID(key)
	if s == nil || s.accountRepo == nil || group == nil || *group <= 0 {
		return nil, errors.New("image group unavailable")
	}
	accounts, err := s.accountRepo.ListSchedulableByGroupIDAndPlatform(ctx, *group, PlatformOpenAI)
	if err != nil {
		return nil, err
	}
	allowed := cangyuanAllowedModels(accounts)
	if len(allowed) == 0 {
		return []CangyuanModel{}, nil
	}
	models, err := s.settingService.cyPrices().load(ctx)
	if err != nil {
		return nil, err
	}
	return s.cyRoutes().catalogForAccounts(ctx, accounts, models, group)
}

func cangyuanAllowedModels(accounts []Account) map[string]bool {
	allowed := map[string]bool{}
	for i := range accounts {
		a := &accounts[i]
		if !cySupportedAccount(a) {
			continue
		}
		for from, to := range a.GetModelMapping() {
			if from == to && isCangyuanBaseModel(from) {
				allowed[from] = true
			}
		}
	}
	return allowed
}

func cyRequestError(code, message string) error {
	return &CangyuanAdapterError{Code: code, HTTPStatus: 400, Err: errors.New(message)}
}

func (ch CangyuanChannel) unitCost(req CangyuanImageRequest) (float64, string, error) {
	if ch.Channel == CangyuanWeb && (req.Size != "" || req.Quality != "") {
		return 0, "", cyRequestError("image_invalid_channel", "web generation uses automatic size and quality")
	}
	if req.Quality != "" && !slices.Contains(ch.Qualities, req.Quality) {
		return 0, "", cyRequestError("image_invalid_quality", "quality unsupported by this channel")
	}
	if (req.OutputFormat != "" && !slices.Contains(ch.Formats, req.OutputFormat)) || (req.Background != "" && !ch.Transparent) {
		return 0, "", cyRequestError("image_option_not_supported", "output format or background unavailable on this channel")
	}
	if ch.MaxReferences > 0 && len(req.Images) > ch.MaxReferences && len(uniqueCangyuanImageReferences(req.Images)) > ch.MaxReferences {
		return 0, "", cyRequestError("image_invalid_reference", "too many reference images for this source")
	}
	if req.Mask != "" && !ch.Mask || len(req.Images) > 0 && !ch.References {
		return 0, "", cyRequestError("image_invalid_reference", "reference or mask unsupported by this channel")
	}
	tier := "1K"
	if strings.Contains(req.Size, ":") && !slices.Contains(ch.Ratios, req.Size) {
		return 0, "", cyRequestError("image_invalid_size", "ratio unsupported by this channel")
	}
	if detected, ok := ch.pixelLimits(req.Quality).tier(req.Size); ok {
		tier = detected
	} else if ch.Channel == CangyuanNative && len(ch.Resolutions) > 0 {
		// The catalog normalizes these to 1K, 2K or 4K in provider order.
		// Reserve the highest available tier when the provider chooses the size.
		tier = slices.Max(ch.Resolutions)
	}
	if ch.Channel != CangyuanWeb && !slices.Contains(ch.Resolutions, tier) {
		return 0, "", cyRequestError("image_invalid_size", "resolution unsupported by this channel")
	}
	if ch.Fixed > 0 {
		return ch.Fixed, tier, nil
	}
	price := ch.Prices[tier]
	if isCangyuanPremium(req.Quality) {
		if premium, ok := ch.Prices[tier+" xhigh"]; ok || ch.PremiumLimits != nil {
			price = premium
		}
	}
	if price <= 0 {
		return 0, "", cyRequestError("image_price_unavailable", "image price unavailable")
	}
	return price, tier, nil
}

// Quote and pin the source together before reserving funds. The worker
// receives the same selection in the encrypted job payload.
func (s *OpenAIGatewayService) QuoteCangyuan(ctx context.Context, load CangyuanCatalogFunc, key *APIKey, req *CangyuanImageRequest, channel string, cfg *config.Config) (*DedicatedImageCostEstimate, error) {
	if s == nil || load == nil {
		return nil, &CangyuanAdapterError{Code: "image_price_unavailable", HTTPStatus: 503, Err: errors.New("image catalog unavailable")}
	}
	models, err := load(ctx, key)
	if err != nil {
		return nil, &CangyuanAdapterError{Code: "image_price_unavailable", HTTPStatus: 503, Err: errors.New("image catalog unavailable")}
	}
	policy, err := s.imagePricePolicy(ctx, key, cfg)
	if err != nil {
		return nil, &CangyuanAdapterError{Code: "image_price_unavailable", HTTPStatus: 503, Err: errors.New("image prices unavailable")}
	}
	return pinCangyuanQuote(models, req, channel, policy)
}

func pinCangyuanQuote(models []CangyuanModel, req *CangyuanImageRequest, channel string, policy cangyuanPricePolicy) (*DedicatedImageCostEstimate, error) {
	implicit := req.Model == ""
	if implicit {
		// Normalize geometry before choosing a model. Never substitute a model
		// the caller explicitly named, or switch channels to satisfy a request.
		req.Model = CangyuanImageBaseModel
	}
	normalized, err := NormalizeCangyuanImageRequest(*req)
	if err != nil {
		return nil, err
	}
	*req = normalized
	if tier, legacy := CangyuanImageModelTier(req.Model); legacy {
		req.Size = CangyuanTierSize(tier, req.Size)
		req.Model = cangyuanBaseModel(req.Model)
	}
	if channel == "" {
		channel = CangyuanWeb
		if req.Size != "" || req.Quality != "" || req.OutputFormat != "" || req.Background != "" {
			channel = CangyuanNative
		}
	}
	if implicit {
		best := math.Inf(1)
		req.Model = ""
		for _, m := range models {
			for _, ch := range m.Channels {
				if ch.Channel != channel {
					continue
				}
				cost, _, e := ch.unitCost(*req)
				if e != nil {
					continue
				}
				if cost < best || (cost == best && m.Model == CangyuanImageBaseModel) {
					best = cost
					req.Model = m.Model
				}
			}
		}
		if req.Model == "" {
			return nil, cyRequestError("image_model_not_allowed", "no synced model supports the requested image options")
		}
	}
	for _, m := range models {
		if m.Model != req.Model {
			continue
		}
		// Honor supplier order within the selected channel. Only skip incompatible
		// specifications before quoting. Never retry a paid submission elsewhere.
		var unsupported error
		for _, ch := range m.Channels {
			if ch.Channel != channel {
				continue
			}
			cost, tier, err := ch.unitCost(*req)
			if err != nil {
				if unsupported == nil {
					unsupported = err
				}
				continue
			}
			if !cySourceID.MatchString(ch.Code) {
				return nil, cyRequestError("image_invalid_channel", "invalid image source")
			}
			quote, err := policy.quote(req, channel, tier, cost)
			if err != nil {
				return nil, err
			}
			req.SourceID, req.Channel = ch.Code, ch.Channel
			req.TierQuotes = nil
			req.PixelLimits = nil
			if channel == CangyuanNative {
				req.PixelLimits = ch.pixelLimits(req.Quality)
				req.TierQuotes = make(map[string]DedicatedImageCostEstimate)
				for _, candidate := range []string{"1K", "2K", "4K"} {
					variant := *req
					variant.Size = CangyuanTierSize(candidate, "")
					unit, _, e := ch.unitCost(variant)
					if e != nil {
						continue
					}
					if policy.billing != nil {
						// Group tiers use the longest edge, while Cangyuan bills by area.
						// Keep both dimensions in the snapshot for non-square results.
						for _, edge := range []string{"1K", "2K", "4K"} {
							variant.Size = CangyuanTierSize(edge, "")
							if alternative, e := policy.quote(&variant, channel, candidate, unit); e == nil {
								req.TierQuotes[edge+"/"+candidate] = *alternative
							}
						}
					} else if alternative, e := policy.quote(&variant, channel, candidate, unit); e == nil {
						req.TierQuotes[candidate] = *alternative
					}
				}
			}
			return quote, nil
		}
		if unsupported != nil {
			return nil, unsupported
		}
		return nil, cyRequestError("image_invalid_channel", "image channel unavailable")
	}
	return nil, cyRequestError("image_model_not_allowed", "sync the image model for this group first")
}

func cangyuanMarkup(cfg *config.Config, channel string, cost float64) float64 {
	var p config.CangyuanMarkups
	if cfg != nil {
		p = cfg.DedicatedImage.Markups
	}
	switch {
	case channel == CangyuanWeb:
		return defaultMarkup(p.Web, 3)
	case channel == CangyuanUpscale:
		return defaultMarkup(p.Upscale, 2.4)
	case cost <= 0.25:
		return defaultMarkup(p.Native, 1.4)
	default:
		return defaultMarkup(p.Premium, 1.2)
	}
}
func defaultMarkup(v, fallback float64) float64 {
	if v == 0 {
		return fallback
	}
	return v
}

func cangyuanTierQuote(cfg *config.Config, channel, tier string, cost float64) (*DedicatedImageCostEstimate, error) {
	factor := cangyuanMarkup(cfg, channel, cost)
	total := math.Max(cost, math.Round(cost*factor*1e6)/1e6)
	if factor < 1 || cost <= 0 || math.IsNaN(total) || math.IsInf(total, 0) {
		return nil, cyRequestError("image_price_unavailable", "invalid image pricing configuration")
	}
	return &DedicatedImageCostEstimate{BaseCost: cost, RateMultiplier: factor, ActualCost: total, Tier: tier}, nil
}

// Use the original price snapshot, even if the catalog changes while queued.
// The accepted quote caps the charge. Capture returns any unused balance hold.
func cangyuanSettlementJob(job *ImageGenerationJob, payload *ImageGenerationPayload) *ImageGenerationJob {
	if payload == nil || len(payload.TierQuotes) == 0 {
		return job
	}
	tier, ok := payload.PixelLimits.tier(imageGenerationStringValue(job.ActualSize))
	quote, exists := payload.TierQuotes[tier]
	if !exists && ok {
		edge, _ := ClassifyImageBillingTier(imageGenerationStringValue(job.ActualSize))
		quote, exists = payload.TierQuotes[edge+"/"+tier]
	}
	if !ok || !exists || quote.ActualCost <= 0 || quote.ActualCost >= job.EstimatedCost {
		return job
	}
	settled := *job
	if settled.HeldCost <= 0 && settled.BillingType != BillingTypeSubscription {
		settled.HeldCost = job.EstimatedCost
	}
	settled.EstimatedCost, settled.BaseCost, settled.RateMultiplier = quote.ActualCost, quote.BaseCost, quote.RateMultiplier
	return &settled
}
