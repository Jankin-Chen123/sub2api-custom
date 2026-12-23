package service

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/cespare/xxhash/v2"
)

type AdaptiveSchedulerProtocol string

const (
	AdaptiveSchedulerResponses AdaptiveSchedulerProtocol = "responses"
	AdaptiveSchedulerChat      AdaptiveSchedulerProtocol = "chat_completions"
	AdaptiveSchedulerMessages  AdaptiveSchedulerProtocol = "messages"
	AdaptiveSchedulerWS        AdaptiveSchedulerProtocol = "websocket"
)

type adaptiveSchedulerFeatures struct {
	routeOnly bool
	protocol  AdaptiveSchedulerProtocol
	stream    bool
	warm      bool
	exact     bool
	size      uint8
	effort    string
	tier      string
}

func (f adaptiveSchedulerFeatures) broader() adaptiveSchedulerFeatures {
	return adaptiveSchedulerFeatures{protocol: f.protocol, stream: f.stream, warm: f.warm, tier: f.tier}
}

type adaptiveSchedulerRequestKey struct{}
type adaptiveSchedulerSelectionKey struct{}

var adaptiveRequestSequence atomic.Uint64

type adaptiveSchedulerRequest struct {
	sequence          uint64
	sessionSeed       atomic.Uint64
	migration         atomic.Pointer[adaptiveMigration]
	stickyPrefix      string
	probeHealth       bool
	settings          *SettingService
	config            AdaptiveSchedulerConfig
	features          adaptiveSchedulerFeatures
	groupID           atomic.Int64
	warm              atomic.Int64
	streamAttempt     atomic.Pointer[adaptiveSchedulerAttempt]
	lastBadSupplier   atomic.Pointer[string]
	selectedModel     atomic.Pointer[adaptiveSchedulerSelectedModel]
	supplierRequestID uint64
	supplierSelected  atomic.Pointer[gatewaySupplierSelection]
}

type adaptiveSchedulerSelectedModel struct {
	accountID int64
	model     string
}

func (s *OpenAIGatewayService) PrepareAdaptiveSchedulerRequest(ctx context.Context, protocol AdaptiveSchedulerProtocol, body []byte, stream bool) context.Context {
	return s.settingService.prepareAdaptiveSchedulerRequest(ctx, protocol, body, stream)
}

func (s *GatewayService) PrepareAdaptiveSchedulerRequest(ctx context.Context, protocol AdaptiveSchedulerProtocol, body []byte, stream bool) context.Context {
	return s.settingService.prepareAdaptiveSchedulerRequest(ctx, protocol, body, stream)
}

func (s *SettingService) prepareAdaptiveSchedulerRequest(ctx context.Context, protocol AdaptiveSchedulerProtocol, body []byte, stream bool) context.Context {
	if isChannelMonitorProbe(ctx) {
		return ctx
	}
	cached := s.adaptiveSchedulerConfig()
	s.ensureAdaptiveSchedulerStatsLoaded()
	if !cached.active {
		return ctx
	}

	features := adaptiveSchedulerRequestFeatures(protocol, body, stream)
	request := &adaptiveSchedulerRequest{
		sequence: adaptiveRequestSequence.Add(1), settings: s, config: cached.config, features: features, probeHealth: cached.probeHealth,
	}
	// Only ordinary HTTP affinity is model-scoped. Keep the original session
	// identifier for cohort, concurrency, billing and continuation ownership.
	if protocol != AdaptiveSchedulerWS {
		model := parseRawJSONView(body).Get("model").String()
		if public, ok := RequestedPublicModelFromContext(ctx); ok && public != "" {
			model = public
		}
		if model = strings.TrimSpace(model); model != "" && len(model) <= 128 {
			request.stickyPrefix = "m1:" + strconv.FormatUint(xxhash.Sum64String(model), 16) + ":"
		}
	}
	if cached.config.SupplierCircuit.active() && (protocol == AdaptiveSchedulerResponses || protocol == AdaptiveSchedulerMessages) {
		if requestID, _ := ctx.Value(ctxkey.ClientRequestID).(string); requestID != "" {
			request.supplierRequestID = gatewaySupplierFingerprint(requestID)
		}
	}
	return context.WithValue(ctx, adaptiveSchedulerRequestKey{}, request)
}

// Namespace only the sticky cache key. An old, unscoped binding may belong
// to any model, so let it expire rather than importing it on a cold miss.
func adaptiveStickyKey(ctx context.Context, groupID int64, session string) string {
	return adaptiveStickyPrefix(ctx, groupID, session) + session
}

