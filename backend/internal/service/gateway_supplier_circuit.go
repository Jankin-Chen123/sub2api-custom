package service

import (
	"context"
	"errors"
	"hash/maphash"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tidwall/gjson"
)

const (
	gatewaySupplierMaxRoutes    = 512
	gatewaySupplierEvidenceSize = 8
	gatewaySupplierWindow       = 30 * time.Second
	gatewaySupplierRouteTTL     = 10 * time.Minute
	gatewaySupplierMinCooldown  = 20 * time.Second
	gatewaySupplierMaxCooldown  = 2 * time.Minute
	gatewaySupplierNeutralDelay = 2 * time.Second
)

type GatewaySupplierCircuitTelemetry struct {
	TrackedRoutes    int   `json:"tracked_routes"`
	OpenRoutes       int   `json:"open_routes"`
	HalfOpenRoutes   int   `json:"half_open_routes"`
	Opened           int64 `json:"opened"`
	WouldAvoid       int64 `json:"would_avoid"`
	Avoided          int64 `json:"avoided"`
	HalfOpenAttempts int64 `json:"half_open_attempts"`
	Recovered        int64 `json:"recovered"`
}

type gatewaySupplierRoute struct {
	groupID  int64
	protocol AdaptiveSchedulerProtocol
	endpoint uint64
	proxy    uint64
	model    uint64
}

type gatewaySupplierTarget struct {
	route      gatewaySupplierRoute
	accountID  int64
	credential uint64
}

type gatewaySupplierEvidence struct {
	request    uint64
	credential uint64
	accountID  int64
	at         time.Time
}

type gatewaySupplierProbe struct {
	route      gatewaySupplierRoute
	generation uint64
	stop       func() bool
}

type gatewaySupplierRouteState struct {
	evidence        [gatewaySupplierEvidenceSize]gatewaySupplierEvidence
	evidenceCount   int
	lastSeen        time.Time
	discardBefore   time.Time
	openUntil       time.Time
	cooldown        time.Duration
	probeGeneration uint64
	probeInFlight   bool
}

type gatewaySupplierPhase uint8

const (
	gatewaySupplierClosed gatewaySupplierPhase = iota
	gatewaySupplierOpen
	gatewaySupplierReady
	gatewaySupplierProbing
)

func (s *gatewaySupplierRouteState) phase(now time.Time) gatewaySupplierPhase {
	switch {
	case s == nil || s.openUntil.IsZero():
		return gatewaySupplierClosed
	case s.probeGeneration != 0:
		return gatewaySupplierProbing
	case now.Before(s.openUntil):
		return gatewaySupplierOpen
	default:
		return gatewaySupplierReady
	}
}

type gatewaySupplierOutcome uint8

const (
	gatewaySupplierNeutral gatewaySupplierOutcome = iota
	gatewaySupplierFailure
	gatewaySupplierSuccess
)

// Evidence and leases live in one application process. A bounded route table
// and a fixed evidence array per route keep failed upstreams from growing memory.
type gatewaySupplierCircuit struct {
	mu         sync.Mutex
	routes     map[gatewaySupplierRoute]*gatewaySupplierRouteState
	generation uint64
	pruneAfter time.Time
	counts     GatewaySupplierCircuitTelemetry
}

func (c *gatewaySupplierCircuit) phase(now time.Time, route gatewaySupplierRoute) gatewaySupplierPhase {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.routes[route]
	if state == nil || (state.probeGeneration == 0 && now.Sub(state.lastSeen) >= gatewaySupplierRouteTTL) {
		return gatewaySupplierClosed
	}
	return state.phase(now)
}

func (c *gatewaySupplierCircuit) snapshot(now time.Time) GatewaySupplierCircuitTelemetry {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.prune(now)
	telemetry := c.counts
	telemetry.TrackedRoutes = len(c.routes)
	for _, state := range c.routes {
		switch state.phase(now) {
		case gatewaySupplierOpen:
			telemetry.OpenRoutes++
		case gatewaySupplierReady, gatewaySupplierProbing:
			telemetry.HalfOpenRoutes++
		}
	}
	return telemetry
}

