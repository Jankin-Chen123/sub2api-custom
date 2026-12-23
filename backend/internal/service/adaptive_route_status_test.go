//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func routeFixture() Account {
	return Account{ID: 3, Name: "主账号", Status: StatusActive, Schedulable: true, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Groups:      []*Group{{ID: 7, Name: "甲"}, {ID: 8, Name: "乙"}},
		Credentials: map[string]any{"base_url": "https://ExAMple.org:444/v1/private?token=abc", "api_key": "sk-secret", "model_mapping": map[string]any{"alias": "actual", "other": "other", "sk-secret": "sk-secret"}}}
}

func TestAdaptiveRouteIsolatedEvidence(t *testing.T) {
	a := routeFixture()
	now := time.Now()
	events := []RouteEvidence{
		{AccountID: 3, GroupID: 7, Requested: "alias", Upstream: "actual", Endpoint: "/v1/responses", Health: "failed"},
		{AccountID: 3, GroupID: 8, Requested: "alias", Upstream: "actual", Endpoint: "/v1/responses", Health: "healthy"},
		{AccountID: 3, GroupID: 8, Requested: "alias", Health: "failed", Probe: true},
		{AccountID: 3, GroupID: 7, Requested: "other", Upstream: "obsolete", Health: "failed"},
	}
	rows := buildRouteStatus(context.Background(), nil, nil, []Account{a}, events, now, GatewaySupplierCircuitPolicy{})
	require.Len(t, rows, 1)
	r := rows[0]
	require.Equal(t, "example.org", r.Domain)
	require.Equal(t, "eligible", r.Schedule)
	require.Len(t, r.Models, 2)
	require.Equal(t, "alias", r.Models[0].Name)
	require.Len(t, r.Models[0].Scopes, 2)
	require.Equal(t, "actual", r.Models[0].Upstream)
	require.Empty(t, r.Models[1].Scopes)
	data, err := json.Marshal(rows)
	require.NoError(t, err)
	for _, s := range []string{"sk-secret", "private", "token=", "obsolete", "credentials"} {
		require.NotContains(t, string(data), s)
	}
}

func TestAdaptiveRouteMissingEvidenceAndRestrictions(t *testing.T) {
	a := routeFixture()
	a.Credentials["model_mapping"] = map[string]any{"some-*": "actual-*", "other": "other"}
	a.Status = StatusDisabled
	now := time.Now()
	r := buildRouteStatus(context.Background(), nil, nil, []Account{a}, nil, now, GatewaySupplierCircuitPolicy{})[0]
	require.Equal(t, "disabled", r.Schedule)
	require.Len(t, r.Models, 1)
	require.Empty(t, r.Models[0].Scopes)
	a.Status = StatusActive
	until := now.Add(time.Minute)
	a.RateLimitResetAt = &until
	r = buildRouteStatus(context.Background(), nil, nil, []Account{a}, nil, now, GatewaySupplierCircuitPolicy{})[0]
	require.Equal(t, "rate_limited", r.Schedule)
	require.Equal(t, &until, r.Until)
}

func TestAdaptiveRouteCircuitIsScopedAndReadOnly(t *testing.T) {
	a := routeFixture()
	a.Credentials["base_url"] = "https://a.example.org"
	s := &SettingService{}
	now := time.Now()
	target := gatewaySupplierAccountTarget(7, AdaptiveSchedulerResponses, &a, "actual")
	require.Equal(t, a.ID, target.accountID)
	state := &gatewaySupplierRouteState{lastSeen: now, openUntil: now.Add(time.Minute)}
	s.adaptiveScheduler.supplier.routes = map[gatewaySupplierRoute]*gatewaySupplierRouteState{target.route: state}
	read := func(mode AdaptiveSchedulerMode) RouteAccount {
		return buildRouteStatus(context.Background(), s, nil, []Account{a}, nil, now, GatewaySupplierCircuitPolicy{Mode: mode, RolloutPercent: 100})[0]
	}
	require.Empty(t, read(AdaptiveSchedulerShadow).Models[0].Scopes)
	row := read(AdaptiveSchedulerEnforce)
	require.Len(t, row.Models[0].Scopes, 1)
	require.Equal(t, "甲", row.Models[0].Scopes[0].Group)
	require.Equal(t, "protected", row.Models[0].Scopes[0].Protection)
	require.Empty(t, row.Models[1].Scopes)
	require.Equal(t, "eligible", row.Schedule)
	require.Zero(t, state.probeGeneration)
	state.openUntil = time.Time{}
	require.Empty(t, read(AdaptiveSchedulerEnforce).Models[0].Scopes)
}

