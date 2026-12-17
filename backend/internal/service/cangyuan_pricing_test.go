package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type imagePricingRepo struct {
	SettingRepository
	raw  string
	fail bool
}

func (r *imagePricingRepo) GetValue(_ context.Context, key string) (string, error) {
	if r.fail {
		return "", errors.New("settings offline")
	}
	if r.raw == "" || key != SettingKeyCangyuanPricing {
		return "", ErrSettingNotFound
	}
	return r.raw, nil
}
func (r *imagePricingRepo) Set(_ context.Context, key, value string) error {
	if key != SettingKeyCangyuanPricing {
		return errors.New("wrong key")
	}
	r.raw = value
	return nil
}

func TestCangyuanImagePricingModesAndPersistence(t *testing.T) {
	ctx := context.Background()
	repo := &imagePricingRepo{}
	service := NewSettingService(repo, nil)
	gateway := &OpenAIGatewayService{settingService: service, billingService: NewBillingService(nil, nil)}
	groupID := int64(8)
	price := .25
	key := &APIKey{UserID: 1, GroupID: &groupID, Group: &Group{ID: groupID, RateMultiplier: 2, ImagePrice4K: &price, ImageRateIndependent: true, ImageRateMultiplier: 3}}
	models, _ := testImageCatalog(ctx, key)
	rows, err := cangyuanPriceRows(models, nil)
	require.NoError(t, err)
	p, err := service.loadCangyuanPricing(ctx)
	require.NoError(t, err)
	view := &CangyuanPricingView{Settings: p, Rows: rows}
	p.Prices["gpt-image-2/native/4K/premium"] = .51
	p.Prices["gpt-image-2/native/1K/premium"] = .4
	p.Prices["gpt-image-2/web"] = .04
	require.NoError(t, p.validate())
	require.NoError(t, service.saveCangyuanPricing(ctx, p, view))
	quote := func(req *CangyuanImageRequest) float64 {
		q, err := gateway.QuoteCangyuan(ctx, testImageCatalog, key, req, "", nil)
		require.NoError(t, err)
		return q.ActualCost
	}
	req := CangyuanImageRequest{Model: CangyuanImageBaseModel, Size: "3840x2160", Quality: "max"}
	require.Equal(t, .51, quote(&req))
	require.Equal(t, .4, req.TierQuotes["1K"].ActualCost)
	require.Equal(t, .04, quote(&CangyuanImageRequest{Model: CangyuanImageBaseModel}))
	require.Equal(t, .252, quote(&CangyuanImageRequest{Model: CangyuanImageBaseModel, Size: "3840x2160", Quality: "high"}))
	p.GroupModes[groupID] = ImagePricingGroup
	require.NoError(t, service.saveCangyuanPricing(ctx, p, view))
	require.Equal(t, .75, quote(&req))
	key.Group.ImageRateIndependent = false
	require.Equal(t, .5, quote(&req))
	price2K := .22
	key.Group.ImagePrice2K = &price2K
	require.Equal(t, .5, quote(&req))
	job := &ImageGenerationJob{EstimatedCost: .5, ActualSize: stringPointer("1280x720")}
	settled := cangyuanSettlementJob(job, &ImageGenerationPayload{TierQuotes: req.TierQuotes})
	require.Equal(t, .44, settled.EstimatedCost)
	require.Equal(t, .28, settled.BaseCost)
	key.Group.RateMultiplier = .1
	_, err = gateway.QuoteCangyuan(ctx, testImageCatalog, key, &req, "", nil)
	require.Error(t, err)
	p.DefaultMode = ImagePricingGroup
	p.GroupModes[groupID] = ImagePricingSystem
	require.NoError(t, service.saveCangyuanPricing(ctx, p, view))
	require.Equal(t, .51, quote(&req))
	// Existing jobs retain the previous quote when settings change.
	snapshot := req.TierQuotes
	p.Prices["gpt-image-2/native/1K/premium"] = .41
	require.NoError(t, service.saveCangyuanPricing(ctx, p, view))
	require.Equal(t, .51, quote(&req))
	require.Equal(t, .41, req.TierQuotes["1K"].ActualCost)
	require.Equal(t, .4, snapshot["1K"].ActualCost)
	repo.fail = true
	_, err = gateway.QuoteCangyuan(ctx, testImageCatalog, key, &req, "", nil)
	require.Error(t, err)
}

func TestCangyuanImagePricingRejectsUnsafeOverrides(t *testing.T) {
	ctx := context.Background()
	repo := &imagePricingRepo{}
	service := NewSettingService(repo, nil)
	p := defaultCangyuanPricing()
	p.DefaultMode = "invalid"
	require.Error(t, p.validate())
	p.DefaultMode = ImagePricingSystem
	p.GroupModes[-1] = ImagePricingSystem
	require.Error(t, p.validate())
	delete(p.GroupModes, -1)
	for _, price := range []float64{0, -1, .00000001, 1e8} {
		p.Prices["gpt-image-2/web"] = price
		require.Error(t, p.validate())
	}
	p.Prices["gpt-image-2/web"] = .009
	view := &CangyuanPricingView{Settings: defaultCangyuanPricing(), Rows: []CangyuanPriceRow{{Key: "gpt-image-2/web", Cost: .01}}}
	require.Error(t, service.saveCangyuanPricing(ctx, p, view))
	require.Empty(t, repo.raw)
	policy := cangyuanPricePolicy{settings: p}
	_, err := policy.quote(&CangyuanImageRequest{Model: CangyuanImageBaseModel}, "web", "1K", .01)
	require.Error(t, err)
	p.Prices["gpt-image-2/official"] = 1
	require.Error(t, p.validate())
}
