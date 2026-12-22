package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCangyuanDailyPriceFailuresAreCachedUntilManualRefresh(t *testing.T) {
	ctx := context.Background()
	repo := &cyTestRoutesRepo{data: map[string]string{}}
	calls := 0
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return cyResponse(200, "invalid"), nil
		}
		return cyResponse(200, cyTestPrices), nil
	})}
	first := cyCatalogCache{client: client, repo: repo}
	_, err := first.load(ctx)
	require.ErrorIs(t, err, errCyPrice)
	restarted := cyCatalogCache{client: client, repo: repo}
	for range 3 {
		_, err = restarted.load(ctx)
		require.ErrorIs(t, err, errCyPrice)
	}
	require.Equal(t, 1, calls)
	_, err = restarted.check(ctx, true)
	require.NoError(t, err)
	models, err := restarted.load(ctx)
	require.NoError(t, err)
	require.Equal(t, "ID1", models[0].Channels[0].Code)
	require.Equal(t, 2, calls)
	require.InDelta(t, 24*3600, time.Until(restarted.until).Seconds(), 2)
}

func TestCangyuanPriceFailureKeepsLastSuccessAcrossRestarts(t *testing.T) {
	ctx := context.Background()
	repo := &cyTestRoutesRepo{data: map[string]string{}}
	calls := 0
	response := cyTestPrices
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return cyResponse(200, response), nil
	})}
	cache := func() *cyCatalogCache { return &cyCatalogCache{client: client, repo: repo} }
	first := cache()
	_, err := first.load(ctx)
	require.NoError(t, err)
	response = "invalid"
	// A manual refresh on a cold process must also restore the prior good feed.
	second := cache()
	models, err := second.check(ctx, true)
	require.NoError(t, err)
	require.Equal(t, 1.0, models[0].Channels[0].Fixed)
	require.True(t, second.stale())
	third := cache()
	models, err = third.load(ctx)
	require.NoError(t, err)
	require.Equal(t, 1.0, models[0].Channels[0].Fixed)
	require.True(t, third.stale())
	require.Equal(t, 2, calls)
	third.until = time.Now().Add(-time.Second)
	_, err = third.load(ctx)
	require.NoError(t, err)
	require.Equal(t, 3, calls)
	response = strings.Replace(cyTestPrices, `"input_price":1`, `"input_price":2`, 1)
	models, err = third.check(ctx, true)
	require.NoError(t, err)
	require.Equal(t, 2.0, models[0].Channels[0].Fixed)
	require.False(t, third.stale())
	models, err = cache().load(ctx)
	require.NoError(t, err)
	require.Equal(t, 2.0, models[0].Channels[0].Fixed)
	require.Equal(t, 4, calls)
}

type cyUnavailableSnapshot struct{ *cyTestRoutesRepo }

func (r cyUnavailableSnapshot) GetValue(context.Context, string) (string, error) {
	return "", context.DeadlineExceeded
}

func TestCangyuanPriceFailureDoesNotOverwriteUnreadSnapshot(t *testing.T) {
	ctx := context.Background()
	raw, err := json.Marshal(cySavedPrices{Until: time.Now().Add(cySyncPeriod), Feed: json.RawMessage(cyTestPrices)})
	require.NoError(t, err)
	repo := &cyTestRoutesRepo{data: map[string]string{cySavedPriceKey: string(raw)}}
	c := cyCatalogCache{repo: cyUnavailableSnapshot{repo}, client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return cyResponse(503, ""), nil
	})}}
	_, err = c.load(ctx)
	require.ErrorIs(t, err, errCyPrice)
	require.Equal(t, string(raw), repo.data[cySavedPriceKey])
	c.repo = repo
	models, err := c.load(ctx)
	require.NoError(t, err)
	require.Equal(t, 1.0, models[0].Channels[0].Fixed)
}

