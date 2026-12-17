package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func testImageCatalog(context.Context, *APIKey) ([]CangyuanModel, error) {
	var models []CangyuanModel
	for name, id := range map[string]string{"gpt-image-2": "ID13321", "gpt-image-2.5-flare": "ID51091", "gpt-image-2.5-sunburst": "ID35965", "gpt-image-2.6-flare": "ID47305", "gpt-image-2.6-sunburst": "ID97900", "gpt-image-7-new": "ID777"} {
		native := CangyuanChannel{Channel: CangyuanNative, Code: id, Resolutions: []string{"1K", "2K", "4K"}, Ratios: []string{"16:9", "1:1"}, Qualities: []string{"low", "medium", "high", "max", "xhigh"}, Mask: true, References: true, Prices: map[string]float64{"1K": .14, "2K": .16, "4K": .18, "1K xhigh": .28, "2K xhigh": .32, "4K xhigh": .36}}
		up := native
		up.Channel = CangyuanUpscale
		up.Code = "ID888"
		up.Fixed = .015
		models = append(models, CangyuanModel{Model: name, Channels: []CangyuanChannel{{Channel: CangyuanWeb, Code: "ID999", Fixed: .01, References: true, Mask: true}, up, native}})
	}
	return models, nil
}
func TestCangyuanImageBaseModelScheduling(t *testing.T) {
	a := imageOnlyTestAccount()
	for _, mapping := range []any{nil, map[string]any{}, map[string]any{"*": "gpt-image-2"}, map[string]any{"gpt-image-2": "gpt-image-2-1k"}, map[string]any{"gpt-image-2-1k": "gpt-image-2-1k"}} {
		a.Credentials["model_mapping"] = mapping
		_, err := NormalizeAccountPurposeExtra(a.Platform, a.Type, a.Credentials, a.Extra)
		require.Error(t, err)
	}
	a.Credentials["model_mapping"] = map[string]any{"gpt-image-7-new": "gpt-image-7-new"}
	_, err := NormalizeAccountPurposeExtra(a.Platform, a.Type, a.Credentials, a.Extra)
	require.NoError(t, err)
	require.True(t, a.IsModelSupported("gpt-image-7-new"))
	require.False(t, a.IsModelSupported("gpt-image-2"))
	require.False(t, a.IsModelSupported("gpt-image-7-new@ID123"))
}
func TestCangyuanPinnedQuotes(t *testing.T) {
	for _, tc := range []struct {
		channel, size, quality, source string
		price                          float64
	}{
		{"", "", "", "ID999", .03}, {"upscale", "3840x2160", "max", "ID888", .036}, {"", "1024x1024", "high", "ID777", .196}, {"native", "3840x2160", "max", "ID777", .432}, {"web", "1024x1024", "", "", 0}, {"official", "", "", "", 0}, {"native", "1024x1024", "unknown", "", 0},
	} {
		req := CangyuanImageRequest{Model: "gpt-image-7-new", Size: tc.size, Quality: tc.quality}
		quote, err := (&OpenAIGatewayService{}).QuoteCangyuan(context.Background(), testImageCatalog, nil, &req, tc.channel, nil)
		if tc.price == 0 {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, tc.price, quote.ActualCost)
		require.Equal(t, tc.source, req.SourceID)
	}
}

