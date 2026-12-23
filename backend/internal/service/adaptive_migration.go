package service

import (
	"context"
	"sync"
	"time"
)

// Evaluate successful, visible output only. A session's slow window is private
// to that conversation. Peer estimates use cold starts so a hot prompt cache
// on a different account cannot make a migration look artificially cheap.
const (
	migrationWindow  = 30 * time.Minute
	migrationHold    = 5 * time.Minute
	migrationMaxKeys = 4096
)

type adaptiveMigration struct {
	from, to int64
	session  string
}

type migrationKey struct {
	group, account int64
	model, effort  string
	size, band     uint8
	session        uint64
}

type migrationSamples struct {
	at        [5]time.Time
	holdUntil time.Time
	band      uint8
	ms        [5]int64
	count     int
}

type adaptiveMigrationStats struct {
	mu      sync.Mutex
	windows map[migrationKey]*migrationSamples
}

func migrationBand(tokens int) uint8 {
	switch {
	case tokens <= 32000:
		return 1
	case tokens <= 128000:
		return 2
	case tokens <= 256000:
		return 3
	default:
		return 4
	}
}

func (w *migrationSamples) estimate(now time.Time) (float64, int) {
	return w.estimateWith(now, defaultAdaptiveTuning())
}

func (w *migrationSamples) estimateWith(now time.Time, tuning AdaptiveTuning) (float64, int) {
	if w == nil || w.count < len(w.ms) || now.Sub(w.at[w.count%len(w.ms)]) >= tuning.window() || now.Before(w.holdUntil) {
		return 0, 0
	}
	threshold := int64(tuning.SlowSeconds[w.band-1]) * 1000
	var slow int
	var sum int64
	for _, v := range w.ms {
		if v >= threshold {
			slow++
		}
		sum += v
	}
	return float64(sum) / float64(len(w.ms)), slow
}

func (m *adaptiveMigrationStats) windowLocked(k migrationKey) *migrationSamples {
	if m.windows == nil {
		m.windows = make(map[migrationKey]*migrationSamples)
	}
	w := m.windows[k]
	if w == nil {
		if len(m.windows) >= migrationMaxKeys {
			// Bounded eviction work on the inference path.
			for key := range m.windows {
				delete(m.windows, key)
				break
			}
		}
		w = &migrationSamples{}
		m.windows[k] = w
	}
	return w
}

func (m *adaptiveMigrationStats) add(now time.Time, k migrationKey, band uint8, ms int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.windowLocked(k)
	if w.band != band {
		w.count = 0
	}
	w.band = band
	i := w.count % len(w.ms)
	w.at[i], w.ms[i] = now, ms
	w.count++
}

func (r *adaptiveSchedulerRequest) migrationKey(account int64, model string) migrationKey {
	return migrationKey{
		group: r.groupID.Load(), account: account, model: adaptiveSchedulerModel(model),
		effort: r.features.effort, size: r.features.size, session: r.sessionSeed.Load(),
	}
}