func (c *gatewaySupplierCircuit) prune(now time.Time) {
	for route, state := range c.routes {
		if state.probeGeneration == 0 && now.Sub(state.lastSeen) >= gatewaySupplierRouteTTL {
			delete(c.routes, route)
		}
	}
	c.pruneAfter = now.Add(gatewaySupplierWindow)
}

func (c *gatewaySupplierCircuit) observe(now, started time.Time, target gatewaySupplierTarget, request uint64, outcome gatewaySupplierOutcome, shadow bool) {
	if outcome == gatewaySupplierNeutral {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if !now.Before(c.pruneAfter) {
		c.prune(now)
	}
	state := c.routes[target.route]
	if state == nil {
		if outcome != gatewaySupplierFailure || len(c.routes) >= gatewaySupplierMaxRoutes {
			return
		}
		if c.routes == nil {
			c.routes = make(map[gatewaySupplierRoute]*gatewaySupplierRouteState)
		}
		state = &gatewaySupplierRouteState{}
		c.routes[target.route] = state
	}
	if started.Before(state.discardBefore) {
		return
	}

	phase := state.phase(now)
	if phase != gatewaySupplierClosed {
		// Observation mode follows normal traffic once the cool-down would
		// end. It never holds a lease or schedules a recovery request.
		if shadow && phase == gatewaySupplierReady && !started.Before(state.openUntil) {
			c.settle(now, state, outcome)
		}
		return
	}

	state.lastSeen = now
	if outcome == gatewaySupplierSuccess {
		state.evidenceCount = 0
		state.discardBefore = now
		return
	}
	if state.addFailure(now, target, request) {
		state.evidenceCount = 0
		state.cooldown = gatewaySupplierMinCooldown
		state.openUntil = now.Add(state.cooldown)
		c.counts.Opened++
	}
}

func (s *gatewaySupplierRouteState) addFailure(now time.Time, target gatewaySupplierTarget, request uint64) bool {
	count := 0
	duplicate := false
	for _, evidence := range s.evidence[:s.evidenceCount] {
		if now.Sub(evidence.at) >= gatewaySupplierWindow {
			continue
		}
		duplicate = duplicate || (evidence.credential == target.credential && evidence.request == request)
		s.evidence[count] = evidence
		count++
	}
	s.evidenceCount = count
	if duplicate {
		return false
	}
	if count == len(s.evidence) {
		copy(s.evidence[:], s.evidence[1:])
		count--
	}
	s.evidence[count] = gatewaySupplierEvidence{credential: target.credential, accountID: target.accountID, request: request, at: now}
	s.evidenceCount = count + 1

	if s.evidenceCount < 3 {
		return false
	}
	for i, first := range s.evidence[:s.evidenceCount] {
		for _, second := range s.evidence[:i] {
			if first.accountID != second.accountID && first.credential != second.credential && first.request != second.request {
				return true
			}
		}
	}
	return false
}

func (c *gatewaySupplierCircuit) reserve(now time.Time, route gatewaySupplierRoute) *gatewaySupplierProbe {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.routes[route]
	if state == nil || now.Sub(state.lastSeen) >= gatewaySupplierRouteTTL || state.phase(now) != gatewaySupplierReady {
		return nil
	}
	c.generation++
	state.probeGeneration = c.generation
	state.lastSeen = now
	return &gatewaySupplierProbe{route: route, generation: c.generation}
}

func (c *gatewaySupplierCircuit) start(probe *gatewaySupplierProbe) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.routes[probe.route]
	if state == nil || state.probeGeneration != probe.generation {
		return false
	}
	state.probeInFlight = true
	return true
}

func (c *gatewaySupplierCircuit) abandon(now time.Time, probe *gatewaySupplierProbe) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.routes[probe.route]
	if state == nil || state.probeGeneration != probe.generation || state.probeInFlight {
		return
	}
	state.probeGeneration = 0
	c.settle(now, state, gatewaySupplierNeutral)
}

