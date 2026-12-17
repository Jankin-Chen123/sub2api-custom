package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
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
	Channel     string   `json:"channel"`
	Qualities   []string `json:"qualities"`
	Ratios      []string `json:"ratios"`
	Resolutions []string `json:"resolutions"`
	References  bool     `json:"references"`
	Mask        bool     `json:"mask"`
	// Provider IDs and purchase prices never appear in user-facing options.
	Code   string             `json:"-"`
	Fixed  float64            `json:"-"`
	Prices map[string]float64 `json:"-"`
}
type CangyuanModel struct {
	Model    string            `json:"model"`
	Channels []CangyuanChannel `json:"channels"`
}
type CangyuanCatalogFunc func(context.Context, *APIKey) ([]CangyuanModel, error)

type cyListing struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Signature string  `json:"billing_signature"`
	Ratio     float64 `json:"group_ratio"`
	Price     struct {
		Unit     string  `json:"billing_unit"`
		Currency string  `json:"currency"`
		Input    float64 `json:"input_price"`
		Expr     string  `json:"billing_expr"`
	} `json:"price"`
	Spec struct {
		Capability  string   `json:"capability"`
		Modes       []string `json:"modes"`
		Ratios      []string `json:"aspect_ratios"`
		Qualities   []string `json:"qualities"`
		Resolutions []string `json:"resolutions"`
		References  bool     `json:"supports_image_ref"`
		Mask        bool     `json:"supports_mask"`
	} `json:"spec"`
}

var (
	cySourceID     = regexp.MustCompile(`^ID[0-9]{1,12}$`)
	cyModelID      = regexp.MustCompile(`^gpt-image-[2-9][a-z0-9.-]{0,90}$|^gpt-image-[1-9][0-9]+[a-z0-9.-]{0,89}$`)
	cyLegacySuffix = regexp.MustCompile(`-[124]k$`)
	cyTierPrice    = regexp.MustCompile(`tier\("(1K|2K|4K)( xhigh)?", img_n \* ([0-9]+(?:\.[0-9]+)?)\)`)
)

func isCangyuanBaseModel(model string) bool {
	return cyModelID.MatchString(model) && !cyLegacySuffix.MatchString(model)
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
	switch {
	case l.Name == "网页生图" && (l.Signature == "image:fixed" || l.Signature == "call:fixed"):
		ch.Channel = CangyuanWeb
	case l.Name == "超分专线" && l.Signature == "image:fixed:upscale":
		ch.Channel = CangyuanUpscale
	case l.Name == "三方原生" && (l.Signature == "img:tiered_expr:pixel_native" || l.Signature == "img:tiered_expr:pixel_third_party"):
		ch.Channel = CangyuanNative
	default:
		return ch, false
	}
	if ch.Channel != CangyuanNative {
		if (l.Price.Unit != "per_image" && l.Price.Unit != "per_request") || l.Price.Input <= 0 || l.Price.Expr != "" {
			return ch, false
		}
		ch.Fixed = l.Price.Input
	} else {
		if l.Price.Unit != "per_image" {
			return ch, false
		}
		ch.Prices = map[string]float64{}
		for _, m := range cyTierPrice.FindAllStringSubmatch(l.Price.Expr, -1) {
			price, err := strconv.ParseFloat(m[3], 64)
			if err != nil || price <= 0 {
				return ch, false
			}
			ch.Prices[m[1]+m[2]] = price
		}
		// Reject changes to thresholds or quality semantics until reviewed.
		formula := cyTierPrice.ReplaceAllString(l.Price.Expr, "$1$2")
		const normal = "out_px > 4500000 ? 4K : out_px > 1500000 ? 2K : 1K"
		const premium = `(param("quality") == "xhigh" || param("quality") == "max") ? (out_px > 4500000 ? 4K xhigh : out_px > 1500000 ? 2K xhigh : 1K xhigh) : (` + normal + ")"
		if formula != normal && formula != premium {
			return ch, false
		}
	}
	if ch.Channel != CangyuanWeb {
		for _, q := range l.Spec.Qualities {
			if _, ok := cangyuanFixedImageQualities[q]; ok {
				ch.Qualities = append(ch.Qualities, q)
			}
		}
		for _, r := range l.Spec.Ratios {
			if _, ok := cangyuanFixedImageRatios[r]; ok {
				ch.Ratios = append(ch.Ratios, r)
			}
		}
		ch.Resolutions = l.Spec.Resolutions
		// The upscale listing advertises 4K via size, without a resolutions array.
		if ch.Channel == CangyuanUpscale && len(ch.Resolutions) == 0 {
			ch.Resolutions = []string{"1K", "2K", "4K"}
		}
		if len(ch.Resolutions) == 0 || len(ch.Qualities) == 0 {
			return ch, false
		}
	}
	return ch, true
}

