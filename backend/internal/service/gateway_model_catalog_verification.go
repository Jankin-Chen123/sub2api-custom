package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

const (
	GatewayModelCatalogVerificationExtraKey = "gateway_model_catalog_verification"
	gatewayModelCatalogCheckTimeout         = 8 * time.Second
	gatewayModelCatalogVerificationTTL      = 30 * time.Minute
	gatewayModelCatalogMappingLimit         = 200
)

const (
	gatewayModelCatalogNotChecked  = "not_checked"
	gatewayModelCatalogVerified    = "verified"
	gatewayModelCatalogUnavailable = "unavailable"
	gatewayModelCatalogUnsupported = "unsupported"
	gatewayModelCatalogStale       = "stale"
)

type GatewayModelCatalogMapping struct {
	RequestedModel string `json:"requested_model"`
	UpstreamModel  string `json:"upstream_model,omitempty"`
	Status         string `json:"status"`
}

type GatewayModelCatalogCooldown struct {
	UpstreamModel string `json:"upstream_model"`
	ExpiresAt     string `json:"expires_at"`
}

// GatewayModelCatalogVerification is an administrator view of the saved
// configuration's catalogue evidence and currently active model cooling.
type GatewayModelCatalogVerification struct {
	State           string                        `json:"state"`
	CheckedAt       string                        `json:"checked_at,omitempty"`
	Mappings        []GatewayModelCatalogMapping  `json:"mappings"`
	ModelCooldowns  []GatewayModelCatalogCooldown `json:"model_cooldowns"`
	RecoveredModels []string                      `json:"recovered_models"`
}

// GatewayModelCatalogObservation is server-owned account state. Its identity
// and recovery history stay in storage and are never included in the admin view.
type GatewayModelCatalogObservation struct {
	Identity        string               `json:"identity"`
	State           string               `json:"state"`
	CheckedAt       string               `json:"checked_at"`
	Partial         bool                 `json:"partial,omitempty"`
	ListedModels    []string             `json:"listed_models,omitempty"`
	RecoveredModels []string             `json:"recovered_models,omitempty"`
	LastRecovered   map[string]time.Time `json:"last_recovered,omitempty"`
}

type gatewayModelCatalogVerificationRepository interface {
	CommitGatewayModelCatalogVerification(context.Context, *Account, GatewayModelCatalogObservation) (bool, error)
}

var gatewayModelCatalogIDPattern = regexp.MustCompile(`^[A-Za-z0-9*][A-Za-z0-9._:/+@*\[\]-]{0,127}$`)

func safeGatewayModelCatalogID(account *Account, model string) string {
	model = strings.TrimSpace(model)
	lower := strings.ToLower(model)
	if !gatewayModelCatalogIDPattern.MatchString(model) || strings.Contains(model, "://") ||
		strings.HasPrefix(lower, "sk-") || strings.HasPrefix(lower, "sk_") || strings.HasPrefix(lower, "eyj") {
		return ""
	}
	for _, name := range []string{"api_key", "access_token", "refresh_token", "session_token", "token", "password", "client_secret"} {
		if model == account.GetCredential(name) {
			return ""
		}
	}
	return model
}