func adaptiveStickyPrefix(ctx context.Context, groupID int64, session string) string {
	request := adaptiveRequestFromContext(ctx)
	if request == nil || request.stickyPrefix == "" || session == "" || strings.HasPrefix(session, "gemini:") {
		return ""
	}
	policy := request.config.forGroup(groupID)
	if policy.Mode != AdaptiveSchedulerEnforce || policy.RolloutPercent <= 0 {
		return ""
	}
	if policy.RolloutPercent < 100 {
		cohort, _, _ := adaptiveSchedulerCohort(groupID, 0, session)
		if cohort%10000 >= uint64(policy.RolloutPercent)*100 {
			return ""
		}
	}
	return request.stickyPrefix
}

func adaptiveSchedulerRequestFeatures(protocol AdaptiveSchedulerProtocol, body []byte, stream bool) adaptiveSchedulerFeatures {
	// This view borrows the request buffer during extraction. Keep only small
	// categorical values so even a WebSocket turn cannot retain its payload.
	view := openAIRequestPayloadView(body)
	effort := view.Get("reasoning.effort").String()
	if effort == "" {
		effort = view.Get("reasoning_effort").String()
	}
	if effort == "" {
		effort = view.Get("output_config.effort").String()
	}
	tier := view.Get("service_tier").String()
	if tier == "" {
		tier = view.Get("speed").String()
	}

	var size uint8
	switch {
	case len(body) <= 4<<10:
		size = 1
	case len(body) <= 48<<10:
		size = 2
	case len(body) <= 256<<10:
		size = 3
	default:
		size = 4
	}
	switch effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		effort = strings.Clone(effort)
	case "":
		if view.Get("thinking.type").String() == "enabled" || view.Get("thinking.type").String() == "adaptive" {
			effort = "thinking"
		}
	default:
		effort = "other"
	}
	switch tier {
	case "priority", "fast", "ultra_fast":
		tier = "fast"
	case "flex":
		tier = "flex"
	default:
		tier = ""
	}
	return adaptiveSchedulerFeatures{protocol: protocol, stream: stream, exact: true, size: size, effort: effort, tier: tier}
}

func adaptiveRequestFromContext(ctx context.Context) *adaptiveSchedulerRequest {
	if ctx == nil {
		return nil
	}
	request, _ := ctx.Value(adaptiveSchedulerRequestKey{}).(*adaptiveSchedulerRequest)
	return request
}

func adaptiveSchedulerContextPlatform(platform string) bool {
	return platform == PlatformOpenAI || platform == PlatformAnthropic
}

func newAdaptiveSchedulerSelection(ctx context.Context, groupID *int64, platform, model, session string) (context.Context, *adaptiveSchedulerSelection) {
	request := adaptiveRequestFromContext(ctx)
	if request == nil || !adaptiveSchedulerContextPlatform(platform) {
		return ctx, nil
	}
	id := derefGroupID(groupID)
	request.groupID.Store(id)
	policy := request.config.forGroup(id)
	supplier := request.config.SupplierCircuit
	supplierEnabled := request.supplierRequestID != 0 && id > 0 && request.features.tier == "" &&
		!GenericCompositePoolActive(ctx) && !openAICompositePoolActive(ctx) &&
		((platform == PlatformOpenAI && request.features.protocol == AdaptiveSchedulerResponses) ||
			(platform == PlatformAnthropic && request.features.protocol == AdaptiveSchedulerMessages))
	if previous := request.supplierSelected.Swap(nil); previous != nil && previous.probe != nil {
		previous.probe.finish(&request.settings.adaptiveScheduler.supplier, gatewaySupplierNeutral, false)
	}
	modelForMapping := model
	model = adaptiveSchedulerModel(model)
	if (policy.Mode == AdaptiveSchedulerOff && !supplierEnabled) || model == "" {
		return ctx, nil
	}

	userID, _ := ctx.Value(ctxkey.UserID).(int64)
	cohort, exploration, stable := adaptiveSchedulerCohort(id, userID, session)
	if session != "" {
		request.sessionSeed.Store(exploration)
	} else {
		request.sessionSeed.Store(0)
	}
	request.migration.Store(nil)
	var usageID string
	if client, _ := ctx.Value(ctxkey.ClientRequestID).(string); client != "" || selectionFailureRequestID(ctx) != "" {
		usageID = resolveUsageBillingRequestID(ctx, "")
		if len(usageID) > 256 {
			usageID = ""
		}
	}
	scope := &adaptiveSchedulerSelection{
		request: request, policy: policy, stable: stable, seed: exploration, requestedModel: modelForMapping,
		enforce:         policy.Mode == AdaptiveSchedulerEnforce && stable && cohort%10000 < uint64(policy.RolloutPercent)*100,
		supplierEnabled: supplierEnabled,
		supplierEnforce: supplierEnabled && supplier.Mode == AdaptiveSchedulerEnforce && stable && cohort%10000 < uint64(supplier.RolloutPercent)*100,
		decision: AdaptiveSchedulerDecision{
			UsageID: usageID, At: time.Now(), RequestID: selectionFailureRequestID(ctx), GroupID: id, Platform: platform, Model: model,
			Protocol: request.features.protocol, Mode: policy.Mode, Profile: policy.Profile,
		},
	}
	return context.WithValue(ctx, adaptiveSchedulerSelectionKey{}, scope), scope
}

