package service

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/stretchr/testify/require"
)

type gatewayCatalogTestRepository struct {
	AccountRepository
	account      Account
	beforeCommit func(*Account)
}

func (r *gatewayCatalogTestRepository) GetByID(_ context.Context, id int64) (*Account, error) {
	if id != r.account.ID {
		return nil, ErrAccountNotFound
	}
	snapshot := r.account
	snapshot.Credentials = maps.Clone(snapshot.Credentials)
	snapshot.Extra = maps.Clone(snapshot.Extra)
	return &snapshot, nil
}

func (r *gatewayCatalogTestRepository) CommitGatewayModelCatalogVerification(_ context.Context, checked *Account, observation GatewayModelCatalogObservation) (bool, error) {
	if r.beforeCommit != nil {
		r.beforeCommit(&r.account)
	}
	if !r.account.UpdatedAt.Equal(checked.UpdatedAt) {
		return false, nil
	}
	r.account.Extra[GatewayModelCatalogVerificationExtraKey] = observation
	for _, model := range observation.RecoveredModels {
		clearAccountModelRateLimitSnapshot(&r.account, model)
	}
	r.account.UpdatedAt = r.account.UpdatedAt.Add(time.Second)
	return true, nil
}

type gatewayCatalogTestUpstream struct {
	HTTPUpstream
	requests []*http.Request
	status   int
	body     string
}

func (u *gatewayCatalogTestUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	u.requests = append(u.requests, req)
	return &http.Response{StatusCode: u.status, Body: io.NopCloser(strings.NewReader(u.body))}, nil
}

func gatewayCatalogTestService() (*AccountTestService, *gatewayCatalogTestRepository, *gatewayCatalogTestUpstream) {
	now := time.Now().UTC()
	repo := &gatewayCatalogTestRepository{account: Account{
		ID: 71, Status: StatusActive, Type: AccountTypeAPIKey, Platform: PlatformAnthropic,
		Schedulable: true, UpdatedAt: now, Extra: map[string]any{},
		Credentials: map[string]any{
			"api_key": "catalog-credential-sentinel", "base_url": "https://upstream-catalog.private.test",
			"model_mapping": map[string]any{
				"public-listed": "claude-listed", "public-absent": "claude-absent", "claude-*": "*",
				"public-sensitive": "catalog-credential-sentinel", "https://secret-url.private.test": "claude-listed",
			},
		},
	}}
	setAccountModelRateLimitSnapshot(&repo.account, "claude-listed", now.Add(gatewayModelCooldown), string(GatewayFailureReasonUpstreamModel), now)
	setAccountModelRateLimitSnapshot(&repo.account, "claude-absent", now.Add(gatewayModelCooldown), string(GatewayFailureReasonUpstreamModel), now)
	setAccountModelRateLimitSnapshot(&repo.account, "claude-manual", now.Add(gatewayModelCooldown), "manual", now)
	upstream := &gatewayCatalogTestUpstream{
		status: http.StatusOK, body: `{"data":[{"id":"claude-listed"},{"id":"claude-manual"},{"id":"catalog-credential-sentinel"}]}`,
	}
	return &AccountTestService{accountRepo: repo, httpUpstream: upstream, cfg: &config.Config{}}, repo, upstream
}

func TestGatewayModelCatalogVerificationUsesLiveEvidenceAndLimitsEarlyRecovery(t *testing.T) {
	ctx := t.Context()
	svc, repo, upstream := gatewayCatalogTestService()
	check := func() *GatewayModelCatalogVerification {
		account, err := repo.GetByID(ctx, 71)
		require.NoError(t, err)
		result, err := svc.VerifyGatewayModelCatalog(ctx, account)
		require.NoError(t, err)
		return result
	}

	unchecked := svc.GetGatewayModelCatalogVerification(ctx, &repo.account)
	require.Equal(t, "not_checked", unchecked.State)
	require.Len(t, unchecked.ModelCooldowns, 2)
	require.Empty(t, upstream.requests)

	result := check()
	require.Equal(t, "verified", result.State)
	require.Equal(t, []GatewayModelCatalogMapping{
		{RequestedModel: "claude-*", UpstreamModel: "*", Status: "unverifiable"},
		{RequestedModel: "public-absent", UpstreamModel: "claude-absent", Status: "not_listed"},
		{RequestedModel: "public-listed", UpstreamModel: "claude-listed", Status: "listed"},
		{RequestedModel: "public-sensitive", Status: "unverifiable"},
	}, result.Mappings)
	require.Equal(t, []string{"claude-listed"}, result.RecoveredModels)
	require.Len(t, result.ModelCooldowns, 1)
	require.Equal(t, "claude-absent", result.ModelCooldowns[0].UpstreamModel)
	require.Greater(t, repo.account.getRateLimitRemainingForKey("claude-manual"), time.Duration(0))
	require.Len(t, upstream.requests, 1)
	request := upstream.requests[0]
	require.Equal(t, http.MethodGet, request.Method)
	require.Equal(t, "/v1/models", request.URL.Path)
	require.Equal(t, "catalog-credential-sentinel", request.Header.Get("x-api-key"))
	require.True(t, HTTPUpstreamRedirectsDisabled(request.Context()))
	require.Nil(t, request.Body)
	safe, err := json.Marshal(result)
	require.NoError(t, err)
	for _, secret := range []string{"catalog-credential-sentinel", "upstream-catalog.private.test", "secret-url.private.test", "last_recovered", "identity"} {
		require.NotContains(t, string(safe), secret)
	}

	// A new inference rejection recreates the exact same cooldown. The account
	// observation, not the removed cooldown entry, retains the five-minute guard.
	now := time.Now()
	setAccountModelRateLimitSnapshot(&repo.account, "claude-listed", now.Add(gatewayModelCooldown), string(GatewayFailureReasonUpstreamModel), now)
	repo.account.UpdatedAt = repo.account.UpdatedAt.Add(time.Second)
	again := check()
	require.Empty(t, again.RecoveredModels)
	require.Greater(t, repo.account.getRateLimitRemainingForKey("claude-listed"), time.Duration(0))
	observation := gatewayModelCatalogObservation(&repo.account)
	observation.LastRecovered["claude-listed"] = time.Now().Add(15 * time.Second)
	repo.account.Extra[GatewayModelCatalogVerificationExtraKey] = observation
	require.Empty(t, check().RecoveredModels, "a slightly faster peer's recovery marker must survive")
	require.Greater(t, repo.account.getRateLimitRemainingForKey("claude-listed"), time.Duration(0))
	observation = gatewayModelCatalogObservation(&repo.account)
	observation.LastRecovered["claude-listed"] = time.Now().Add(-gatewayModelCooldown - time.Second)
	repo.account.Extra[GatewayModelCatalogVerificationExtraKey] = observation
	require.Equal(t, []string{"claude-listed"}, check().RecoveredModels)
}