func (s *AccountTestService) gatewayModelCatalogIdentity(ctx context.Context, account *Account) string {
	scope := struct {
		AccountID         int64
		Platform          string
		Type              string
		Credentials       map[string]any
		ProxyID           *int64
		ProxyURL          string
		ProxyRevision     time.Time
		AnthropicAuth     string
		OpenAIPassthrough bool
		GrokBaseURL       string
	}{
		AccountID: account.ID, Platform: account.Platform, Type: account.Type, Credentials: account.Credentials,
		ProxyID: account.ProxyID, ProxyURL: upstreamModelsProxyURL(account), AnthropicAuth: account.GetAnthropicAPIKeyAuthScheme(),
		OpenAIPassthrough: account.IsOpenAIPassthroughEnabled(),
	}
	if account.Proxy != nil {
		scope.ProxyRevision = account.Proxy.UpdatedAt.UTC()
	}
	if account.IsGrokOAuth() && s.settingService != nil {
		scope.GrokBaseURL = s.settingService.ResolveGrokBaseURL(ctx, account)
	}
	raw, err := json.Marshal(scope)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func gatewayModelCatalogObservation(account *Account) GatewayModelCatalogObservation {
	var observation GatewayModelCatalogObservation
	raw, err := json.Marshal(account.Extra[GatewayModelCatalogVerificationExtraKey])
	if err != nil || json.Unmarshal(raw, &observation) != nil {
		return GatewayModelCatalogObservation{}
	}
	return observation
}

func (s *AccountTestService) GetGatewayModelCatalogVerification(ctx context.Context, account *Account) *GatewayModelCatalogVerification {
	if s == nil || account == nil {
		return nil
	}
	return s.gatewayModelCatalogView(ctx, account, gatewayModelCatalogObservation(account), time.Now().UTC())
}

func (s *AccountTestService) gatewayModelCatalogView(ctx context.Context, account *Account, observation GatewayModelCatalogObservation, now time.Time) *GatewayModelCatalogVerification {
	view := &GatewayModelCatalogVerification{
		State: gatewayModelCatalogNotChecked, Mappings: gatewayModelCatalogMappings(account),
		ModelCooldowns: gatewayCurrentModelCatalogCooldowns(account, now), RecoveredModels: []string{},
	}
	if observation.State == "" {
		return view
	}
	checkedAt, err := time.Parse(time.RFC3339, observation.CheckedAt)
	if err == nil {
		view.CheckedAt = checkedAt.UTC().Format(time.RFC3339)
	}
	if observation.State == gatewayModelCatalogStale {
		view.State = gatewayModelCatalogStale
		return view
	}
	if err != nil || now.Before(checkedAt) || now.Sub(checkedAt) >= gatewayModelCatalogVerificationTTL ||
		observation.Identity == "" || observation.Identity != s.gatewayModelCatalogIdentity(ctx, account) {
		view.State = gatewayModelCatalogStale
		return view
	}
	switch observation.State {
	case gatewayModelCatalogVerified, gatewayModelCatalogUnavailable, gatewayModelCatalogUnsupported:
		view.State = observation.State
	}
	if view.State != gatewayModelCatalogVerified {
		return view
	}
	listed := make(map[string]bool, len(observation.ListedModels))
	for _, model := range observation.ListedModels {
		listed[model] = true
	}
	for i, mapping := range view.Mappings {
		target := gatewayModelCatalogComparableTarget(account, mapping)
		if target == "" {
			continue
		}
		status := "not_listed"
		if listed[target] {
			status = "listed"
		} else if observation.Partial {
			continue
		}
		view.Mappings[i].Status = status
	}
	for _, model := range observation.RecoveredModels {
		if safeGatewayModelCatalogID(account, model) == model {
			view.RecoveredModels = append(view.RecoveredModels, model)
		}
	}
	return view
}

func gatewayModelCatalogMappings(account *Account) []GatewayModelCatalogMapping {
	raw := stringMappingFromRaw(account.Credentials["model_mapping"])
	mappings := make([]GatewayModelCatalogMapping, 0, min(len(raw), gatewayModelCatalogMappingLimit))
	for key, target := range raw {
		requested := safeGatewayModelCatalogID(account, key)
		if requested == "" {
			continue
		}
		mappings = append(mappings, GatewayModelCatalogMapping{
			RequestedModel: requested, UpstreamModel: safeGatewayModelCatalogID(account, target), Status: "unverifiable",
		})
	}
	sort.Slice(mappings, func(i, j int) bool { return mappings[i].RequestedModel < mappings[j].RequestedModel })
	return mappings[:min(len(mappings), gatewayModelCatalogMappingLimit)]
}

func gatewayModelCatalogComparableTarget(account *Account, mapping GatewayModelCatalogMapping) string {
	target := mapping.UpstreamModel
	if strings.Contains(mapping.RequestedModel, "*") || strings.Contains(target, "*") ||
		(account.IsOpenAIPassthroughEnabled() && mapping.RequestedModel != target) ||
		(account.IsMultiProtocolAPIKey() && account.GetAPIProtocol() != APIProtocolChatCompletions) ||
		gatewayModelCatalogUsesScopedHeaders(account) {
		return ""
	}
	if account.IsGrok() && (grokDiagnosticBareAlias(target) || grokDiagnosticIndependentCapability(target)) {
		return ""
	}
	if account.IsGrok() {
		return grokDiagnosticObservedID(target)
	}
	if account.IsGemini() {
		return strings.TrimPrefix(target, "models/")
	}
	return target
}

func gatewayCurrentModelCatalogCooldowns(account *Account, now time.Time) []GatewayModelCatalogCooldown {
	cooldowns := []GatewayModelCatalogCooldown{}
	limits, _ := account.Extra[modelRateLimitsKey].(map[string]any)
	for model, value := range limits {
		if safe := safeGatewayModelCatalogID(account, model); safe == "" || safe != model || strings.Contains(model, "*") ||
			account.modelRateLimitReason(model) != string(GatewayFailureReasonUpstreamModel) {
			continue
		}
		data, _ := value.(map[string]any)
		raw, _ := data["rate_limit_reset_at"].(string)
		expiresAt, err := time.Parse(time.RFC3339, raw)
		if err == nil && expiresAt.After(now) {
			cooldowns = append(cooldowns, GatewayModelCatalogCooldown{UpstreamModel: model, ExpiresAt: expiresAt.UTC().Format(time.RFC3339)})
		}
	}
	sort.Slice(cooldowns, func(i, j int) bool { return cooldowns[i].UpstreamModel < cooldowns[j].UpstreamModel })
	return cooldowns[:min(len(cooldowns), gatewayModelCatalogMappingLimit)]
}

// VerifyGatewayModelCatalog checks a fresh list using the saved account. The
// listing and the conditional commit never share a database transaction.
func (s *AccountTestService) VerifyGatewayModelCatalog(ctx context.Context, account *Account) (*GatewayModelCatalogVerification, error) {
	if s == nil || account == nil || account.ID <= 0 {
		return nil, fmt.Errorf("gateway model catalogue account unavailable")
	}
	repo, ok := s.accountRepo.(gatewayModelCatalogVerificationRepository)
	if !ok {
		return nil, fmt.Errorf("gateway model catalogue persistence unavailable")
	}
	ctxFetch, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(ctx), gatewayModelCatalogCheckTimeout)
	identity := s.gatewayModelCatalogIdentity(ctxFetch, account)
	var models []string
	var body []byte
	var req *http.Request
	var err error
	if account.ProxyID == nil || (account.Proxy != nil && account.Proxy.IsActive() && !account.Proxy.IsExpired(time.Now())) {
		models, body, req, err = s.fetchUpstreamModelListRequest(ctxFetch, account)
	}
	cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	native := gatewayModelCatalogNativeAPIKey(account)
	exactIDs := map[string]bool(nil)
	if native {
		exactIDs = gatewayNativeCatalogModelIDs(body)
		models = make([]string, 0, len(exactIDs))
		for model := range exactIDs {
			models = append(models, model)
		}
	}

	now := time.Now().UTC()
	observation := GatewayModelCatalogObservation{
		Identity: identity, State: gatewayModelCatalogVerified, CheckedAt: now.Format(time.RFC3339),
		LastRecovered: gatewayRecentModelCatalogRecoveries(gatewayModelCatalogObservation(account), now),
		Partial:       gjson.GetBytes(body, "has_more").Bool() || gjson.GetBytes(body, "nextPageToken").Str != "" || gjson.GetBytes(body, "next_page_token").Str != "",
	}
	if err != nil || len(models) == 0 || gjson.GetBytes(body, "error").Type != gjson.Null {
		observation.State = gatewayModelCatalogUnavailable
		var syncErr *UpstreamModelSyncError
		if upstreamModelListEndpointUnsupported(err) || (errors.As(err, &syncErr) && syncErr.Kind == UpstreamModelSyncErrorUnsupported) {
			observation.State = gatewayModelCatalogUnsupported
		}
	}
	if observation.Identity == "" {
		observation.State = gatewayModelCatalogUnavailable
	}
	if observation.State == gatewayModelCatalogVerified {
		observation.ListedModels = gatewayListedMappedModels(account, models)
		if gatewayModelCatalogRecoveryEligible(account) && account.IsSchedulable() && gatewayModelCatalogMatchesInferenceRoute(account, req) {
			for _, cooldown := range gatewayCurrentModelCatalogCooldowns(account, now) {
				model := cooldown.UpstreamModel
				if exactIDs[model] && observation.LastRecovered[model].IsZero() {
					observation.RecoveredModels = append(observation.RecoveredModels, model)
					observation.LastRecovered[model] = now
				}
			}
		}
	}

	committed, err := repo.CommitGatewayModelCatalogVerification(ctx, account, observation)
	if err != nil {
		return nil, err
	}
	latest, err := s.accountRepo.GetByID(ctx, account.ID)
	if err != nil {
		return nil, err
	}
	if latest == nil {
		return nil, ErrAccountNotFound
	}
	if !committed {
		return s.gatewayModelCatalogView(ctx, latest, GatewayModelCatalogObservation{State: gatewayModelCatalogStale, CheckedAt: observation.CheckedAt}, now), nil
	}
	return s.GetGatewayModelCatalogVerification(ctx, latest), nil
}

