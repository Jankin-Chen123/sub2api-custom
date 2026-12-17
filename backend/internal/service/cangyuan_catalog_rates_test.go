package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const cyMergedFixture = `{
  "code":"ID51091","name":"三方原生","billing_signature":"img:tiered_expr:pixel_native","group_ratio":1,
  "price":{"billing_unit":"per_image","currency":"USD","input_price":0.18,
    "tiers":[{"label":"4K","unit_price":0.2},{"label":"1K-2K","unit_price":0.18},
             {"label":"4K xhigh","unit_price":0.4},{"label":"1K-2K xhigh","unit_price":0.36}],
    "billing_expr":"(param(\"quality\") == \"xhigh\" || param(\"quality\") == \"max\") ? (out_px > 4500000 ? tier(\"4K xhigh\", img_n * 0.4) : tier(\"1K-2K xhigh\", img_n * 0.36)) : (out_px > 4500000 ? tier(\"4K\", img_n * 0.2) : tier(\"1K-2K\", img_n * 0.18))"},
  "spec":{"capability":"image","modes":["t2i"],"qualities":["auto","high","xhigh","max"],"resolutions":["1K","2K","4K"]}
}`

func TestCangyuanMergedCatalogEndToEnd(t *testing.T) {
	raw := `{"success":true,"data":[{"model_name":"gpt-image-2.5-flare","listings":[` + cyMergedFixture + `]}]}`
	models, err := parseCangyuanCatalog([]byte(raw))
	require.NoError(t, err)
	rows, err := cangyuanPriceRows(models, nil)
	require.NoError(t, err)
	require.Len(t, rows, 6)
	for i, cost := range []float64{.18, .18, .20, .36, .36, .40} {
		require.Equal(t, cost, rows[i].Cost)
	}
	for _, tc := range []struct {
		model, channel, size, quality string
		cost                          float64
	}{
		{"gpt-image-2.5-flare", "native", "1024x1024", "high", .18},
		{"gpt-image-2.5-flare", "native", "2048x2048", "xhigh", .36},
		{"", "", "3840x2160", "max", .40},
	} {
		req := CangyuanImageRequest{Model: tc.model, Size: tc.size, Quality: tc.quality}
		q, err := pinCangyuanQuote(models, &req, tc.channel, cangyuanPricePolicy{})
		require.NoError(t, err)
		require.Equal(t, "ID51091", req.SourceID)
		require.Equal(t, tc.cost, q.BaseCost)
	}
	policy := cangyuanPricePolicy{settings: defaultCangyuanPricing()}
	policy.settings.Prices[rows[0].Key] = .21
	policy.settings.Prices[rows[1].Key] = .24
	req := CangyuanImageRequest{Model: models[0].Model, Size: "2048x2048"}
	q, err := pinCangyuanQuote(models, &req, CangyuanNative, policy)
	require.NoError(t, err)
	require.Equal(t, .24, q.ActualCost)
	require.Equal(t, .21, req.TierQuotes["1K"].ActualCost)
	policy.settings.Prices[rows[1].Key] = .17
	_, err = pinCangyuanQuote(models, &req, CangyuanNative, policy)
	require.Error(t, err)
}

func TestCangyuanCatalogChangesAndSettlement(t *testing.T) {
	var l cyListing
	require.NoError(t, json.Unmarshal([]byte(cyMergedFixture), &l))
	l.Name = "第三方原生"
	l.Code = "ID98765"
	l.Price.Expr = strings.ReplaceAll(l.Price.Expr, "out_px > 4500000", "out_px>=5000000")
	l.Price.Expr = strings.ReplaceAll(l.Price.Expr, "1K-2K", "standard")
	l.Price.Expr = strings.ReplaceAll(l.Price.Expr, "0.18", "0.19")
	l.Price.Expr = strings.ReplaceAll(l.Price.Expr, `param("quality") == "xhigh" || param("quality") == "max"`, `param("quality")=="max"||param("quality")=="xhigh"`)
	for i := range l.Price.Tiers {
		row := &l.Price.Tiers[i]
		row.Label = strings.ReplaceAll(row.Label, "1K-2K", "standard")
		if row.Label == "standard" {
			row.UnitPrice = .19
		}
	}
	ch, ok := parseCangyuanListing(l)
	require.True(t, ok)
	unit, tier, err := ch.unitCost(CangyuanImageRequest{Size: "2400x2000"})
	require.NoError(t, err)
	require.Equal(t, "2K", tier)
	require.Equal(t, .19, unit)
	models := []CangyuanModel{{Model: "gpt-image-2.5-flare", Channels: []CangyuanChannel{ch}}}
	req := CangyuanImageRequest{Quality: "max"}
	q, err := pinCangyuanQuote(models, &req, "", cangyuanPricePolicy{})
	require.NoError(t, err)
	require.Equal(t, "ID98765", req.SourceID)
	payload := ImageGenerationPayload{TierQuotes: req.TierQuotes, PixelLimits: req.PixelLimits}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var saved ImageGenerationPayload
	require.NoError(t, json.Unmarshal(raw, &saved))
	job := &ImageGenerationJob{ActualSize: stringPointer("2400x2000"), EstimatedCost: q.ActualCost}
	require.Equal(t, .36, cangyuanSettlementJob(job, &saved).BaseCost)
	// Older jobs keep their original 4.5 MP boundary.
	saved.PixelLimits = nil
	require.Same(t, job, cangyuanSettlementJob(job, &saved))
}