func TestGatewayModelCatalogVerificationRejectsUncertainEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		state  string
		change func(*Account)
	}{
		{name: "models route unsupported", status: http.StatusMethodNotAllowed, body: "provider private details", state: "unsupported"},
		{name: "display name is not an ID", body: `{"data":[{"name":"claude-listed"}]}`, state: "unavailable"},
		{name: "ambiguous successful response", body: `{"error":{"message":"provider private details"},"data":[{"id":"claude-listed"}]}`, state: "unavailable"},
		{name: "empty directory", body: `{"data":[]}`, state: "unavailable"},
		{name: "auth rejected", status: http.StatusForbidden, body: "provider private details", state: "unavailable"},
		{
			name: "different forwarding path", body: `{"data":[{"id":"claude-listed"}]}`, state: "verified",
			change: func(account *Account) { account.Credentials["base_url"] = "https://upstream-catalog.private.test/v1" },
		},
		{
			name: "request-specific authentication", body: `{"data":[{"id":"claude-listed"}]}`, state: "verified",
			change: func(account *Account) {
				account.Credentials[credKeyHeaderOverrides] = map[string]any{"x-tenant": "{{user_id}}"}
			},
		},
		{
			name: "manual account pause", body: `{"data":[{"id":"claude-listed"}]}`, state: "verified",
			change: func(account *Account) {
				until := time.Now().Add(time.Minute)
				account.TempUnschedulableUntil = &until
				account.TempUnschedulableReason = "manual pause"
			},
		},
		{name: "partial page omits target", body: `{"data":[{"id":"claude-some-other"}],"has_more":true}`, state: "verified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, upstream := gatewayCatalogTestService()
			upstream.body = tc.body
			if tc.status != 0 {
				upstream.status = tc.status
			}
			if tc.change != nil {
				tc.change(&repo.account)
			}
			account, err := repo.GetByID(t.Context(), 71)
			require.NoError(t, err)
			result, err := svc.VerifyGatewayModelCatalog(t.Context(), account)
			require.NoError(t, err)
			require.Equal(t, tc.state, result.State)
			require.Empty(t, result.RecoveredModels)
			require.Len(t, result.ModelCooldowns, 2)
			require.Len(t, upstream.requests, 1)
			if tc.name == "partial page omits target" {
				require.Equal(t, "unverifiable", result.Mappings[1].Status)
			}
		})
	}
}

func TestGatewayModelCatalogVerificationLosesRevisionRace(t *testing.T) {
	ctx := t.Context()
	svc, repo, upstream := gatewayCatalogTestService()
	account, err := repo.GetByID(ctx, 71)
	require.NoError(t, err)
	_, err = svc.VerifyGatewayModelCatalog(ctx, account)
	require.NoError(t, err)
	repo.account.Credentials["api_key"] = "rotated-catalog-credential"
	require.Equal(t, "stale", svc.GetGatewayModelCatalogVerification(ctx, &repo.account).State)
	repo.beforeCommit = func(account *Account) {
		account.Credentials["model_mapping"] = map[string]any{"changed": "claude-absent"}
		account.UpdatedAt = account.UpdatedAt.Add(time.Second)
	}
	now := time.Now()
	setAccountModelRateLimitSnapshot(&repo.account, "claude-listed", now.Add(gatewayModelCooldown), string(GatewayFailureReasonUpstreamModel), now)
	account, err = repo.GetByID(ctx, 71)
	require.NoError(t, err)
	result, err := svc.VerifyGatewayModelCatalog(ctx, account)
	require.NoError(t, err)
	require.Equal(t, "stale", result.State)
	require.Empty(t, result.RecoveredModels)
	require.Equal(t, []GatewayModelCatalogMapping{{RequestedModel: "changed", UpstreamModel: "claude-absent", Status: "unverifiable"}}, result.Mappings)
	require.Len(t, result.ModelCooldowns, 2)
	require.Len(t, upstream.requests, 2)
}
