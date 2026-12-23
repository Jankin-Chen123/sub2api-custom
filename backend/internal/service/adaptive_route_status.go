package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

type RouteEvidence struct {
	AccountID, GroupID                              int64
	Requested, Upstream, Endpoint, Health, Provider string
	Probe                                           bool
}

type routeEvidenceReader interface {
	AdaptiveRouteEvidence(context.Context, time.Time, time.Time, int) ([]RouteEvidence, error)
}

type RouteStatus struct {
	Accounts     []RouteAccount                   `json:"accounts"`
	RecentModels []AdaptiveSchedulerModelSnapshot `json:"recent_models"`
}

type RouteSchedule struct {
	Schedule string     `json:"schedule"`
	Until    *time.Time `json:"until,omitempty"`
}

type RouteAccount struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Domain string `json:"domain"`
	RouteSchedule
	Models []RouteModel `json:"models"`
}

type RouteModel struct {
	Name     string `json:"name"`
	Upstream string `json:"upstream,omitempty"`
	RouteSchedule
	Scopes []RouteScope `json:"scopes"`
}

type RouteScope struct {
	GroupID    int64  `json:"group_id,omitempty"`
	Group      string `json:"group,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	Health     string `json:"health,omitempty"`
	Probe      bool   `json:"probe,omitempty"`
	Protection string `json:"protection,omitempty"`
}

type adaptiveRouteCache struct {
	sync.Mutex
	expires time.Time
	value   *RouteStatus
}

func (s *OpsService) AdaptiveRouteStatus(ctx context.Context, settings *SettingService) (*RouteStatus, error) {
	if s == nil || s.accountRepo == nil || settings == nil {
		return nil, errors.New("status dependencies unavailable")
	}
	reader, ok := s.opsRepo.(routeEvidenceReader)
	if !ok {
		return nil, errors.New("route evidence unavailable")
	}
	cache := &s.routeStatus
	cache.Lock()
	defer cache.Unlock()
	if time.Now().Before(cache.expires) {
		return cache.value, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	accounts, err := s.accountRepo.ListAllWithFilters(ctx, "", "", "", "", 0, "")
	if err != nil {
		return nil, err
	}
	now := time.Now()
	evidence, err := reader.AdaptiveRouteEvidence(ctx, now.Add(-channelMonitorHealthStaleTTL), now, channelMonitorHealthMinSamples)
	if err != nil {
		return nil, err
	}
	config := settings.readAdaptiveSchedulerConfig(ctx)
	if config.loadError != "" {
		return nil, errors.New("cannot verify route protection settings")
	}
	policy := config.config.SupplierCircuit
	result := &RouteStatus{Accounts: buildRouteStatus(ctx, settings, s.openAIGatewayService, accounts, evidence, now, policy)}
	settings.ensureAdaptiveSchedulerStatsLoaded()
	result.RecentModels = routePerformance(accounts, settings.adaptiveScheduler.stats.snapshot(now).RecentModels)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cache.value = result
	cache.expires = now.Add(5 * time.Second)
	return result, nil
}

// Report the mapped upstream model across groups, never a deleted account or a credential.
func routePerformance(accounts []Account, recent []AdaptiveSchedulerModelSnapshot) []AdaptiveSchedulerModelSnapshot {
	byID := make(map[int64]*Account, len(accounts))
	for i := range accounts {
		byID[accounts[i].ID] = &accounts[i]
	}
	out := make([]AdaptiveSchedulerModelSnapshot, 0, len(recent))
	for _, row := range recent {
		a := byID[row.AccountID]
		if a != nil && a.Platform == row.Platform && routeModelName(a, row.Model) != "" {
			out = append(out, row)
		}
	}
	return out
}

// Only a hostname leaves the server. Never expose URL paths, query strings,
// proxy addresses, authorization data or upstream error bodies.
func routeDomain(a *Account, grokDefault string) string {
	raw := strings.TrimSpace(a.GetCredential("base_url"))
	switch {
	case a.IsCustomBaseURLEnabled() && a.GetCustomBaseURL() != "":
		raw = a.GetCustomBaseURL()
	case a.IsMultiProtocolAPIKey() && a.IsAdaptiveAPIProtocol():
		// One account may dispatch through unrelated sites. Without an unambiguous
		// hostname do not assign every model and error to its chat endpoint.
		var domain string
		for _, protocol := range []string{APIProtocolChatCompletions, APIProtocolResponses, APIProtocolAnthropic} {
			base := a.GetCNProtocolBaseURL(protocol)
			if base == "" {
				continue
			}
			next := routeHostname(a, base)
			if next == "" || (domain != "" && next != domain) {
				return ""
			}
			domain = next
		}
		return domain
	case a.IsMultiProtocolAPIKey():
		if a.IsAnthropicProtocol() {
			raw = a.GetAnthropicProtocolBaseURL()
		} else {
			raw = a.GetOpenAIBaseURL()
		}
	case a.IsOpenAIOAuthLike() && a.Platform == PlatformOpenAI:
		raw = "https://chatgpt.com"
	case a.Platform == PlatformOpenAI:
		raw = a.GetOpenAIBaseURL()
	case a.Platform == PlatformAnthropic:
		if base := a.GetAnthropicProtocolBaseURL(); base != "" {
			raw = base
		}
		if raw == "" {
			raw = "https://api.anthropic.com"
		}
	case a.Platform == PlatformGrok:
		raw = a.GetGrokBaseURLOr(grokDefault)
	case a.Platform == PlatformGemini && raw == "":
		if a.IsOAuth() {
			raw = "https://cloudcode-pa.googleapis.com"
		} else {
			raw = "https://generativelanguage.googleapis.com"
		}
	case a.Platform == PlatformAntigravity && raw == "":
		raw = resolveAntigravityForwardBaseURL(a)
	case a.Platform == PlatformTypeSafe:
		raw = a.GetTypeSafeBaseURL()
	case a.Platform == PlatformOllamaCloud && raw == "":
		raw = "https://ollama.com"
	}
	return routeHostname(a, raw)
}

func routeHostname(a *Account, raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if strings.Contains(host, "%") || strings.Contains(host, "@") {
		return ""
	}
	return safeRouteLabel(a, host)
}

func safeRouteLabel(a *Account, value string) string {
	if strings.Contains(value, "://") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "bearer ") {
		return ""
	}
	for _, key := range []string{"api_key", "access_token", "refresh_token", "session_token", "token", "password", "client_secret"} {
		if secret := a.GetCredential(key); secret != "" && (value == secret || (len(secret) >= 8 && strings.Contains(strings.ToLower(value), strings.ToLower(secret)))) {
			return ""
		}
	}
	return value
}

// Reconstruct the discovery cache key only. The normal fetch path refreshes
// stale entries in the background, which a status read must never trigger.
func routeDiscoveryKey(ctx context.Context, a *Account) string {
	req, err := buildOpenAIAPIKeyModelsRequest(ctx, a, func(raw string) (string, error) { return strings.TrimRight(strings.TrimSpace(raw), "/"), nil })
	if err != nil {
		return ""
	}
	return buildOpenAIModelsCacheKey(openAIModelsRequest{url: req.URL.String(), headers: req.Header, proxyURL: upstreamModelsProxyURL(a), accountID: a.ID, credentialAccountID: a.ID, standardModelsList: true})
}

func cachedRouteModels(ctx context.Context, gateway *OpenAIGatewayService, a *Account, now time.Time) []string {
	if gateway == nil || !a.IsOpenAI() || a.Type != AccountTypeAPIKey || a.IsShadow() {
		return nil
	}
	key := routeDiscoveryKey(ctx, a)
	if key == "" {
		return nil
	}
	response, state := gateway.openAIModelsCache.get(key, now)
	if state != openAIModelsCacheFresh || response == nil {
		return nil
	}
	var models struct{ Data []struct{ ID string } }
	if json.Unmarshal(response.Body, &models) != nil {
		return nil
	}
	var names []string
	for _, entry := range models.Data {
		if name := routeModelName(a, entry.ID); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func routeSchedule(a *Account, now time.Time) RouteSchedule {
	switch {
	case a.IsSchedulable():
		return RouteSchedule{Schedule: "eligible"}
	case a.Status == StatusError:
		return RouteSchedule{Schedule: "error"}
	case !a.IsActive() || !a.Schedulable:
		return RouteSchedule{Schedule: "disabled"}
	case a.AutoPauseOnExpired && a.ExpiresAt != nil && !now.Before(*a.ExpiresAt):
		return RouteSchedule{Schedule: "expired"}
	case a.SupportsAccountQuota() && a.IsQuotaExceeded():
		return RouteSchedule{Schedule: "quota"}
	}
	result := RouteSchedule{Schedule: "paused"}
	for _, r := range []RouteSchedule{{"rate_limited", a.RateLimitResetAt}, {"overloaded", a.OverloadUntil}, {"paused", a.TempUnschedulableUntil}} {
		if r.Until != nil && r.Until.After(now) && (result.Until == nil || r.Until.After(*result.Until)) {
			result = r
		}
	}
	return result
}

func routeModelName(a *Account, raw string) string {
	if strings.Contains(raw, "*") {
		return ""
	}
	return safeRouteLabel(a, safeGatewayModelCatalogID(a, raw))
}

func routeModelCatalog(ctx context.Context, a *Account, events []RouteEvidence, now time.Time, grokDefault string, discovered []string) map[string]string {
	out := map[string]string{}
	add := func(raw string) {
		name := routeModelName(a, raw)
		if name == "" || !a.IsModelSupported(name) {
			return
		}
		if _, ok := out[name]; ok {
			return
		}
		upstream := a.GetMappedModel(name)
		switch a.Platform {
		case PlatformOpenAI:
			upstream = resolveOpenAIAccountUpstreamModelForRequest(a, name, false)
		case PlatformAnthropic:
			upstream = resolveAccountUpstreamModel(a, name)
		}
		out[name] = routeModelName(a, upstream)
	}
	mapping := a.GetModelMapping()
	if len(mapping) == 0 || (a.IsOpenAIPassthroughEnabled() && !a.IsOpenAIPassthroughModelFilterEnabled()) {
		defaults := defaultModelsListCandidateIDs(a.Platform)
		if a.IsOllamaCloud() && len(a.GetOllamaCloudOutboundModels()) > 0 {
			defaults = a.GetOllamaCloudOutboundModels()
		}
		if a.IsMultiProtocolAPIKey() && a.Platform != PlatformOpenCodeGo && !a.IsOllamaCloud() {
			defaults = nil
		}
		for _, name := range defaults {
			add(name)
		}
	} else {
		for name := range mapping {
			add(name)
		}
	}
	for _, name := range discovered {
		add(name)
	}
	if a.IsGrok() {
		snap := parseGrokObservedModels(a.Extra)
		if snap != nil {
			scope, err := NewGrokCatalogScope(a.ID, a.Type, buildOpenAIModelsURL(a.GetGrokBaseURLOr(grokDefault)))
			if err == nil && grokObservedSnapshotFresh(snap, scope, now) {
				for _, name := range snap.Models {
					add(name)
				}
			}
		}
	}
	if _, ok := a.Extra[GatewayModelCatalogVerificationExtraKey]; ok && !a.IsGrokOAuth() {
		observation := gatewayModelCatalogObservation(a)
		if (&AccountTestService{}).gatewayModelCatalogView(ctx, a, observation, now).State == gatewayModelCatalogVerified {
			for _, name := range observation.ListedModels {
				add(name)
			}
		}
	}
	for _, e := range events {
		if e.Health == "healthy" || e.Probe {
			add(e.Requested)
		}
	}
	return out
}

func routeEndpoint(endpoint string) string {
	switch endpoint {
	case "/v1/responses", "/v1/chat/completions", "/v1/messages", "/v1/images/generations", "/v1/images/edits", "/v1/completions", "/v1/embeddings", "/v1/responses/compact":
		return endpoint
	}
	return ""
}

func buildRouteStatus(ctx context.Context, settings *SettingService, gateway *OpenAIGatewayService, accounts []Account, events []RouteEvidence, now time.Time, policy GatewaySupplierCircuitPolicy) []RouteAccount {
	byID := map[int64][]RouteEvidence{}
	for _, e := range events {
		byID[e.AccountID] = append(byID[e.AccountID], e)
	}
	out := make([]RouteAccount, 0, len(accounts))
	accountsByID := make(map[int64]*Account, len(accounts))
	for i := range accounts {
		accountsByID[accounts[i].ID] = &accounts[i]
	}
	var grokDefault string
	for i := range accounts {
		a := &accounts[i]
		if a.IsGrokOAuth() && grokDefault == "" {
			grokDefault = settings.GetGrokDefaultBaseURL(ctx)
		}
		def := ""
		if a.IsGrokOAuth() {
			def = grokDefault
		}
		row := RouteAccount{ID: a.ID, Name: safeRouteLabel(a, a.Name), Domain: routeDomain(a, def), RouteSchedule: routeSchedule(a, now), Models: []RouteModel{}}
		if a.IsShadow() {
			if parent := accountsByID[*a.ParentAccountID]; parent != nil {
				row.Domain = routeDomain(parent, def)
			}
			if row.Schedule == "eligible" && !parentHealthyForShadow(a, func(id int64) *Account { return accountsByID[id] }) {
				row.Schedule = "paused"
			}
		}
		groups := map[int64]string{}
		for _, g := range a.Groups {
			if g != nil {
				groups[g.ID] = safeRouteLabel(a, g.Name)
			}
		}
		for _, id := range a.GroupIDs {
			if _, ok := groups[id]; !ok {
				groups[id] = ""
			}
		}
		scoped := map[string][]RouteEvidence{}
		var validEvents []RouteEvidence
		for _, e := range byID[a.ID] {
			if _, ok := groups[e.GroupID]; !ok && e.GroupID != 0 {
				continue
			}
			if e.Probe && e.Provider != "" && normalizeChannelMonitorHealthProvider(e.Provider) != normalizeChannelMonitorHealthProvider(a.Platform) {
				continue
			}
			scoped[e.Requested] = append(scoped[e.Requested], e)
			validEvents = append(validEvents, e)
		}
		for name, upstream := range routeModelCatalog(ctx, a, validEvents, now, def, cachedRouteModels(ctx, gateway, a, now)) {
			model := RouteModel{Name: name, Upstream: upstream, RouteSchedule: row.RouteSchedule, Scopes: []RouteScope{}}
			if row.Schedule == "eligible" && !a.IsSchedulableForModelWithContext(ctx, name) {
				model.Schedule = "model_limited"
				if remaining := a.GetModelRateLimitRemainingTimeWithContext(ctx, name); remaining > 0 {
					until := now.Add(remaining)
					model.Until = &until
				}
			}
			// Probes are scoped to the requested alias and group. Real traffic on
			// another group or an obsolete mapping must not mask them.
			real := map[int64]bool{}
			for _, e := range scoped[name] {
				if e.Probe || (e.Upstream != "" && e.Upstream != upstream) {
					continue
				}
				real[e.GroupID] = true
				model.Scopes = append(model.Scopes, RouteScope{GroupID: e.GroupID, Group: groups[e.GroupID], Endpoint: routeEndpoint(e.Endpoint), Health: e.Health})
			}
			for _, e := range scoped[name] {
				if e.Probe && !real[e.GroupID] {
					model.Scopes = append(model.Scopes, RouteScope{GroupID: e.GroupID, Group: groups[e.GroupID], Health: e.Health, Probe: true})
				}
			}
			if settings != nil && policy.Mode == AdaptiveSchedulerEnforce && policy.RolloutPercent > 0 {
				applyRouteProtection(settings, now, a, &model, groups)
			}
			sort.Slice(model.Scopes, func(i, j int) bool {
				x, y := model.Scopes[i], model.Scopes[j]
				if x.GroupID != y.GroupID {
					return x.GroupID < y.GroupID
				}
				return x.Endpoint < y.Endpoint
			})
			row.Models = append(row.Models, model)
		}
		sort.Slice(row.Models, func(i, j int) bool { return row.Models[i].Name < row.Models[j].Name })
		out = append(out, row)
	}
	return out
}

func applyRouteProtection(settings *SettingService, now time.Time, a *Account, model *RouteModel, groups map[int64]string) {
	protocol, endpoint := AdaptiveSchedulerResponses, "/v1/responses"
	if a.Platform == PlatformAnthropic {
		protocol, endpoint = AdaptiveSchedulerMessages, "/v1/messages"
	}
	if !gatewaySupplierSupportsRoute(protocol, a) {
		return
	}
	for id, group := range groups {
		if routeCompositeGroup(a, id) {
			continue
		}
		target := gatewaySupplierAccountTarget(id, protocol, a, model.Upstream)
		if target.accountID == 0 {
			continue
		}
		phase := settings.adaptiveScheduler.supplier.phase(now, target.route)
		if phase == gatewaySupplierClosed {
			continue
		}
		protection := "protected"
		if phase == gatewaySupplierReady || phase == gatewaySupplierProbing {
			protection = "recovering"
		}
		found := false
		for i := range model.Scopes {
			scope := &model.Scopes[i]
			if scope.GroupID == id && scope.Endpoint == endpoint {
				scope.Protection = protection
				found = true
			}
		}
		if !found {
			model.Scopes = append(model.Scopes, RouteScope{GroupID: id, Group: group, Endpoint: endpoint, Protection: protection})
		}
	}
}

func routeCompositeGroup(a *Account, id int64) bool {
	for _, g := range a.Groups {
		if g != nil && g.ID == id {
			return g.Platform == PlatformComposite
		}
	}
	return false
}