func TestCangyuanCatalogQualityBoundaries(t *testing.T) {
	var l cyListing
	require.NoError(t, json.Unmarshal([]byte(cyMergedFixture), &l))
	// Some provider catalogs list only standard rates in the summary.
	l.Price.Tiers = l.Price.Tiers[:2]
	l.Price.Expr = strings.Replace(l.Price.Expr, "out_px > 4500000", "out_px >= 4800000", 1)
	l.Price.Expr = strings.Replace(l.Price.Expr, "out_px > 4500000", "out_px > 4800000", 1)
	l.Spec.Resolutions = []string{" 1k", "2K", "2k", "4K", "8K"}
	ch, ok := parseCangyuanListing(l)
	require.True(t, ok)
	require.Equal(t, []string{"1K", "2K", "4K"}, ch.Resolutions)
	for _, tc := range []struct {
		quality string
		tier    string
		cost    float64
	}{
		{"high", "2K", .18},
		{"max", "4K", .40},
		{"xhigh", "4K", .40},
	} {
		cost, tier, err := ch.unitCost(CangyuanImageRequest{Size: "2400x2000", Quality: tc.quality})
		require.NoError(t, err)
		require.Equal(t, tc.tier, tier)
		require.Equal(t, tc.cost, cost)
	}
}

func TestCangyuanAutomaticSizeUsesHighestAvailableResolution(t *testing.T) {
	var l cyListing
	require.NoError(t, json.Unmarshal([]byte(cyMergedFixture), &l))
	l.Spec.Resolutions = []string{"2K", "1K"}
	ch, ok := parseCangyuanListing(l)
	require.True(t, ok)
	models := []CangyuanModel{{Model: "gpt-image-2.5-flare", Channels: []CangyuanChannel{ch}}}
	req := CangyuanImageRequest{Quality: "high"}
	q, err := pinCangyuanQuote(models, &req, "", cangyuanPricePolicy{})
	require.NoError(t, err)
	require.Equal(t, "2K", q.Tier)
	require.Equal(t, .18, q.BaseCost)
	require.Empty(t, req.Size)
	require.NotContains(t, req.TierQuotes, "4K")
	req.Size = "3840x2160"
	_, err = pinCangyuanQuote(models, &req, CangyuanNative, cangyuanPricePolicy{})
	require.Error(t, err)
}

func TestCangyuanCatalogSplitAndInvalidRates(t *testing.T) {
	var l cyListing
	require.NoError(t, json.Unmarshal([]byte(cyMergedFixture), &l))
	original := l.Price.Expr
	for _, expr := range []string{
		original + " + 1", strings.Replace(original, "0.36", "0.31", 1),
		strings.Replace(original, "img_n", "tin", 1), strings.Replace(original, `"max"`, `"low"`, 1),
		`out_px > 4100000 ? tier("4K", img_n * 0.2) : tier("1K-2K", img_n * 0.18)`,
	} {
		l.Price.Expr = expr
		_, ok := parseCangyuanListing(l)
		require.False(t, ok, expr)
	}
	l.Price.Tiers = nil
	for _, expr := range []string{
		`out_px > 4500000 ? tier("a", img_n * 0.2) : out_px > 4600000 ? tier("b", img_n * 0.18) : tier("c", img_n * 0.16)`,
		`out_px > 4500000 ? tier("a", img_n * 0.2) : tier("a", img_n * 0.18)`,
		`out_px > 4500000 ? tier("a", img_n * 0.2) : tier("b", img_n * 0.21)`,
		`tier("a", img_n * 0)`,
	} {
		l.Price.Expr = expr
		_, ok := parseCangyuanListing(l)
		require.False(t, ok, expr)
	}
	l.Price.Expr = `out_px > 4500000 ? tier("4K", img_n * 0.2) : out_px > 1500000 ? tier("2K", img_n * 0.18) : tier("1K", img_n * 0.16)`
	ch, ok := parseCangyuanListing(l)
	require.True(t, ok)
	require.Equal(t, .16, ch.Prices["1K"])
	require.Equal(t, .18, ch.Prices["2K"])
	require.Equal(t, .20, ch.Prices["4K"])
	l.Signature = "img_token:tiered_expr:official_token"
	_, ok = parseCangyuanListing(l)
	require.False(t, ok)
}
