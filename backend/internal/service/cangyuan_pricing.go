package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	SettingKeyCangyuanPricing = "cangyuan_image_pricing"
	ImagePricingSystem        = "system"
	ImagePricingGroup         = "group"
)

// Prices are final balance amounts per image. A missing price is automatic.
type CangyuanPricing struct {
	DefaultMode string             `json:"default_mode"`
	GroupModes  map[int64]string   `json:"group_modes"`
	Prices      map[string]float64 `json:"prices"`
}

type cyPriceVariant struct {
	Cost      float64 `json:"cost"`
	Automatic float64 `json:"automatic"`
}

type CangyuanPriceRow struct {
	Variants  []cyPriceVariant `json:"variants,omitempty"`
	Key       string           `json:"key"`
	Model     string           `json:"model"`
	Channel   string           `json:"channel"`
	Tier      string           `json:"tier"`
	Premium   bool             `json:"premium"`
	Cost      float64          `json:"cost"`
	Automatic float64          `json:"automatic"`
}

type CangyuanPricingView struct {
	Settings CangyuanPricing    `json:"settings"`
	Rows     []CangyuanPriceRow `json:"rows"`
}

func defaultCangyuanPricing() CangyuanPricing {
	return CangyuanPricing{DefaultMode: ImagePricingSystem, GroupModes: map[int64]string{}, Prices: map[string]float64{}}
}

func (p CangyuanPricing) mode(key *APIKey) string {
	if id := codexDedicatedImageGroupID(key); id != nil && p.GroupModes[*id] != "" {
		return p.GroupModes[*id]
	}
	return p.DefaultMode
}

func (p CangyuanPricing) validate() error {
	validMode := func(mode string) bool { return mode == ImagePricingSystem || mode == ImagePricingGroup }
	if !validMode(p.DefaultMode) || p.GroupModes == nil || p.Prices == nil || len(p.GroupModes) > 10000 || len(p.Prices) > 10000 {
		return errors.New("invalid image pricing settings")
	}
	for id, mode := range p.GroupModes {
		if id <= 0 || !validMode(mode) {
			return errors.New("invalid group pricing mode")
		}
	}
	for key, price := range p.Prices {
		model, suffix, ok := strings.Cut(key, "/")
		if !ok || !isCangyuanBaseModel(model) || !slices.Contains([]string{"web", "upscale", "native/1K", "native/2K", "native/4K", "native/1K/premium", "native/2K/premium", "native/4K/premium"}, suffix) {
			return errors.New("invalid image price key")
		}
		if price <= 0 || price > 1e6 || math.IsNaN(price) || math.IsInf(price, 0) || math.Round(price*1e6)/1e6 != price {
			return errors.New("enter a positive price with at most six decimal places")
		}
	}
	return nil
}

// Read once per quote so changes propagate to other instances without an
// invalidation window. Queued jobs keep their own immutable tier snapshots.
func (s *SettingService) loadCangyuanPricing(ctx context.Context) (CangyuanPricing, error) {
	p := defaultCangyuanPricing()
	if s == nil || s.settingRepo == nil {
		return p, errors.New("image pricing settings unavailable")
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyCangyuanPricing)
	if errors.Is(err, ErrSettingNotFound) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	p = CangyuanPricing{}
	if err = json.Unmarshal([]byte(raw), &p); err != nil {
		return p, err
	}
	return p, p.validate()
}

func cangyuanPriceKey(model, channel, tier, quality string) string {
	key := model + "/" + channel
	if channel == CangyuanNative {
		key += "/" + tier
		if isCangyuanPremium(quality) {
			key += "/premium"
		}
	}
	return key
}

func cangyuanPriceRows(models []CangyuanModel, cfg *config.Config) ([]CangyuanPriceRow, error) {
	rows := []CangyuanPriceRow{}
	index := map[string]int{}
	for _, m := range models {
		for _, ch := range m.Channels {
			tiers := []string{""}
			if ch.Channel == CangyuanNative {
				tiers = ch.Resolutions
			}
			qualities := []string{""}
			if ch.Channel == CangyuanNative {
				if slices.Contains(ch.Qualities, "max") {
					qualities = append(qualities, "max")
				} else if slices.Contains(ch.Qualities, "xhigh") {
					qualities = append(qualities, "xhigh")
				}
			}
			for _, quality := range qualities {
				for _, tier := range tiers {
					cost := ch.Fixed
					if ch.Channel == CangyuanNative {
						var err error
						cost, _, err = ch.unitCost(CangyuanImageRequest{Size: CangyuanTierSize(tier, ""), Quality: quality})
						if err != nil {
							return nil, err
						}
					}
					quote, err := cangyuanTierQuote(cfg, ch.Channel, tier, cost)
					if err != nil {
						return nil, err
					}
					row := CangyuanPriceRow{Key: cangyuanPriceKey(m.Model, ch.Channel, tier, quality), Model: m.Model, Channel: ch.Channel, Tier: tier, Premium: quality != "", Cost: cost, Automatic: quote.ActualCost}
					// Multiple sources can share a single system selling price.
					// Use the highest purchase cost as the safe override floor.
					if i, ok := index[row.Key]; ok {
						current := &rows[i]
						if current.Cost == row.Cost {
							continue
						}
						if len(current.Variants) == 0 {
							current.Variants = []cyPriceVariant{{Cost: current.Cost, Automatic: current.Automatic}}
						}
						variant := cyPriceVariant{Cost: cost, Automatic: quote.ActualCost}
						if !slices.Contains(current.Variants, variant) {
							current.Variants = append(current.Variants, variant)
						}
						if current.Cost < row.Cost {
							current.Cost, current.Automatic = row.Cost, row.Automatic
						}
					} else {
						index[row.Key] = len(rows)
						rows = append(rows, row)
					}
				}
			}
		}
	}
	return rows, nil
}