func (probe *gatewaySupplierProbe) finish(circuit *gatewaySupplierCircuit, outcome gatewaySupplierOutcome, sent bool) {
	if probe.stop != nil {
		probe.stop()
	}
	circuit.complete(time.Now(), probe, outcome, sent)
}

func (c *gatewaySupplierCircuit) complete(now time.Time, probe *gatewaySupplierProbe, outcome gatewaySupplierOutcome, sent bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := c.routes[probe.route]
	if state == nil || state.probeGeneration != probe.generation {
		return
	}
	if state.probeInFlight && sent {
		c.counts.HalfOpenAttempts++
	} else {
		outcome = gatewaySupplierNeutral
	}
	state.probeGeneration = 0
	state.probeInFlight = false
	c.settle(now, state, outcome)
}

func (c *gatewaySupplierCircuit) settle(now time.Time, state *gatewaySupplierRouteState, outcome gatewaySupplierOutcome) {
	state.lastSeen = now
	switch outcome {
	case gatewaySupplierSuccess:
		state.openUntil = time.Time{}
		state.discardBefore = now
		state.cooldown = 0
		c.counts.Recovered++
	case gatewaySupplierFailure:
		state.cooldown = min(2*state.cooldown, gatewaySupplierMaxCooldown)
		state.openUntil = now.Add(state.cooldown)
	default:
		state.openUntil = now.Add(gatewaySupplierNeutralDelay)
	}
}

func (c *gatewaySupplierCircuit) noteAvoidance(applied bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if applied {
		c.counts.Avoided++
	} else {
		c.counts.WouldAvoid++
	}
}

var gatewaySupplierHashSeed = maphash.MakeSeed()

func gatewaySupplierFingerprint(raw string) uint64 {
	return maphash.String(gatewaySupplierHashSeed, raw)
}

// Match the selected and actually dispatched operation, including any
// configured base path. Query-bearing custom routes and redirects with a
// different target cannot share a circuit with this operation.
func gatewaySupplierEndpoint(parsed *url.URL) uint64 {
	if parsed == nil || parsed.User != nil || parsed.Fragment != "" || parsed.ForceQuery ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		(parsed.RawQuery != "" && parsed.RawQuery != "beta=true") || parsed.Hostname() == "" {
		return 0
	}
	port := parsed.Port()
	if (parsed.Scheme == "https" && port == "443") || (parsed.Scheme == "http" && port == "80") {
		port = ""
	}
	return gatewaySupplierFingerprint(parsed.Scheme + "|" + strings.ToLower(parsed.Hostname()) + "|" + port +
		"|" + parsed.EscapedPath() + "|" + parsed.RawQuery)
}

func gatewaySupplierSupportsRoute(protocol AdaptiveSchedulerProtocol, account *Account) bool {
	if account == nil || account.Type != AccountTypeAPIKey || account.IsMultiProtocolAPIKey() ||
		account.IsOpenAIAgentIdentity() {
		return false
	}
	switch protocol {
	case AdaptiveSchedulerResponses:
		return account.Platform == PlatformOpenAI && !account.routesByModel() &&
			resolveUpstreamProtocol(account, APIProtocolResponses, "", nil) == APIProtocolResponses
	case AdaptiveSchedulerMessages:
		return account.Platform == PlatformAnthropic
	}
	return false
}