func gatewayRecentModelCatalogRecoveries(previous GatewayModelCatalogObservation, now time.Time) map[string]time.Time {
	recent := make(map[string]time.Time)
	for model, at := range previous.LastRecovered {
		// A slightly faster peer must not lose its recovery marker when the
		// next verification runs on a different instance.
		if !at.IsZero() && now.Sub(at) < gatewayModelCooldown {
			recent[model] = at
		}
	}
	return recent
}

func gatewayListedMappedModels(account *Account, models []string) []string {
	live := make(map[string]bool, len(models))
	for _, model := range models {
		live[model] = true
	}
	var listed []string
	for _, mapping := range gatewayModelCatalogMappings(account) {
		target := gatewayModelCatalogComparableTarget(account, mapping)
		if target != "" && live[target] {
			listed = append(listed, target)
		}
	}
	return dedupeAndSortModelIDs(listed)
}

func gatewayModelCatalogRecoveryEligible(account *Account) bool {
	return gatewayModelCatalogNativeAPIKey(account) && !gatewayModelCatalogUsesScopedHeaders(account)
}

func gatewayModelCatalogNativeAPIKey(account *Account) bool {
	return account.Type == AccountTypeAPIKey && !account.IsMultiProtocolAPIKey() &&
		(account.Platform == PlatformAnthropic || account.Platform == PlatformOpenAI)
}