func TestAdaptiveRouteModelLimitAndUntrustedMetadata(t *testing.T) {
	a := routeFixture()
	now := time.Now()
	setAccountModelRateLimitSnapshot(&a, "actual", now.Add(time.Minute), "secret error", now)
	a.Credentials["base_url"] = "not a url"
	a.Name = "sk-secret"
	a.Groups[0].Name = "sk-secret"
	events := []RouteEvidence{{AccountID: 3, GroupID: 7, Requested: "alias", Endpoint: "/v1/responses?access_token=private", Health: "failed"}}
	row := buildRouteStatus(context.Background(), nil, nil, []Account{a}, events, now, GatewaySupplierCircuitPolicy{})[0]
	require.Empty(t, row.Domain)
	require.Equal(t, "model_limited", row.Models[0].Schedule)
	require.NotNil(t, row.Models[0].Until)
	require.Equal(t, "eligible", row.Models[1].Schedule)
	data, err := json.Marshal(row)
	require.NoError(t, err)
	for _, token := range []string{"sk-secret", "private", "secret error"} {
		require.NotContains(t, string(data), token)
	}
}

func TestAdaptiveRouteShadowAndDiscovery(t *testing.T) {
	a := routeFixture()
	a.ParentAccountID = new(int64)
	*a.ParentAccountID = 10
	row := buildRouteStatus(context.Background(), nil, nil, []Account{a}, nil, time.Now(), GatewaySupplierCircuitPolicy{})[0]
	require.Equal(t, "paused", row.Schedule)
	a.ParentAccountID = nil
	a.Credentials["base_url"] = "https://relay.example"
	delete(a.Credentials, "model_mapping")
	ctx := context.Background()
	req := routeDiscoveryKey(ctx, &a)
	require.NotEmpty(t, req)
	gateway := &OpenAIGatewayService{}
	now := time.Now()
	gateway.openAIModelsCache.set(req, &OpenAIModelsResponse{Body: []byte(`{"data":[{"id":"custom-model"},{"id":"sk-secret"}]}`)}, now)
	require.Equal(t, []string{"custom-model"}, cachedRouteModels(ctx, gateway, &a, now))
	require.Empty(t, cachedRouteModels(ctx, gateway, &a, now.Add(24*time.Hour)))
}

func TestAdaptiveRouteDomains(t *testing.T) {
	a := routeFixture()
	delete(a.Credentials, "base_url")
	require.Equal(t, "api.openai.com", routeDomain(&a, ""))
	a.Type = AccountTypeOAuth
	require.Equal(t, "chatgpt.com", routeDomain(&a, ""))
	a.Type = AccountTypeAPIKey
	a.Platform = PlatformOpenCodeGo
	a.Credentials["api_protocol"] = APIProtocolAdaptive
	a.Credentials["api_base_urls"] = map[string]any{APIProtocolAnthropic: "https://a.example.org", APIProtocolChatCompletions: "https://b.example.org"}
	require.Empty(t, routeDomain(&a, ""))
	require.Empty(t, safeRouteLabel(&a, "https://api.example.org/v1?key=hidden"))
}

func TestRoutePerformanceFiltersAccountAndModel(t *testing.T) {
	a := routeFixture()
	rows := routePerformance([]Account{a}, []AdaptiveSchedulerModelSnapshot{
		{AccountID: 3, Platform: PlatformOpenAI, Model: "actual"},
		{AccountID: 4, Platform: PlatformOpenAI, Model: "deleted"},
		{AccountID: 3, Platform: PlatformAnthropic, Model: "another-platform"},
		{AccountID: 3, Platform: PlatformOpenAI, Model: "sk-secret"},
	})
	require.Len(t, rows, 1)
	require.Equal(t, "actual", rows[0].Model)
}