func adaptiveSchedulerCohort(groupID, userID int64, session string) (cohort, exploration uint64, stable bool) {
	if session == "" && userID <= 0 {
		return 0, 0, false
	}
	hash := fnv.New64a()
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(groupID))
	_, _ = hash.Write(buf[:])
	if session != "" {
		_, _ = hash.Write([]byte{1})
		_, _ = hash.Write([]byte(session))
	} else {
		_, _ = hash.Write([]byte{2})
		binary.LittleEndian.PutUint64(buf[:], uint64(userID))
		_, _ = hash.Write(buf[:])
	}
	cohort = hash.Sum64()
	rng := newOpenAISelectionRNG(cohort ^ 0x7ac157404ce9ddb3)
	exploration = rng.nextUint64()
	return cohort, exploration, true
}

func adaptiveSchedulerModel(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	if len(model) > 128 {
		return ""
	}
	for _, char := range model {
		if char >= 'a' && char <= 'z' || char >= '0' && char <= '9' {
			continue
		}
		switch char {
		case '.', '_', '-', ':', '/', '[', ']':
		default:
			return ""
		}
	}
	return model
}

type adaptiveSchedulerSelection struct {
	request           *adaptiveSchedulerRequest
	policy            AdaptiveSchedulerPolicy
	decision          AdaptiveSchedulerDecision
	enforce           bool
	stable            bool
	seed              uint64
	costLimit         float64
	costModel         string
	requestedModel    string
	promoted          int64
	pinned            bool
	planned           bool
	applied           bool
	legacyEligibility func(*Account) bool
	resolveModel      func(*Account) string
	supplierEnabled   bool
	supplierEnforce   bool
	supplierPinned    bool
	supplierProbe     *gatewaySupplierProbe
	supplierProbeID   int64
	supplierAvoid     gatewaySupplierTarget
}

func adaptiveSelectionFromContext(ctx context.Context) *adaptiveSchedulerSelection {
	scope, _ := ctx.Value(adaptiveSchedulerSelectionKey{}).(*adaptiveSchedulerSelection)
	return scope
}

type adaptiveSchedulerCandidate struct {
	account *Account
	load    *AccountLoadInfo
}

func adaptiveSchedulerAccountReady(candidate adaptiveSchedulerCandidate) bool {
	if candidate.account == nil || candidate.load == nil || candidate.load.LoadRate >= 100 {
		return false
	}
	return candidate.account.Concurrency <= 0 || candidate.load.CurrentConcurrency < candidate.account.Concurrency
}