func (s *OpenAIGatewayService) observeAdaptiveMigration(ctx context.Context, r *adaptiveSchedulerRequest, account *Account, model string, result *OpenAIForwardResult, outcome adaptiveSchedulerOutcome) {
	trial := r.migration.Swap(nil)
	if r.features.protocol != AdaptiveSchedulerResponses || !r.features.stream || r.features.tier != "" ||
		outcome != adaptiveSchedulerCompleted || result == nil || result.ImageCount > 0 {
		return
	}
	if result.UpstreamModel != "" {
		model = result.UpstreamModel
	}
	key := r.migrationKey(account.ID, model)
	if key.model == "" {
		return
	}
	ms := adaptiveAttemptFromContext(ctx).semantic.Load()
	m := &r.settings.adaptiveScheduler.stats.migrationStats
	if ms > 0 && result.Usage.InputTokens > 0 {
		band := migrationBand(result.Usage.InputTokens)
		if r.warm.Load() == account.ID {
			if key.session != 0 {
				m.add(time.Now(), key, band, ms)
			}
		} else if result.Usage.CacheReadInputTokens <= result.Usage.InputTokens/2 {
			peer := key
			peer.session, peer.band = 0, band
			m.add(time.Now(), peer, band, ms)
		}
	}
	// Never eagerly overwrite the previous binding. A failed or canceled trial
	// leaves it intact; a concurrent successful rebind wins.
	if trial == nil || trial.to != account.ID || ms <= 0 {
		return
	}
	cache, ok := s.cache.(GatewayStickySessionCompareCache)
	if !ok {
		return
	}
	gid := r.groupID.Load()
	primary, legacy := s.adaptiveSessionCacheKeys(ctx, &gid, trial.session)
	replace := []int64{trial.from}
	writeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	bound, err := cache.CompareAndBindSessionAccountID(writeCtx, gid, primary, account.ID, replace, openaiStickySessionTTL)
	if err != nil || !bound {
		return
	}
	// A successful return to an account must not resurrect its old slow window.
	m.mu.Lock()
	*m.windowLocked(key) = migrationSamples{holdUntil: time.Now().Add(r.config.tuning().hold())}
	m.mu.Unlock()
	if legacy != "" && s.openAISessionHashDualWriteOldEnabled() {
		_, _ = cache.CompareAndBindSessionAccountID(writeCtx, gid, legacy, account.ID, replace, s.openAIStickyLegacyTTL(openaiStickySessionTTL))
	}
	_, _ = cache.CompareAndBindSessionAccountID(writeCtx, gid, guardianHintKey(trial.session), account.ID, replace, openaiStickySessionTTL)
}