func (s *SettingService) CangyuanPricingView(ctx context.Context) (*CangyuanPricingView, error) {
	p, err := s.loadCangyuanPricing(ctx)
	if err != nil {
		return nil, err
	}
	models, err := s.cyPrices().load(ctx)
	if err != nil {
		return nil, err
	}
	// Use the same authorized listings as actual quotes. A disabled upstream
	// source must never set the floor for a manual price.
	if r := s.cyRoutes; r != nil && r.accounts != nil {
		accounts, e := r.accounts.FindByExtraField(ctx, AccountPurposeExtraKey, AccountPurposeImageOnly)
		if e != nil {
			return nil, e
		}
		if len(accounts) > 0 {
			models, e = r.forGroup(ctx, accounts, models)
			if e != nil {
				return nil, e
			}
		}
	}
	rows, err := cangyuanPriceRows(models, s.cfg)
	if err != nil {
		return nil, err
	}
	return &CangyuanPricingView{Settings: p, Rows: rows}, nil
}

func (s *SettingService) UpdateCangyuanPricing(ctx context.Context, p CangyuanPricing) (*CangyuanPricingView, error) {
	if err := p.validate(); err != nil {
		return nil, infraerrors.BadRequest("INVALID_IMAGE_PRICING", err.Error())
	}
	view, err := s.CangyuanPricingView(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.saveCangyuanPricing(ctx, p, view); err != nil {
		return nil, err
	}
	view.Settings = p
	return view, nil
}

func (s *SettingService) saveCangyuanPricing(ctx context.Context, p CangyuanPricing, view *CangyuanPricingView) error {
	costs := map[string]float64{}
	for _, row := range view.Rows {
		costs[row.Key] = row.Cost
	}
	for key, value := range p.Prices {
		cost, ok := costs[key]
		// Allow unchanged overrides for temporarily absent models to survive a save.
		if !ok && view.Settings.Prices[key] == value {
			continue
		}
		if !ok || value < cost {
			return infraerrors.BadRequest("INVALID_IMAGE_PRICE", "unknown price or price below the current upstream cost: "+key)
		}
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.settingRepo.Set(ctx, SettingKeyCangyuanPricing, string(raw))
}

type cangyuanPricePolicy struct {
	settings        CangyuanPricing
	groupPrices     *ImagePriceConfig
	groupMultiplier float64
	billing         *BillingService
	cfg             *config.Config
}

func (s *OpenAIGatewayService) imagePricePolicy(ctx context.Context, key *APIKey, cfg *config.Config) (cangyuanPricePolicy, error) {
	policy := cangyuanPricePolicy{settings: defaultCangyuanPricing(), cfg: cfg}
	if s.settingService == nil {
		return policy, nil
	}
	p, err := s.settingService.loadCangyuanPricing(ctx)
	if err != nil {
		return policy, err
	}
	policy.settings = p
	if p.mode(key) == ImagePricingGroup {
		if key == nil || key.Group == nil || s.billingService == nil {
			return policy, errors.New("group image prices unavailable")
		}
		policy.billing = s.billingService
		policy.groupPrices = imagePriceConfigFromAPIKey(key)
		rate := s.userGroupRateResolver.Resolve(ctx, key.UserID, key.Group.ID, key.Group.RateMultiplier)
		policy.groupMultiplier = resolveImageRateMultiplier(key, rate)
	}
	return policy, nil
}

func (p cangyuanPricePolicy) quote(req *CangyuanImageRequest, channel, tier string, cost float64) (*DedicatedImageCostEstimate, error) {
	var total float64
	if p.billing != nil {
		groupTier := tier
		if _, _, err := parseCangyuanImageSize(req.Size); err == nil {
			groupTier = CangyuanRequestTier(req.Model, req.Size)
		}
		total = p.billing.CalculateImageCost(req.Model, groupTier, 1, p.groupPrices, p.groupMultiplier).ActualCost
		tier = groupTier
	} else if value, ok := p.settings.Prices[cangyuanPriceKey(req.Model, channel, tier, req.Quality)]; ok {
		total = value
	} else {
		return cangyuanTierQuote(p.cfg, channel, tier, cost)
	}
	total = math.Round(total*1e6) / 1e6
	if total < cost || total <= 0 || math.IsNaN(total) || math.IsInf(total, 0) {
		return nil, &CangyuanAdapterError{Code: "image_price_unavailable", HTTPStatus: 503, Err: errors.New("image price needs administrator review")}
	}
	// Accounting uses the purchase cost and the effective sale/cost ratio.
	return &DedicatedImageCostEstimate{BaseCost: cost, RateMultiplier: total / cost, ActualCost: total, Tier: tier}, nil
}