func parseCangyuanCatalog(raw []byte) ([]CangyuanModel, error) {
	var resp struct {
		Success bool `json:"success"`
		Data    []struct {
			Model    string            `json:"model_name"`
			Listings []json.RawMessage `json:"listings"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil || !resp.Success {
		return nil, errors.New("invalid image price catalog")
	}
	var models []CangyuanModel
	for _, m := range resp.Data {
		if !isCangyuanBaseModel(m.Model) {
			continue
		}
		byChannel := make(map[string]CangyuanChannel)
		for _, rawListing := range m.Listings {
			var l cyListing
			if json.Unmarshal(rawListing, &l) != nil {
				continue
			}
			if ch, ok := parseCangyuanListing(l); ok {
				byChannel[ch.Channel] = ch
			}
		}
		entry := CangyuanModel{Model: m.Model}
		for _, name := range []string{CangyuanWeb, CangyuanUpscale, CangyuanNative} {
			if ch, ok := byChannel[name]; ok {
				entry.Channels = append(entry.Channels, ch)
			}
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
	mu     sync.RWMutex
	group  singleflight.Group
	models []CangyuanModel
	until  time.Time
}

var cyPublicCatalog cyCatalogCache

func (c *cyCatalogCache) load(ctx context.Context) ([]CangyuanModel, error) {
	c.mu.RLock()
	models, fresh := c.models, time.Now().Before(c.until)
	c.mu.RUnlock()
	if fresh {
		return models, nil
	}
	result := c.group.DoChan("pricing", func() (any, error) {
		client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Get("https://direct-api.cangyuansuanli.cn/api/pricing")
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, errors.New("image prices unavailable")
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return nil, err
		}
		parsed, err := parseCangyuanCatalog(raw)
		if err == nil {
			c.mu.Lock()
			c.models, c.until = parsed, time.Now().Add(5*time.Minute)
			c.mu.Unlock()
		}
		return parsed, err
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
	ids, err := s.FetchUpstreamSupportedModels(ctx, a)
	if err != nil {
		return nil, err
	}
	models, err := cyPublicCatalog.load(ctx)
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
	out := []CangyuanModel{}
	if len(allowed) == 0 {
		return out, nil
	}
	models, err := cyPublicCatalog.load(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range models {
		if allowed[m.Model] {
			out = append(out, m)
		}
	}
	return out, nil
}

func cangyuanAllowedModels(accounts []Account) map[string]bool {
	allowed := map[string]bool{}
	for i := range accounts {
		a := &accounts[i]
		if !a.IsImageOnly() || !a.IsOpenAIApiKey() || !isOfficialCangyuanBaseURL(a.GetCredential("base_url")) || validateCangyuanImageOnlyCredentials(a.Credentials) != nil {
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
	if req.Mask != "" && !ch.Mask || len(req.Images) > 0 && !ch.References {
		return 0, "", cyRequestError("image_invalid_reference", "reference or mask unsupported by this channel")
	}
	tier := "1K"
	if strings.Contains(req.Size, ":") && !slices.Contains(ch.Ratios, req.Size) {
		return 0, "", cyRequestError("image_invalid_size", "ratio unsupported by this channel")
	}
	if detected, ok := cangyuanPixelTier(req.Size); ok {
		tier = detected
	} else if ch.Channel == CangyuanNative {
		// Without exact dimensions the provider chooses the pixel count.
		tier = "4K"
	}
	if ch.Channel != CangyuanWeb && !slices.Contains(ch.Resolutions, tier) {
		return 0, "", cyRequestError("image_invalid_size", "resolution unsupported by this channel")
	}
	if ch.Fixed > 0 {
		return ch.Fixed, tier, nil
	}
	name := tier
	if (req.Quality == "xhigh" || req.Quality == "max") && len(ch.Prices) > 3 {
		name += " xhigh"
	}
	if ch.Prices[name] <= 0 {
		return 0, "", cyRequestError("image_price_unavailable", "image price unavailable")
	}
	return ch.Prices[name], tier, nil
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
		if req.Size != "" || req.Quality != "" {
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
		for _, ch := range m.Channels {
			if ch.Channel != channel {
				continue
			}
			cost, tier, err := ch.unitCost(*req)
			if err != nil {
				return nil, err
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
			if channel == CangyuanNative {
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

func cangyuanPixelTier(size string) (string, bool) {
	w, h, err := parseCangyuanImageSize(size)
	if err != nil || w <= 0 || h <= 0 {
		return "", false
	}
	pixels := int64(w) * int64(h)
	switch {
	case pixels > 4500000:
		return "4K", true
	case pixels > 1500000:
		return "2K", true
	default:
		return "1K", true
	}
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
	tier, ok := cangyuanPixelTier(imageGenerationStringValue(job.ActualSize))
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