func (s *adaptiveSchedulerSelection) choose(ctx context.Context, baseline adaptiveSchedulerCandidate, pool []adaptiveSchedulerCandidate, existingAffinity, retry bool) int64 {
	if s == nil || s.planned || !adaptiveSchedulerAccountReady(baseline) {
		return 0
	}
	s.planned = true
	now := time.Now()
	s.decision.BaselineAccountID = baseline.account.ID
	s.decision.ProposedAccountID = baseline.account.ID
	s.decision.CandidateCount = len(pool)
	s.decision.Reason = "no_comparable_candidates"
	s.decision.Exploration = false
	s.promoted = 0
	if existingAffinity || s.pinned {
		s.decision.Reason = "existing_affinity"
		return 0
	}
	baselineRate, rateKnown := adaptiveSchedulerRate(baseline.account, now)
	baselineModel := s.accountModel(baseline.account)
	if !rateKnown || baselineModel == "" || s.request.features.tier == "fast" ||
		(s.legacyEligibility != nil && !s.legacyEligibility(baseline.account)) {
		s.decision.Reason = "cost_guard"
		return 0
	}
	s.costModel = baselineModel
	s.costLimit = baselineRate * (1 + float64(s.policy.MaxCostPremiumPercent)/100)
	if s.supplierEnabled && !s.supplierPinned {
		if handled := s.planSupplierCircuit(ctx, now, baseline, baselineRate, pool, retry); handled {
			return s.promoted
		}
	}
	if s.policy.Mode == AdaptiveSchedulerOff {
		return 0
	}
	bestID, exploreID := s.rank(now, baseline, baselineRate, pool, retry)
	if exploreID > 0 {
		s.decision.ProposedAccountID = exploreID
		s.decision.Exploration = true
		s.decision.Reason = "exploration"
	} else if bestID > 0 {
		s.decision.ProposedAccountID = bestID
		if s.decision.Reason != "probe_health" && s.decision.Reason != "model_failures" {
			s.decision.Reason = "ranked"
		}
	}
	if !s.enforce {
		if s.decision.Mode == AdaptiveSchedulerEnforce && s.decision.ProposedAccountID != baseline.account.ID {
			s.decision.Reason = "outside_rollout"
		}
		return 0
	}
	if s.decision.ProposedAccountID == baseline.account.ID {
		return 0
	}
	s.promoted = s.decision.ProposedAccountID
	return s.promoted
}