func (s *OpenAIGatewayService) tryAdaptiveMigration(ctx context.Context, group *int64, session string, base *Account, accounts []Account, model string, transport OpenAIUpstreamTransport, capability OpenAIEndpointCapability) *AccountSelectionResult {
	sc := adaptiveSelectionFromContext(ctx)
	if !sc.usesModelSignals() || sc.policy.Profile != AdaptiveSchedulerSpeed ||
		sc.request.features.protocol != AdaptiveSchedulerResponses || !sc.request.features.stream ||
		sc.request.features.tier != "" || sc.request.sessionSeed.Load() == 0 || session == "" ||
		gatewayProfitControlGateActive(ctx) || openAICompositePoolActive(ctx) ||
		capability == OpenAIEndpointCapabilityCodexVideoRead || s.concurrencyService == nil {
		return nil
	}
	if _, ok := s.cache.(GatewayStickySessionCompareCache); !ok {
		return nil
	}
	now := time.Now()
	stats := &sc.request.settings.adaptiveScheduler.stats
	m := &stats.migrationStats
	key := sc.request.migrationKey(base.ID, sc.accountModel(base))
	m.mu.Lock()
	w := m.windows[key]
	tuning := sc.request.config.tuning()
	baseline, slow := w.estimateWith(now, tuning)
	if slow < 3 {
		m.mu.Unlock()
		return nil
	}
	band := w.band
	m.mu.Unlock()
	sc.decision.Reason = "slow_sticky_no_peer"
	sc.trace(base.ID, "slow_sticky", 0, adaptiveSchedulerEvidence{exactLatency: baseline})
	sc.decision.BaselineAccountID = base.ID
	sc.decision.ProposedAccountID = base.ID
	baseRate, known := adaptiveSchedulerRate(base, now)
	if !known || key.model == "" {
		return nil
	}
	sc.costLimit = baseRate * (1 + float64(sc.policy.MaxCostPremiumPercent)/100)
	sc.costModel = key.model
	req := OpenAIAccountScheduleRequest{
		GroupID: group, Platform: PlatformOpenAI, RequestedModel: model,
		RequiredTransport: transport, RequiredCapability: capability,
		RequiredAccountPurpose: AccountPurposeGeneral, RequirePrivacySet: s.openAIGroupRequiresPrivacySet(ctx, group),
	}
	checker := defaultOpenAIAccountScheduler{service: s}
	eligible := func(a *Account) bool {
		if a == nil || a.ID == base.ID || !s.openAIAccountMatchesSchedulingGroup(a, group) ||
			!isOpenAICompatibleAccountEligibleForRequest(ctx, a, PlatformOpenAI, model, false, capability) ||
			sc.accountModel(a) != sc.costModel || (sc.legacyEligibility != nil && !sc.legacyEligibility(a)) ||
			!checker.isAccountRequestCompatible(ctx, a, req) || !checker.isAccountTransportCompatible(a, transport) ||
			s.isOpenAIAccountBlockedBySchedulingThreshold(ctx, a) {
			return false
		}
		if rate, ok := adaptiveSchedulerRate(a, time.Now()); !ok || rate > sc.costLimit {
			return false
		}
		if adaptiveProbeRisk(sc.probeSnapshot(now, a.ID)) > 0 || sc.supplierPhase(now, a) != gatewaySupplierClosed {
			return false
		}
		bad, _, avoid := sc.modelSignals(a, now, false)
		return !avoid && bad <= 0.10
	}
	// Only look up live capacity once there is a meaningful measured gain.
	type peer struct {
		account *Account
		ms      float64
	}
	var peers []peer
	var batch []AccountWithConcurrency
	for i := range accounts {
		a := &accounts[i]
		candidate := key
		candidate.account = a.ID
		candidate.session = 0
		candidate.band = band
		m.mu.Lock()
		latency, peerSlow := m.windows[candidate].estimateWith(now, tuning)
		m.mu.Unlock()
		if latency <= 0 || latency > baseline*float64(100-tuning.MinGainPercent)/100 || peerSlow >= 3 || !eligible(a) {
			continue
		}
		peers = append(peers, peer{a, latency})
		batch = append(batch, AccountWithConcurrency{ID: a.ID, MaxConcurrency: a.EffectiveLoadFactor()})
	}
	sc.decision.CandidateCount = len(peers)
	if len(peers) == 0 {
		return nil
	}
	loads, err := s.concurrencyService.GetAccountsLoadBatchFresh(ctx, batch)
	if err != nil {
		return nil
	}
	var target *Account
	var best float64
	for _, p := range peers {
		load := loads[p.account.ID]
		if !adaptiveSchedulerAccountReady(adaptiveSchedulerCandidate{account: p.account, load: load}) || load.WaitingCount > 0 {
			sc.trace(p.account.ID, "busy", 0, adaptiveSchedulerEvidence{exactLatency: p.ms})
			continue
		}
		sc.trace(p.account.ID, "eligible", 0, adaptiveSchedulerEvidence{exactLatency: p.ms})
		if target == nil || p.ms < best {
			target, best = p.account, p.ms
		}
	}
	if target == nil {
		return nil
	}
	fresh := s.recheckSelectedOpenAIAccountFromDB(ctx, target, group, PlatformOpenAI, model, false, capability)
	if !eligible(fresh) {
		return nil
	}
	if !adaptiveSchedulerAccountReady(adaptiveSchedulerCandidate{account: fresh, load: loads[fresh.ID]}) {
		return nil
	}
	// Claim once per window even when several turns arrive concurrently.
	m.mu.Lock()
	if _, stillSlow := w.estimateWith(time.Now(), tuning); w != m.windows[key] || w.band != band || stillSlow < 3 {
		m.mu.Unlock()
		return nil
	}
	w.holdUntil = now.Add(tuning.hold())
	m.mu.Unlock()
	slot, err := s.tryAcquireAccountSlot(ctx, fresh.ID, fresh.Concurrency)
	if err != nil || slot == nil || !slot.Acquired {
		return nil
	}
	pick, err := s.newAcquiredSelectionResult(ctx, group, fresh, slot.ReleaseFunc)
	if err != nil {
		return nil
	}
	if !eligible(pick.Account) {
		if pick.ReleaseFunc != nil {
			pick.ReleaseFunc()
		}
		return nil
	}
	sc.request.migration.Store(&adaptiveMigration{from: base.ID, to: pick.Account.ID, session: session})
	sc.decision.ProposedAccountID = pick.Account.ID
	sc.decision.Reason = "slow_sticky_trial"
	sc.promoted = pick.Account.ID
	sc.markApplied(pick.Account.ID)
	return pick
}