func gatewaySupplierAccountTarget(groupID int64, protocol AdaptiveSchedulerProtocol, account *Account, model string) gatewaySupplierTarget {
	if groupID <= 0 || adaptiveSchedulerModel(model) == "" || !gatewaySupplierSupportsRoute(protocol, account) {
		return gatewaySupplierTarget{}
	}
	credential := strings.TrimSpace(account.GetCredential("api_key"))
	if credential == "" {
		return gatewaySupplierTarget{}
	}
	overrides := account.GetHeaderOverrides()
	if _, overridden := overrides["authorization"]; overridden {
		return gatewaySupplierTarget{}
	}
	if _, overridden := overrides["x-api-key"]; overridden {
		return gatewaySupplierTarget{}
	}
	var rawURL string
	switch protocol {
	case AdaptiveSchedulerResponses:
		if base := account.GetOpenAIBaseURL(); base != "" {
			rawURL = buildOpenAIResponsesURL(base)
		} else {
			rawURL = openaiPlatformAPIURL
		}
	case AdaptiveSchedulerMessages:
		if base := account.GetAnthropicProtocolBaseURL(); base != "" {
			rawURL = anthropicProtocolEndpointURL(account, strings.TrimSpace(base), "/v1/messages")
		} else {
			rawURL = buildAnthropicMessagesURL(strings.TrimSpace(account.GetBaseURL()))
		}
	}
	endpoint, err := url.Parse(rawURL)
	if err != nil {
		return gatewaySupplierTarget{}
	}
	var proxy uint64
	if account.ProxyID != nil {
		if account.Proxy == nil || account.Proxy.ID != *account.ProxyID {
			return gatewaySupplierTarget{}
		}
		proxy = gatewaySupplierFingerprint(account.Proxy.URL())
	}
	fingerprint := gatewaySupplierEndpoint(endpoint)
	if fingerprint == 0 {
		return gatewaySupplierTarget{}
	}
	return gatewaySupplierTarget{
		route: gatewaySupplierRoute{
			groupID: groupID, protocol: protocol, endpoint: fingerprint, proxy: proxy, model: gatewaySupplierFingerprint(model),
		},
		accountID: account.ID, credential: gatewaySupplierFingerprint(credential),
	}
}

type gatewaySupplierDispatch struct {
	target  gatewaySupplierTarget
	sent    bool
	status  int
	failure bool
}

func (t gatewaySupplierTarget) matchesRequest(req *http.Request) bool {
	return req != nil && req.Method == http.MethodPost && gatewaySupplierEndpoint(req.URL) == t.route.endpoint &&
		(req.Host == "" || strings.EqualFold(req.Host, req.URL.Host)) &&
		gatewaySupplierFingerprint(gatewaySupplierDispatchCredential(req.Header, t.route.protocol)) == t.credential
}

func (d *gatewaySupplierDispatch) finish(resp *http.Response, err error) {
	if d == nil {
		return
	}
	if err == nil && resp != nil {
		if resp.Request != nil && !d.target.matchesRequest(resp.Request) {
			return
		}
		d.sent = true
		d.status = resp.StatusCode
		switch resp.StatusCode {
		case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			d.failure = true
		}
		return
	}
	// A proxied transport failure can belong to the proxy itself. Require a
	// concrete network failure for a direct attempt; generic local errors and
	// generated 502 responses above the transport provide no supplier evidence.
	if err == nil || d.target.route.proxy != 0 {
		return
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		target, parseErr := url.Parse(urlErr.URL)
		if parseErr != nil || gatewaySupplierEndpoint(target) != d.target.route.endpoint {
			return
		}
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, io.ErrUnexpectedEOF) {
		d.sent = true
		d.failure = true
	}
}

func (d *gatewaySupplierDispatch) outcome(attempt *adaptiveSchedulerAttempt, outcome adaptiveSchedulerOutcome, forwardErr error) gatewaySupplierOutcome {
	if d == nil || !d.sent || outcome == adaptiveSchedulerCanceled ||
		attempt.requestRejected.Load() || attempt.deterministicFailure.Load() {
		return gatewaySupplierNeutral
	}
	if outcome == adaptiveSchedulerCompleted && d.status >= 200 && d.status < 300 {
		return gatewaySupplierSuccess
	}
	if !d.failure || forwardErr == nil {
		return gatewaySupplierNeutral
	}
	var failover *UpstreamFailoverError
	if !errors.As(forwardErr, &failover) ||
		(d.status == 0 && failover.StatusCode != http.StatusBadGateway) ||
		(d.status != 0 && failover.StatusCode != d.status) ||
		failover.IsDeterministicGatewayRejection() || failover.Stage == GatewayFailureStageAccountAuth ||
		failover.Stage == GatewayFailureStageRequestCompatibility || failover.Scope == GatewayFailureScopeRequest ||
		failover.Scope == GatewayFailureScopeAccount || failover.RequestScopedTransient || failover.ConnectionResetBeforeOutput ||
		len(failover.ResponseBody) > 64<<10 {
		return gatewaySupplierNeutral
	}
	requestScoped, deterministic := classifyAdaptiveUpstreamRejection(string(failover.ResponseBody))
	if requestScoped || deterministic {
		return gatewaySupplierNeutral
	}
	return gatewaySupplierFailure
}