func (s *adaptiveSchedulerSelection) rank(now time.Time, baseline adaptiveSchedulerCandidate, baselineRate float64, pool []adaptiveSchedulerCandidate, retry bool) (int64, int64) {
	// Resolve monitor state and rates without holding the telemetry mutex.
	// Both come from account snapshots or in-process monitor state.
	type comparableCandidate struct {
		item              adaptiveSchedulerCandidate
		rate              float64
		differentSupplier bool
		health            *ChannelMonitorAccountHealthSnapshot
	}
	lastSupplier := s.request.lastBadSupplier.Load()
	preferAlternative := retry && lastSupplier != nil && gatewayProviderFingerprint(baseline.account) == *lastSupplier
	comparable := make([]comparableCandidate, 0, len(pool))
	baseHealth := s.probeSnapshot(now, baseline.account.ID)
	for _, item := range pool {
		if !adaptiveSchedulerAccountReady(item) || item.account.ID == baseline.account.ID ||
			item.account.Platform != baseline.account.Platform ||
			s.accountModel(item.account) != s.costModel ||
			(s.legacyEligibility != nil && !s.legacyEligibility(item.account)) {
			continue
		}
		rate, known := adaptiveSchedulerRate(item.account, now)
		if !known || rate > s.costLimit {
			s.decision.Reason = "cost_guard"
			s.trace(item.account.ID, "cost_guard", 0, adaptiveSchedulerEvidence{})
			continue
		}
		health := s.probeSnapshot(now, item.account.ID)
		if channelMonitorHealthHighConfidenceUnhealthy(health) {
			s.decision.ProbeHealthUsed = true
			s.decision.Reason = "probe_health"
			s.trace(item.account.ID, "probe_health", 0, adaptiveSchedulerEvidence{})
			continue
		}
		if health != nil || baseHealth != nil {
			s.decision.ProbeHealthUsed = true
		}
		if s.supplierEnforce && !s.supplierPinned && s.supplierPhase(now, item.account) != gatewaySupplierClosed {
			s.trace(item.account.ID, "circuit", 0, adaptiveSchedulerEvidence{})
			continue
		}
		candidate := comparableCandidate{item: item, rate: rate, health: health}
		if preferAlternative {
			supplier := gatewayProviderFingerprint(item.account)
			candidate.differentSupplier = supplier != "" && supplier != *lastSupplier
		}
		comparable = append(comparable, candidate)
	}
	if len(comparable) == 0 {
		return 0, 0
	}
	s.decision.Reason = "insufficient_evidence"

	stats := &s.request.settings.adaptiveScheduler.stats
	stats.mu.RLock()
	defer stats.mu.RUnlock()

	key := adaptiveSchedulerStatsKey{
		groupID: s.decision.GroupID, accountID: baseline.account.ID, platform: baseline.account.Platform, model: s.costModel,
		features: s.request.features,
	}
	baseEvidence := stats.evidenceWithin(now, key, s.request.config.tuning().window())
	s.trace(baseline.account.ID, "baseline", 0, baseEvidence)
	canExplore := !retry && s.stable && s.seed%10000 < uint64(s.request.config.tuning().ExplorationPercent)*100
	bestScore := 0.08
	var bestID, exploreID int64
	var probeChoice bool
	var bestExploreHash uint64
	for _, candidate := range comparable {
		accountID := candidate.item.account.ID
		key.accountID = accountID
		evidence := stats.evidenceWithin(now, key, s.request.config.tuning().window())
		if now.Before(evidence.avoidUntil) {
			s.trace(accountID, "model_failures", 0, evidence)
			continue
		}
		// A recent failure streak is sufficient to try an eligible peer even
		// when neither route has enough latency samples for normal ranking.
		// Keep the original baseline as fallback if no better route is ready.
		if now.Before(baseEvidence.avoidUntil) {
			if evidence.reliability.value > 0.25 {
				continue
			}
			score := adaptiveSchedulerScore(s.policy.Profile, baseEvidence, evidence, baselineRate, candidate.rate, baseline.load, candidate.item.load)
			if bestID == 0 || score > bestScore {
				bestID, bestScore = accountID, score
				s.decision.Reason = "model_failures"
			}
			continue
		}
		if evidence.reliability.samples < adaptiveSchedulerMinSamples || baseEvidence.reliability.samples < adaptiveSchedulerMinSamples {
			s.trace(accountID, "insufficient_evidence", 0, evidence)
			// A probe-only promotion must not cross a priority tier, raise cost,
			// or displace a proven reliable baseline with a known poor candidate.
			if baseHealth != nil && candidate.health != nil &&
				(baseHealth.HealthState == ChannelMonitorHealthStateUnhealthy || baseHealth.HealthState == ChannelMonitorHealthStateDegraded) &&
				candidate.health.HealthState == ChannelMonitorHealthStateHealthy &&
				candidate.item.account.Priority == baseline.account.Priority && candidate.rate <= baselineRate &&
				float64(candidate.item.load.LoadRate-baseline.load.LoadRate) <= channelMonitorHealthLoadBand &&
				evidence.reliability.value <= 0.10 {
				score := 1.8 * adaptiveProbeRisk(baseHealth)
				if score > bestScore {
					bestScore, bestID, probeChoice = score, accountID, true
				}
			}
			if canExplore && evidence.reliability.samples < adaptiveSchedulerMinSamples &&
				evidence.previousTries < adaptiveSchedulerMinSamples && evidence.reliability.value <= 0.10 &&
				adaptiveProbeRisk(candidate.health) == 0 {
				rng := newOpenAISelectionRNG(s.seed ^ uint64(accountID))
				tie := rng.nextUint64()
				if exploreID == 0 || tie > bestExploreHash {
					bestExploreHash, exploreID = tie, accountID
				}
			}
			continue
		}
		bad := evidence.reliability.value
		baseBad := baseEvidence.reliability.value
		if bad >= baseBad+0.10 || (bad > 0.25 && bad >= baseBad) {
			s.trace(accountID, "reliability", 0, evidence)
			continue
		}
		// Use the higher risk, never sum a probe failure and a real failure.
		// Raw traffic still owns the reliability guard and all latency metrics.
		base := baseEvidence
		if candidate.item.account.Priority == baseline.account.Priority {
			base.reliability.value = math.Max(baseBad, adaptiveProbeRisk(baseHealth))
			evidence.reliability.value = math.Max(bad, adaptiveProbeRisk(candidate.health))
		}
		score := adaptiveSchedulerScore(s.policy.Profile, base, evidence, baselineRate, candidate.rate, baseline.load, candidate.item.load)
		priorityDelta := float64(baseline.account.Priority) - float64(candidate.item.account.Priority)
		score += 0.04 * math.Max(-5, math.Min(5, priorityDelta))
		if candidate.differentSupplier {
			score += 0.12
		}
		s.trace(accountID, "ranked", score, evidence)
		if score > bestScore {
			bestScore, bestID = score, accountID
			probeChoice = base.reliability.value != baseBad || evidence.reliability.value != bad
		}
	}
	// Use an evidenced improvement ahead of spending an exploration slot.
	if bestID != 0 {
		if probeChoice {
			s.decision.Reason = "probe_health"
		}
		exploreID = 0
	}
	return bestID, exploreID
}