func TestCangyuanUpstreamOnlyPermissionsAndPricing(t *testing.T) {
	ctx := context.Background()
	a := imageOnlyTestAccount()
	a.ID = 37
	b := imageOnlyTestAccount()
	b.ID = 38
	repo := &cyTestRoutesRepo{data: map[string]string{cyBindingKey(a.ID): "binding", "cangyuan_route_rules_37": `{"ID1":{"disabled":true,"markup":9}}`}}
	r := newCyRouteSync(repo, cyTestAccounts{a: a}, cyFakeCipher{})
	svc := &SettingService{cyRoutes: r, settingRepo: repo}
	snap := cyRouteSnapshot{signature: cySignature("binding", a), selected: map[string][]string{CangyuanImageBaseModel: {"ID1"}}, next: time.Now().Add(cySyncPeriod)}
	r.publish(a.ID, snap)
	models, err := parseCangyuanCatalog([]byte(cyTestPrices))
	require.NoError(t, err)
	models[0].Channels = append(models[0].Channels, CangyuanChannel{Channel: CangyuanWeb, Code: "ID2", Fixed: 2})
	r.prices.models, r.prices.until = models, snap.next
	rows, err := svc.CangyuanRoutes(ctx)
	require.NoError(t, err)
	require.Len(t, rows[0].Sources, 1)
	require.Len(t, rows[0].Models, 1)
	all, err := cangyuanPriceRows(models, nil)
	require.NoError(t, err)
	require.Len(t, all[0].Variants, 2)
	require.Equal(t, 2.0, all[0].Cost)
	m, err := r.forGroup(ctx, []Account{*b, *a}, models)
	require.NoError(t, err)
	require.Len(t, m[0].Channels, 1)
	req := CangyuanImageRequest{Model: CangyuanImageBaseModel}
	quote, err := pinCangyuanQuote(m, &req, "", cangyuanPricePolicy{})
	require.NoError(t, err)
	prices, err := svc.CangyuanPricingView(ctx)
	require.NoError(t, err)
	require.Len(t, prices.Rows, 1)
	require.Equal(t, 3.0, quote.ActualCost)
	require.Equal(t, prices.Rows[0].Automatic, quote.ActualCost)
	group := int64(5)
	unboundOnly, err := r.catalogForAccounts(ctx, []Account{*b}, models, &group)
	require.NoError(t, err)
	require.Empty(t, unboundOnly)
	ok, err := r.allowsInGroup(ctx, b, req, &group)
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = r.allowsInGroup(ctx, a, req, nil)
	require.NoError(t, err)
	require.True(t, ok)
	snap.selected = map[string][]string{}
	r.publish(a.ID, snap)
	m, err = r.forGroup(ctx, []Account{*a, *b}, models)
	require.NoError(t, err)
	require.Empty(t, m)
	require.True(t, r.withdrawn(ctx, &group, req))
	delete(repo.data, cyBindingKey(a.ID))
	ok, err = r.allowsInGroup(ctx, b, req, &group)
	require.NoError(t, err)
	require.True(t, ok)
}

func TestCangyuanUpstreamOrderPreservesCompatibleSizes(t *testing.T) {
	a := imageOnlyTestAccount()
	one := CangyuanChannel{Channel: CangyuanNative, Code: "ID1", Resolutions: []string{"1K"}, Prices: map[string]float64{"1K": 0.1}}
	four := CangyuanChannel{Channel: CangyuanNative, Code: "ID2", Resolutions: []string{"4K"}, Prices: map[string]float64{"4K": 0.2}}
	m := []CangyuanModel{{Model: CangyuanImageBaseModel, Channels: []CangyuanChannel{four, one}}}
	selected := map[string][]string{CangyuanImageBaseModel: {"ID1", "ID2"}}
	out, _ := cySelectedModels(m, a, selected)
	display := CangyuanDisplayModels(out)
	require.Len(t, display[0].Channels, 1)
	require.Equal(t, []string{"1K", "4K"}, display[0].Channels[0].Resolutions)
	req := CangyuanImageRequest{Model: CangyuanImageBaseModel, Size: "3840x2160"}
	_, err := pinCangyuanQuote(out, &req, "native", cangyuanPricePolicy{})
	require.NoError(t, err)
	require.Equal(t, "ID2", req.SourceID)
	req = CangyuanImageRequest{Model: CangyuanImageBaseModel, Quality: ""}
	_, err = pinCangyuanQuote(out, &req, "native", cangyuanPricePolicy{})
	require.NoError(t, err)
	require.Equal(t, "ID1", req.SourceID)
}

func TestCangyuanDynamicSpecificationsAndOutputOptions(t *testing.T) {
	var l cyListing
	require.NoError(t, json.Unmarshal([]byte(cyMergedFixture), &l))
	l.Spec.Formats = []string{"PNG", "JPEG", "WEBP", "GIF", "SVG"}
	l.Spec.Transparent = true
	l.Spec.References = true
	l.Spec.MaxReferences = 2
	ch, ok := parseCangyuanListing(l)
	require.True(t, ok)
	require.Equal(t, []string{"png", "jpeg", "webp"}, ch.Formats)
	require.Equal(t, cySizePreset{"4K", "3840x2160"}, ch.Presets[2])
	require.EqualValues(t, 4500000, ch.Limits.Max2K)
	models := []CangyuanModel{{Model: CangyuanImageBaseModel, Channels: []CangyuanChannel{ch}}}
	req := CangyuanImageRequest{Model: CangyuanImageBaseModel, OutputFormat: "WEBP", Background: "transparent"}
	_, err := pinCangyuanQuote(models, &req, "", cangyuanPricePolicy{})
	require.NoError(t, err)
	require.Equal(t, "native", req.Channel)
	require.Equal(t, "webp", req.OutputFormat)
	req.Images = []string{"a", "b", "c"}
	_, err = pinCangyuanQuote(models, &req, "", cangyuanPricePolicy{})
	require.Error(t, err)
	req.Images = nil
	req.OutputFormat = "jpeg"
	_, err = pinCangyuanQuote(models, &req, "", cangyuanPricePolicy{})
	require.Error(t, err)
	req.Background = ""
	req.OutputFormat = "svg"
	_, err = pinCangyuanQuote(models, &req, "", cangyuanPricePolicy{})
	require.Error(t, err)
}