type gatewaySupplierSelection struct {
	target gatewaySupplierTarget
	probe  *gatewaySupplierProbe
}

func (s *adaptiveSchedulerSelection) supplierTarget(account *Account) gatewaySupplierTarget {
	return gatewaySupplierAccountTarget(s.decision.GroupID, s.request.features.protocol, account, s.mappedAccountModel(account))
}

func (s *adaptiveSchedulerSelection) supplierPhase(now time.Time, account *Account) gatewaySupplierPhase {
	target := s.supplierTarget(account)
	if target.accountID <= 0 {
		return gatewaySupplierClosed
	}
	return s.request.settings.adaptiveScheduler.supplier.phase(now, target.route)
}

func (s *adaptiveSchedulerSelection) planSupplierCircuit(ctx context.Context, now time.Time, baseline adaptiveSchedulerCandidate, baselineRate float64, pool []adaptiveSchedulerCandidate, retry bool) bool {
	base := s.supplierTarget(baseline.account)
	if base.accountID <= 0 {
		return false
	}
	circuit := &s.request.settings.adaptiveScheduler.supplier
	phase := circuit.phase(now, base.route)
	if phase == gatewaySupplierClosed {
		return false
	}
	if phase == gatewaySupplierReady && s.supplierEnforce && !retry && ctx.Done() != nil && ctx.Err() == nil {
		if probe := circuit.reserve(now, base.route); probe != nil {
			// Keep ownership while the original user request waits to dispatch.
			// Cancellation also releases a reservation that never reaches IO.
			probe.stop = context.AfterFunc(ctx, func() {
				circuit.abandon(time.Now(), probe)
			})
			s.supplierProbe = probe
			s.supplierProbeID = base.accountID
			s.decision.Reason = "supplier_half_open"
			// The usual scheduler already would have picked this account.
			// Hold off any performance promotion for this recovery request.
			return true
		}
	}

	monitorMode := channelMonitorHealthMode(ctx, s.request.settings)
	for _, item := range pool {
		if item.account == nil || item.account.ID == base.accountID || !adaptiveSchedulerAccountReady(item) ||
			(s.legacyEligibility != nil && !s.legacyEligibility(item.account)) ||
			s.monitorBlocks(ctx, monitorMode, item.account.ID) {
			continue
		}
		rate, known := adaptiveSchedulerRate(item.account, now)
		if !known || rate > baselineRate {
			continue
		}
		target := s.supplierTarget(item.account)
		if target.accountID <= 0 || target.route.model != base.route.model || target.route == base.route ||
			circuit.phase(now, target.route) != gatewaySupplierClosed {
			continue
		}
		circuit.noteAvoidance(false)
		if !s.supplierEnforce {
			return false
		}
		s.costLimit = baselineRate
		s.supplierAvoid = target
		s.promoted = target.accountID
		s.decision.ProposedAccountID = target.accountID
		s.decision.Reason = "supplier_open"
		return true
	}
	return false
}

func (s *adaptiveSchedulerSelection) finishSupplierSelection(selection *AccountSelectionResult) {
	circuit := &s.request.settings.adaptiveScheduler.supplier
	var target gatewaySupplierTarget
	if selection != nil {
		target = s.supplierTarget(selection.Account)
	}
	probe := s.supplierProbe
	if probe != nil && (selection == nil || !selection.Acquired ||
		target.accountID != s.supplierProbeID || target.route != probe.route) {
		probe.finish(circuit, gatewaySupplierNeutral, false)
		probe = nil
	}
	if target.accountID > 0 {
		if s.applied && s.supplierAvoid == target {
			circuit.noteAvoidance(true)
		}
		s.request.supplierSelected.Store(&gatewaySupplierSelection{target: target, probe: probe})
	}
}