// Use the requested model (including case) for the per-group probe key.
// The mapped model remains the key for real traffic and price comparisons.
func (s *adaptiveSchedulerSelection) probeSnapshot(now time.Time, accountID int64) *ChannelMonitorAccountHealthSnapshot {
	if !s.request.probeHealth || s.policy.Mode == AdaptiveSchedulerOff || s.decision.GroupID <= 0 {
		return nil
	}
	snapshot, ok := cachedChannelMonitorHealthSnapshot(s.decision.GroupID, accountID, s.decision.Platform, s.requestedModel, now)
	if !ok || snapshot.SampleCount < channelMonitorHealthMinSamples || snapshot.HealthState == ChannelMonitorHealthStateUnknown ||
		snapshot.ExpiresAt.IsZero() || (!snapshot.LastProbeAt.IsZero() && now.Sub(snapshot.LastProbeAt) >= 2*time.Hour) {
		return nil
	}
	return snapshot
}

// Conservative risk floors, not additional failure samples. A healthy or
// unknown probe never cancels a real failure or earns a latency bonus.
func adaptiveProbeRisk(snapshot *ChannelMonitorAccountHealthSnapshot) float64 {
	if snapshot != nil {
		switch snapshot.HealthState {
		case ChannelMonitorHealthStateDegraded:
			return 0.06
		case ChannelMonitorHealthStateUnhealthy:
			return 0.20
		}
	}
	return 0
}

func adaptiveSchedulerScore(profile AdaptiveSchedulerProfile, baseline, candidate adaptiveSchedulerEvidence, baseRate, candidateRate float64, baseLoad, candidateLoad *AccountLoadInfo) float64 {
	speedWeight, costWeight := 0.80, 0.70
	switch profile {
	case AdaptiveSchedulerEconomy:
		speedWeight, costWeight = 0.35, 1.40
	case AdaptiveSchedulerSpeed:
		speedWeight, costWeight = 1.40, 0.30
	}
	baseLatency, candidateLatency := baseline.exactLatency, candidate.exactLatency
	if baseLatency == 0 || candidateLatency == 0 {
		baseLatency, candidateLatency = baseline.broadLatency, candidate.broadLatency
	}
	speedTerm := 0.0
	if baseLatency > 0 && candidateLatency > 0 {
		speedTerm = math.Max(-1, math.Min(1, math.Log(baseLatency/candidateLatency)))
	}
	// Only blend comparable, sufficiently sampled streaming rates. Preserve
	// the established latency-only ranking for unmeasured routes.
	if baseline.tps > 0 && candidate.tps > 0 {
		share := 0.44
		switch profile {
		case AdaptiveSchedulerSpeed:
			share = 30.0 / 65
		case AdaptiveSchedulerEconomy:
			share = 0.5
		}
		tpsTerm := math.Max(-1, math.Min(1, math.Log(candidate.tps/baseline.tps)))
		speedTerm = (1-share)*speedTerm + share*tpsTerm
	}
	costTerm := 0.0
	if baseRate != candidateRate {
		costTerm = math.Max(-1, math.Min(1, math.Log((baseRate+1e-6)/(candidateRate+1e-6))))
	}
	loadDelta := float64(baseLoad.LoadRate-candidateLoad.LoadRate) / 100
	waitDelta := float64(baseLoad.WaitingCount - candidateLoad.WaitingCount)
	waitTerm := math.Max(-1, math.Min(1, waitDelta/4))
	return 1.8*(baseline.reliability.value-candidate.reliability.value) +
		speedWeight*speedTerm + costWeight*costTerm + 0.20*loadDelta + 0.15*waitTerm
}

// Never let an unrelated model's account-wide TTFT or error EWMA drive
// an enforced HTTP decision. Cold routes start neutral until sampled.
func (s *adaptiveSchedulerSelection) usesModelSignals() bool {
	return s != nil && s.enforce && !s.pinned && !s.supplierPinned && s.request.features.protocol != AdaptiveSchedulerWS && s.request.features.tier != "fast"
}

