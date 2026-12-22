package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type cyTestRoutesRepo struct {
	SettingRepository
	data map[string]string
}

func (r *cyTestRoutesRepo) Set(_ context.Context, k, v string) error { r.data[k] = v; return nil }

func (r *cyTestRoutesRepo) GetValue(_ context.Context, k string) (string, error) {
	if v, ok := r.data[k]; ok {
		return v, nil
	}
	return "", ErrSettingNotFound
}

func (r *cyTestRoutesRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := r.data[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

type cyTestAccounts struct {
	AccountRepository
	a *Account
}

func (r cyTestAccounts) ListByGroup(context.Context, int64) ([]Account, error) {
	return []Account{*r.a}, nil
}

func (r cyTestAccounts) GetByID(context.Context, int64) (*Account, error) { return r.a, nil }

func (r cyTestAccounts) FindByExtraField(context.Context, string, any) ([]Account, error) {
	return []Account{*r.a}, nil
}

type cyFakeCipher struct{}

func (cyFakeCipher) Encrypt(string) (string, error) { return "opaque-value", nil }

func (cyFakeCipher) Decrypt(v string) (string, error) {
	if v != "opaque-value" {
		return "", errCyRead
	}
	return "session-test", nil
}

const cyTestPrices = `{"success":true,"data":[{"model_name":"gpt-image-2","listings":[{"code":"ID1","name":"网页","billing_signature":"image:fixed","group_ratio":1,"price":{"billing_unit":"per_image","currency":"USD","input_price":1},"spec":{"capability":"image","modes":["t2i"]}}]}]}`

const cyRouteDetail = `{"success":true,"data":{"id":7,"status":1,"key":"abcd**********wxyz","lane_policy":{"mode":"per_model","models":{
 "gpt-image-2":{"sources":["ID3","ID1","ID2","ID3","ID9"],"disabled_sources":["ID2"],"fallback":true},
 "gpt-image-2.6-flare":{"enabled":false,"sources":["ID4"]},
 "gpt-image-2.5-flare":{"sources":["ID5"]}}}}}`

func TestCangyuanRouteBindingAndRevocation(t *testing.T) {
	ctx := context.Background()
	a := imageOnlyTestAccount()
	a.ID = 13
	a.Credentials["api_key"] = "sk-abcd-example-wxyz"
	repo := &cyTestRoutesRepo{data: map[string]string{}}
	r := newCyRouteSync(repo, cyTestAccounts{a: a}, cyFakeCipher{})
	cfg := &config.Config{}
	cfg.Totp.EncryptionKeyConfigured = true
	svc := &SettingService{cyRoutes: r, cfg: cfg}
	detail := cyRouteDetail
	calls := 0
	r.client.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "GET" || req.URL.Host != cangyuanStandardHost || req.URL.Scheme != "https" {
			return nil, errCyRead
		}
		if req.URL.Path == "/v1/models" {
			if req.Header.Get("Authorization") != "Bearer sk-abcd-example-wxyz" || req.Header.Get("New-Api-User") != "" {
				return nil, errCyRead
			}
			return cyResponse(200, `{"data":[{"id":"gpt-image-2"},{"id":"gpt-image-2.6-flare"}]}`), nil
		}
		if req.Header.Get("Authorization") != "Bearer session-test" || req.Header.Get("New-Api-User") != "42" {
			return cyResponse(401, ""), nil
		}
		switch req.URL.Path {
		case "/api/token/":
			return cyResponse(200, `{"success":true,"data":{"total":1,"items":[{"id":7,"key":"abcd**********wxyz"}]}}`), nil
		case "/api/token/7":
			return cyResponse(200, detail), nil
		}
		return nil, errCyRead
	})
	priceCalls := 0
	priceBody := cyTestPrices
	r.prices.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		priceCalls++
		return cyResponse(200, priceBody), nil
	})}
	require.NoError(t, svc.SyncCangyuanRoutes(ctx, a.ID, 42, "session-test"))
	require.Equal(t, 1, priceCalls)
	require.InDelta(t, 24*3600, time.Until(r.cached(a.ID).next).Seconds(), 2)
	restored := newCyRouteSync(repo, cyTestAccounts{a: a}, cyFakeCipher{})
	restored.client = r.client
	restored.prices.client = r.prices.client
	require.NoError(t, restored.refresh(ctx))
	require.Equal(t, 1, priceCalls)
	require.Equal(t, 3, calls)
	raw := repo.data[cyBindingKey(a.ID)]
	require.NotContains(t, raw, "session-test")
	require.NotContains(t, raw, "abcd")
	require.Contains(t, raw, "opaque-value")
	require.Equal(t, map[string][]string{"gpt-image-2": {"ID3", "ID1", "ID9"}}, r.cached(a.ID).selected)
	models := []CangyuanModel{{Model: CangyuanImageBaseModel, Channels: []CangyuanChannel{
		{Channel: "web", Code: "ID1", Fixed: .1}, {Channel: "native", Code: "ID2"}, {Channel: "web", Code: "ID3", Fixed: .2},
	}}}
	out, err := r.forGroup(ctx, []Account{*a}, models)
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Channels, 2)
	require.Len(t, CangyuanDisplayModels(out)[0].Channels, 1)
	require.Equal(t, "ID3", out[0].Channels[0].Code)
	req := CangyuanImageRequest{Model: CangyuanImageBaseModel}
	quote, err := pinCangyuanQuote(out, &req, "web", cangyuanPricePolicy{})
	require.NoError(t, err)
	require.Equal(t, .2, quote.BaseCost)
	require.Equal(t, "ID3", req.SourceID)
	ok, err := r.allowsInGroup(ctx, a, req, nil)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 3, calls)
	b := imageOnlyTestAccount()
	b.ID = 14
	repo.data[cyBindingKey(b.ID)] = "invalid"
	ok, err = r.allowsInGroup(ctx, b, req, nil)
	require.Error(t, err)
	require.False(t, ok)
	require.ErrorIs(t, svc.SyncCangyuanRoutes(ctx, a.ID, 42, "wrong-token"), errCyAuth)
	require.Equal(t, raw, repo.data[cyBindingKey(a.ID)])
	priceBody = "invalid"
	detail = strings.Replace(cyRouteDetail, `"sources":["ID3","ID1","ID2","ID3","ID9"]`, `"sources":[]`, 1)
	require.NoError(t, svc.SyncCangyuanRoutes(ctx, a.ID, 0, ""))
	require.Equal(t, 2, priceCalls)
	status, err := svc.CangyuanRoutes(ctx)
	require.NoError(t, err)
	require.Len(t, status, 1)
	require.True(t, status[0].PriceStale)
	require.Empty(t, status[0].Failure)
	require.Empty(t, status[0].Models)
	require.Len(t, r.cached(a.ID).changes, 1)
	require.Contains(t, r.cached(a.ID).changes[0], "ID3")
	ok, err = r.allowsInGroup(ctx, a, req, nil)
	require.NoError(t, err)
	require.False(t, ok)
	group := int64(4)
	require.True(t, r.withdrawn(ctx, &group, req))
	out, err = r.forGroup(ctx, []Account{*a}, models)
	require.NoError(t, err)
	require.Empty(t, out)
	detail = `{"success":false,"message":"do not expose this"}`
	require.ErrorIs(t, svc.SyncCangyuanRoutes(ctx, a.ID, 0, ""), errCyAuth)
	out, err = r.forGroup(ctx, []Account{*a}, models)
	require.Error(t, err)
	require.Empty(t, out)
	require.False(t, r.cached(a.ID).updated.IsZero())
	require.False(t, r.withdrawn(ctx, &group, req))
	failedCalls := calls
	restarted := newCyRouteSync(repo, cyTestAccounts{a: a}, cyFakeCipher{})
	restarted.client = r.client
	restarted.prices.client = r.prices.client
	require.NoError(t, restarted.refresh(ctx))
	require.Equal(t, failedCalls, calls)
	require.Equal(t, 2, priceCalls)
	require.InDelta(t, 24*3600, restarted.nextDelay().Seconds(), 3)
	require.Equal(t, errCyAuth.Error(), restarted.cached(a.ID).failure)
	detail = cyRouteDetail
	snap := r.cached(a.ID)
	snap.next = time.Time{}
	r.publish(a.ID, snap)
	out, err = r.forGroup(ctx, []Account{*a}, models)
	require.NoError(t, err)
	require.Len(t, out, 1)
	a.Credentials["api_key"] = "sk-other-test-key"
	ok, err = r.allowsInGroup(ctx, a, req, nil)
	require.ErrorIs(t, err, errCyMatch)
	require.False(t, ok)
}