func gatewaySupplierDispatchCredential(header http.Header, protocol AdaptiveSchedulerProtocol) string {
	var credential string
	for name, values := range header {
		xAPIKey := strings.EqualFold(name, "x-api-key")
		if !xAPIKey && !strings.EqualFold(name, "authorization") {
			continue
		}
		if credential != "" || len(values) != 1 || (xAPIKey && protocol != AdaptiveSchedulerMessages) {
			return ""
		}
		if xAPIKey {
			credential = strings.TrimSpace(values[0])
		} else {
			scheme, token, _ := strings.Cut(strings.TrimSpace(values[0]), " ")
			if !strings.EqualFold(scheme, "Bearer") {
				return ""
			}
			credential = strings.TrimSpace(token)
		}
		if credential == "" {
			return ""
		}
	}
	return credential
}

func beginGatewaySupplierDispatch(ctx context.Context, req *http.Request, proxyURL string, account *Account, model string) *gatewaySupplierDispatch {
	attempt := adaptiveAttemptFromContext(ctx)
	if attempt == nil || attempt.supplier == nil {
		return nil
	}
	attempt.supplierDispatch = nil
	attempt.supplierTerminal.Store(false)
	attempt.supplierMessageStart.Store(false)
	target := attempt.supplier.target
	if ctx.Err() != nil || account == nil || account.ID != target.accountID ||
		gatewaySupplierFingerprint(model) != target.route.model || !target.matchesRequest(req) {
		return nil
	}
	var proxy uint64
	if proxyURL != "" {
		proxy = gatewaySupplierFingerprint(proxyURL)
	}
	if proxy != target.route.proxy {
		return nil
	}

	circuit := &adaptiveRequestFromContext(ctx).settings.adaptiveScheduler.supplier
	if probe := attempt.supplier.probe; probe != nil && !circuit.start(probe) {
		return nil
	}
	dispatch := &gatewaySupplierDispatch{target: target}
	attempt.supplierDispatch = dispatch
	return dispatch
}

func observeGatewaySupplierAttempt(ctx context.Context, attempt *adaptiveSchedulerAttempt, outcome adaptiveSchedulerOutcome, forwardErr error) {
	if attempt.supplier == nil {
		return
	}
	request := adaptiveRequestFromContext(ctx)
	circuit := &request.settings.adaptiveScheduler.supplier
	result := attempt.supplierDispatch.outcome(attempt, outcome, forwardErr)
	if ctx.Err() != nil || (result == gatewaySupplierSuccess && !attempt.supplierTerminal.Load()) {
		result = gatewaySupplierNeutral
	}
	if probe := attempt.supplier.probe; probe != nil {
		dispatched := attempt.supplierDispatch != nil && attempt.supplierDispatch.sent
		probe.finish(circuit, result, dispatched)
		return
	}
	circuit.observe(time.Now(), attempt.start, attempt.supplier.target, request.supplierRequestID, result,
		request.config.SupplierCircuit.Mode == AdaptiveSchedulerShadow)
}

func gatewaySupplierCompletedResponse(response gjson.Result) bool {
	return response.IsObject() && response.Get("id").String() != "" && response.Get("status").String() == "completed"
}

func markGatewaySupplierJSONCompleted(ctx context.Context, body []byte) {
	attempt := adaptiveHTTPStreamAttempt(ctx)
	if attempt == nil || attempt.supplier == nil || !gjson.ValidBytes(body) {
		return
	}
	response := gjson.ParseBytes(body)
	switch attempt.supplier.target.route.protocol {
	case AdaptiveSchedulerResponses:
		if gatewaySupplierCompletedResponse(response) {
			attempt.supplierTerminal.Store(true)
		}
	case AdaptiveSchedulerMessages:
		if response.Get("type").String() == "message" && response.Get("id").String() != "" &&
			response.Get("stop_reason").String() != "" {
			attempt.supplierTerminal.Store(true)
		}
	}
}