func (s *adaptiveSchedulerSelection) modelSignals(account *Account, now time.Time, warm bool) (bad, ttft float64, avoid bool) {
	if account == nil || account.Platform != s.decision.Platform {
		return
	}
	key := adaptiveSchedulerStatsKey{groupID: s.decision.GroupID, accountID: account.ID, platform: account.Platform, model: s.accountModel(account), features: s.request.features}
	key.features.warm = warm
	stats := &s.request.settings.adaptiveScheduler.stats
	stats.mu.RLock()
	evidence := stats.evidenceWithin(now, key, s.request.config.tuning().window())
	stats.mu.RUnlock()
	if evidence.reliability.samples >= adaptiveSchedulerMinSamples {
		bad = evidence.reliability.value
	}
	if key.features.stream {
		ttft = evidence.exactLatency
		if ttft == 0 {
			ttft = evidence.broadLatency
		}
	}
	avoid = now.Before(evidence.avoidUntil)
	return
}

func (s *adaptiveSchedulerSelection) bypassModelSticky(account *Account) bool {
	if !s.usesModelSignals() || account == nil {
		return false
	}
	now := time.Now()
	_, _, avoid := s.modelSignals(account, now, true)
	return avoid || channelMonitorHealthHighConfidenceUnhealthy(s.probeSnapshot(now, account.ID))
}

func (s *adaptiveSchedulerSelection) accountModel(account *Account) string {
	return adaptiveSchedulerModel(s.mappedAccountModel(account))
}

func (s *adaptiveSchedulerSelection) mappedAccountModel(account *Account) string {
	if account == nil || account.Platform != s.decision.Platform {
		return ""
	}
	if s.resolveModel != nil {
		return strings.TrimSpace(s.resolveModel(account))
	}
	var model string
	switch account.Platform {
	case PlatformOpenAI:
		model = resolveOpenAIAccountUpstreamModelForRequest(account, s.requestedModel, false)
	case PlatformAnthropic:
		model = resolveAccountUpstreamModel(account, s.requestedModel)
	}
	return strings.TrimSpace(model)
}

func adaptiveSchedulerRate(account *Account, now time.Time) (float64, bool) {
	if account.IsOpenAI() && upstreamBillingProbeEnabled(account) {
		return openAIFreshUpstreamBillingRate(account, now)
	}
	// Vertex, Bedrock and credentials with only an implicit billing rate
	// cannot certify a same-model comparison against an ordinary token rate.
	if account.Type != AccountTypeAPIKey && account.Type != AccountTypeOAuth && account.Type != AccountTypeSetupToken {
		return 0, false
	}
	if account.RateMultiplier == nil {
		return 0, false
	}
	rate := *account.RateMultiplier
	return rate, rate >= 0 && !math.IsNaN(rate) && !math.IsInf(rate, 0)
}

func (s *adaptiveSchedulerSelection) allowFresh(account *Account) bool {
	if s == nil || account == nil || account.ID != s.promoted {
		return true
	}
	rate, ok := adaptiveSchedulerRate(account, time.Now())
	if !ok || rate > s.costLimit {
		s.decision.Reason = "cost_guard"
		return false
	}
	if s.supplierAvoid.accountID == account.ID {
		fresh := s.supplierTarget(account)
		if fresh != s.supplierAvoid ||
			s.request.settings.adaptiveScheduler.supplier.phase(time.Now(), fresh.route) != gatewaySupplierClosed {
			return false
		}
	}
	return s.accountModel(account) == s.costModel &&
		(s.legacyEligibility == nil || s.legacyEligibility(account))
}

func (s *adaptiveSchedulerSelection) markApplied(accountID int64) {
	if s != nil && s.promoted > 0 && s.promoted == accountID {
		s.applied = true
	}
}

func (s *adaptiveSchedulerSelection) finish(selection *AccountSelectionResult, existingAffinity bool) {
	if s == nil {
		return
	}
	if selection != nil && selection.Account != nil {
		s.decision.SelectedAccountID = selection.Account.ID
		if s.resolveModel != nil && selection.Account.Platform == PlatformAnthropic {
			s.request.selectedModel.Store(&adaptiveSchedulerSelectedModel{
				accountID: selection.Account.ID, model: s.accountModel(selection.Account),
			})
		}
		if existingAffinity {
			s.request.warm.Store(selection.Account.ID)
		} else {
			s.request.warm.Store(0)
		}
	}
	if s.supplierEnabled {
		s.finishSupplierSelection(selection)
	}
	if s.policy.Mode == AdaptiveSchedulerOff {
		return
	}
	if s.decision.Reason == "" {
		s.decision.Reason = "no_comparable_candidates"
		if existingAffinity {
			s.decision.Reason = "existing_affinity"
		}
	}
	s.decision.Applied = s.applied && s.decision.SelectedAccountID == s.promoted
	s.request.settings.adaptiveScheduler.stats.recordDecision(s.decision)
}