func TestCangyuanRouteAmbiguousPaginationAndRedirect(t *testing.T) {
	r := newCyRouteSync(nil, nil, nil)
	calls := 0
	r.client.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls < 3 {
			return cyResponse(200, `{"success":true,"data":{"total":2,"items":[{"id":4,"key":"abcd**********wxyz"}]}}`), nil
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.invalid/redirect"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	_, err := r.client.find(context.Background(), 1, "test", "sk-abcd-abc-wxyz")
	require.ErrorIs(t, err, errCyMatch)
	_, err = r.client.find(context.Background(), 1, "test", "sk-abcd-abc-wxyz")
	require.ErrorIs(t, err, errCyRead)
	require.Equal(t, 3, calls)
}

func TestCangyuanQualityFlatAndSourceOrder(t *testing.T) {
	var l cyListing
	require.NoError(t, json.Unmarshal([]byte(cyMergedFixture), &l))
	l.Signature = "img:tiered_expr:quality_flat"
	l.Price.Tiers = nil
	l.Price.Expr = `out_px > 4500000 ? tier("4K", img_n * 0.20) : out_px > 1500000 ? tier("2K", img_n * 0.18) : tier("1K", img_n * 0.16)`
	ch, ok := parseCangyuanListing(l)
	require.True(t, ok)
	require.Equal(t, CangyuanNative, ch.Channel)
	require.Equal(t, map[string]float64{"1K": .16, "2K": .18, "4K": .2}, ch.Prices)
	for _, name := range []string{"Adobe 原生", "OpenAI 官Key直连", "unknown"} {
		l.Name = name
		_, ok = parseCangyuanListing(l)
		require.False(t, ok)
	}
	raw := `{"success":true,"data":[{"model_name":"gpt-image-2","listings":[` + cyMergedFixture + "," + strings.ReplaceAll(cyMergedFixture, "ID51091", "ID51092") + `]}]}`
	models, err := parseCangyuanCatalog([]byte(raw))
	require.NoError(t, err)
	require.Len(t, models[0].Channels, 2)
	for _, code := range []string{"ID51091", "ID51092"} {
		out, _ := cySelectedModels(models, imageOnlyTestAccount(), map[string][]string{CangyuanImageBaseModel: {code}})
		require.Len(t, out[0].Channels, 1)
		require.Equal(t, code, out[0].Channels[0].Code)
		encoded, e := json.Marshal(out)
		require.NoError(t, e)
		require.NotContains(t, string(encoded), code)
	}
}