func gatewayModelCatalogUsesScopedHeaders(account *Account) bool {
	for _, value := range stringMappingFromRaw(account.Credentials[credKeyHeaderOverrides]) {
		if headerOverrideHasVariable(value) {
			return true
		}
	}
	return false
}

func gatewayModelCatalogMatchesInferenceRoute(account *Account, req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodGet {
		return false
	}
	inference := buildOpenAIResponsesURL(account.GetOpenAIBaseURL())
	endpoint := "/responses"
	if account.Platform == PlatformAnthropic {
		inference = buildAnthropicMessagesURL(account.GetBaseURL())
		endpoint = "/messages"
	}
	target, err := url.Parse(inference)
	return err == nil && req.URL.Scheme == target.Scheme && strings.EqualFold(req.URL.Host, target.Host) &&
		req.URL.EscapedPath() == strings.TrimSuffix(target.EscapedPath(), endpoint)+"/models"
}

// Early recovery requires an exact ID in the standard provider format. An
// alternate display name, enrichment result, or error envelope cannot qualify.
func gatewayNativeCatalogModelIDs(body []byte) map[string]bool {
	ids := make(map[string]bool)
	data := gjson.GetBytes(body, "data")
	if !gjson.ValidBytes(body) || !data.IsArray() || gjson.GetBytes(body, "error").Type != gjson.Null {
		return ids
	}
	for _, model := range data.Array() {
		if id := model.Get("id"); id.Type == gjson.String {
			ids[id.Str] = true
		}
	}
	return ids
}