func adaptiveAccountLoadOrder(ctx context.Context, order, candidates []accountWithLoad, loads map[int64]*AccountLoadInfo, sticky, retry bool) ([]accountWithLoad, bool) {
	scope := adaptiveSelectionFromContext(ctx)
	if scope == nil || scope.planned || len(order) == 0 {
		return order, false
	}
	pool := make([]adaptiveSchedulerCandidate, 0, len(candidates))
	for _, item := range candidates {
		pool = append(pool, adaptiveSchedulerCandidate{account: item.account, load: loads[item.account.ID]})
	}
	baseline := adaptiveSchedulerCandidate{account: order[0].account, load: loads[order[0].account.ID]}
	id := scope.choose(ctx, baseline, pool, sticky, retry)
	if id <= 0 {
		return order, false
	}
	for _, item := range candidates {
		if item.account.ID == id {
			// The extra probe is subject to the promotion limit. The normal
			// order, including this account's original position, remains.
			return append([]accountWithLoad{item}, order...), true
		}
	}
	return order, false
}

func adaptiveOpenAIPromotion(ctx context.Context, scope *adaptiveSchedulerSelection, req OpenAIAccountScheduleRequest, plan openAIAccountLoadPlan) *openAIAccountCandidateScore {
	order := plan.selectionOrder
	if scope.planned || len(order) == 0 {
		return nil
	}
	var baseline adaptiveSchedulerCandidate
	for _, candidate := range order {
		if candidate.loadKnown {
			entry := adaptiveSchedulerCandidate{account: candidate.account, load: candidate.loadInfo}
			if adaptiveSchedulerAccountReady(entry) {
				baseline = entry
				break
			}
		}
	}
	pool := make([]adaptiveSchedulerCandidate, 0, len(plan.candidates))
	for _, candidate := range plan.candidates {
		if candidate.loadKnown {
			pool = append(pool, adaptiveSchedulerCandidate{account: candidate.account, load: candidate.loadInfo})
		}
	}
	id := scope.choose(ctx, baseline, pool, req.StickyAccountID > 0 || req.GuardianParentAccountID > 0 || req.PreserveStickyBinding, len(req.ExcludedIDs) > 0)
	if id <= 0 {
		return nil
	}
	for _, candidate := range plan.candidates {
		if candidate.account.ID == id {
			candidate.adaptivePromotion = true
			return &candidate
		}
	}
	return nil
}

func adaptiveAnthropicPromotion(ctx context.Context, scope *adaptiveSchedulerSelection, selected *accountWithLoad, candidates []accountWithLoad, loads map[int64]*AccountLoadInfo, sticky, retry bool) *Account {
	if scope == nil || scope.planned {
		return nil
	}

	pool := make([]adaptiveSchedulerCandidate, 0, len(candidates))
	for _, entry := range candidates {
		pool = append(pool, adaptiveSchedulerCandidate{account: entry.account, load: loads[entry.account.ID]})
	}
	baseline := adaptiveSchedulerCandidate{account: selected.account, load: loads[selected.account.ID]}
	id := scope.choose(ctx, baseline, pool, sticky, retry)
	for index := range candidates {
		if candidates[index].account.ID == id {
			return candidates[index].account
		}
	}
	return nil
}

func (s *GatewayService) tryAcquireAdaptiveAnthropicPromotion(ctx context.Context, scope *adaptiveSchedulerSelection, groupID *int64, sessionHash string, account *Account) *AccountSelectionResult {
	result, err := s.tryAcquireAccountSlot(ctx, account.ID, account.Concurrency)
	if err != nil || result == nil || !result.Acquired {
		return nil
	}
	selection, err := s.newSelectionResult(ctx, groupID, account, true, result.ReleaseFunc, nil)
	if err != nil || selection == nil {
		return nil
	}
	account = selection.Account
	if account == nil || !scope.allowFresh(account) || !s.isGatewayAccountProfitEligible(ctx, account) || !s.checkAndRegisterSession(ctx, account, sessionHash) {
		if selection.ReleaseFunc != nil {
			selection.ReleaseFunc()
		}
		return nil
	}
	if sessionHash != "" && s.cache != nil {
		_ = s.bindGatewayStickySessionDuringSelection(ctx, groupID, sessionHash, account.ID)
	}
	scope.markApplied(account.ID)
	return selection
}