func TestCodexDedicatedImageBaseModelWire(t *testing.T) {
	for _, tc := range []struct{ name, model, size, ratio, resolution, quality, wireModel, wireSize, wireQuality, tier string }{
		{"defaults", "", "", "", "", "", "gpt-image-2@ID999", "", "", "1K"},
		{"auto", "gpt-image-2", "auto", "", "", "auto", "gpt-image-2@ID999", "", "", "1K"},
		{"explicit", "gpt-image-2.6-sunburst", "3840x2160", "16:9", "4K", "max", "gpt-image-2.6-sunburst@ID97900", "3840x2160", "max", "4K"},
		{"tier only", "", "4K", "", "", "", "gpt-image-2@ID13321", "3840x2160", "", "4K"},
		{"portrait", "gpt-image-2.6-flare", "", "9:16", "4K", "", "gpt-image-2.6-flare@ID47305", "2160x3840", "", "4K"},
		{"quality only", "gpt-image-2.5-flare", "", "", "", "high", "gpt-image-2.5-flare@ID51091", "", "high", "1K"},
		{"legacy", "gpt-image-2.5-sunburst-2k", "", "", "", "", "gpt-image-2.5-sunburst@ID35965", "2048x2048", "", "2K"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := &codexDedicatedImagePlan{Model: tc.model, Prompt: "a lighthouse", Size: tc.size, AspectRatio: tc.ratio, Resolution: tc.resolution, Quality: tc.quality}
			require.NoError(t, normalizeAndValidateCodexDedicatedImagePlan(plan))
			size := codexDedicatedImagePlanSize(plan)
			require.Equal(t, tc.tier, imageGenerationJobBillingTier(&ImageGenerationJob{PublicModel: plan.Model, RequestedSize: &size}))
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "https://direct-api.cangyuansuanli.cn/v1/images/generations", r.URL.String())
				var wire map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&wire))
				expected := map[string]any{"model": tc.wireModel, "prompt": plan.Prompt, "n": float64(1), "async": true, "response_format": "url"}
				if tc.wireSize != "" {
					expected["size"] = tc.wireSize
				}
				if tc.wireQuality != "" {
					expected["quality"] = tc.wireQuality
				}
				require.Equal(t, expected, wire)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"task_new","status":"pending"}`))}, nil
			})}
			adapter, err := NewCangyuanImageAdapterFromAccount(imageOnlyTestAccount(), client)
			require.NoError(t, err)
			adapter.catalog = testImageCatalog
			result, err := adapter.SubmitGeneration(context.Background(), CangyuanImageRequest{Model: plan.Model, Prompt: plan.Prompt, N: 1, Size: size, Quality: plan.Quality})
			require.NoError(t, err)
			require.Equal(t, "task_new", result.UpstreamTaskID)
		})
	}
}

func TestCangyuanLowerDeliveredTierReleasesRemainder(t *testing.T) {
	req := CangyuanImageRequest{Model: "gpt-image-7-new", Quality: "high"}
	quote, err := (&OpenAIGatewayService{}).QuoteCangyuan(context.Background(), testImageCatalog, nil, &req, "", nil)
	require.NoError(t, err)
	require.Equal(t, .252, quote.ActualCost)
	job := &ImageGenerationJob{EstimatedCost: quote.ActualCost, ActualSize: stringPointer("1024x1024")}
	payload := &ImageGenerationPayload{TierQuotes: req.TierQuotes}
	settled := cangyuanSettlementJob(job, payload)
	require.Equal(t, .196, settled.EstimatedCost)
	require.Equal(t, .252, settled.HeldCost)
	require.Equal(t, .252, job.EstimatedCost)
	job.EstimatedCost = .15
	require.Same(t, job, cangyuanSettlementJob(job, payload))
}

func TestCangyuanRejectUnknownListingAndFormula(t *testing.T) {
	var listing cyListing
	listing.Code = "ID123"
	listing.Spec.Capability = "image"
	listing.Spec.Modes = []string{"t2i"}
	listing.Price.Currency = "USD"
	listing.Price.Unit = "per_image"
	listing.Price.Input = .01
	listing.Ratio = 1
	listing.Name = "网页生图"
	listing.Signature = "image:fixed"
	ch, ok := parseCangyuanListing(listing)
	require.True(t, ok)
	require.Equal(t, CangyuanWeb, ch.Channel)
	listing.Name = "OpenAI 官 Key"
	_, ok = parseCangyuanListing(listing)
	require.False(t, ok)
	listing.Name = "三方原生"
	listing.Signature = "img:tiered_expr:pixel_native"
	listing.Price.Expr = "unexpected"
	_, ok = parseCangyuanListing(listing)
	require.False(t, ok)
}

func TestCodexImplicitImageModelRespectsQuality(t *testing.T) {
	load := func(ctx context.Context, key *APIKey) ([]CangyuanModel, error) {
		models, _ := testImageCatalog(ctx, key)
		for i := range models {
			if models[i].Model != "gpt-image-7-new" {
				models[i].Channels[2].Qualities = []string{"high"}
			}
		}
		return models, nil
	}
	req := CangyuanImageRequest{Quality: "max", Size: "3840x2160"}
	_, err := (&OpenAIGatewayService{}).QuoteCangyuan(context.Background(), load, nil, &req, "", nil)
	require.NoError(t, err)
	require.Equal(t, "gpt-image-7-new", req.Model)
	require.Equal(t, CangyuanNative, req.Channel)
	req = CangyuanImageRequest{Model: CangyuanImageBaseModel, Quality: "max"}
	_, err = (&OpenAIGatewayService{}).QuoteCangyuan(context.Background(), load, nil, &req, "", nil)
	require.Error(t, err)
}

func TestCangyuanGroupCatalogRequiresSyncedDedicatedAccount(t *testing.T) {
	a := imageOnlyTestAccount()
	b := imageOnlyTestAccount()
	b.Extra = nil
	b.Credentials["model_mapping"] = map[string]any{"gpt-image-7": "gpt-image-7"}
	c := imageOnlyTestAccount()
	c.Credentials["base_url"] = "https://example.com"
	d := imageOnlyTestAccount()
	delete(d.Credentials, "model_mapping")
	e := imageOnlyTestAccount()
	e.Credentials["model_mapping"] = map[string]any{"gpt-image-2-1k": "gpt-image-2-1k"}
	require.Empty(t, cangyuanAllowedModels([]Account{*b, *c, *d, *e}))
	require.Equal(t, map[string]bool{CangyuanImageBaseModel: true}, cangyuanAllowedModels([]Account{*a, *b, *c, *d, *e}))
}
