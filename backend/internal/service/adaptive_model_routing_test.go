//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func modelRoutingSettings() *SettingService {
	settings := &SettingService{settingRepo: &adaptivePolicyTestRepo{}}
	policy := AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerBalanced, RolloutPercent: 100}
	settings.adaptiveScheduler.config.Store(&cachedAdaptiveSchedulerConfig{
		config: AdaptiveSchedulerConfig{AdaptiveSchedulerPolicy: policy}, active: true, expiresAt: time.Now().Add(time.Hour),
	})
	return settings
}

func TestAdaptiveModelBinding(t *testing.T) {
	settings := modelRoutingSettings()
	group := int64(9)
	session, legacy := deriveOpenAISessionHashes("same-conversation")
	prepare := func(model string, protocol AdaptiveSchedulerProtocol) context.Context {
		return settings.prepareAdaptiveSchedulerRequest(withOpenAILegacySessionHash(context.Background(), legacy), protocol, []byte("{\"model\":\""+model+"\"}"), true)
	}
	a, b := prepare("model-a", AdaptiveSchedulerResponses), prepare("model-b", AdaptiveSchedulerResponses)
	cache := &schedulerTestGatewayCache{}
	openai := &OpenAIGatewayService{cache: cache}
	require.NoError(t, openai.BindStickySession(a, &group, session, 1))
	id, _ := openai.getStickySessionAccountID(b, &group, session)
	require.Zero(t, id, "legacy hash fallback must not cross models")
	require.NoError(t, openai.BindStickySession(b, &group, session, 2))
	id, err := openai.getStickySessionAccountID(a, &group, session)
	require.NoError(t, err)
	require.Equal(t, int64(1), id)
	require.NoError(t, openai.deleteStickySessionAccountID(a, &group, session))
	id, err = openai.getStickySessionAccountID(b, &group, session)
	require.NoError(t, err)
	require.Equal(t, int64(2), id)
	gateway := &GatewayService{cache: cache}
	require.NoError(t, gateway.BindStickySessionAfterProfitAdmission(a, &group, session, 1))
	require.NoError(t, gateway.BindStickySessionUnlessRebound(b, &group, session, 2, nil))
	id, err = gateway.GetCachedSessionAccountID(a, &group, session)
	require.NoError(t, err)
	require.Equal(t, int64(1), id)
	require.NoError(t, gateway.RollbackTentativeStickySession(a, &group, session, 1, 3))
	id, err = gateway.GetCachedSessionAccountID(a, &group, session)
	require.NoError(t, err)
	require.Equal(t, int64(3), id)
	id, err = gateway.GetCachedSessionAccountID(b, &group, session)
	require.NoError(t, err)
	require.Equal(t, int64(2), id)
	for _, mode := range []AdaptiveSchedulerMode{AdaptiveSchedulerOff, AdaptiveSchedulerShadow, AdaptiveSchedulerEnforce} {
		c := prepare("model-b", AdaptiveSchedulerMessages)
		adaptiveRequestFromContext(c).config.GroupOverrides = map[string]AdaptiveSchedulerPolicy{"9": {Mode: mode, RolloutPercent: 0}}
		require.Equal(t, session, adaptiveStickyKey(c, group, session))
	}
	require.Equal(t, session, adaptiveStickyKey(prepare("model-a", AdaptiveSchedulerWS), group, session))
	require.Empty(t, adaptiveStickyKey(a, group, ""))
}

func TestAdaptiveModelRoutingSwitchAndRecovery(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		t.Run(advanced, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			settings := modelRoutingSettings()
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			cfg.Gateway.OpenAIWS.LBTopK = 1
			cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
			rate := 1.0
			repo := schedulerTestOpenAIAccountRepo{accounts: []Account{
				{ID: 71, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1, Concurrency: 2, RateMultiplier: &rate},
				{ID: 75, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 2, Concurrency: 2, RateMultiplier: &rate},
			}}
			load := &upstreamCostTrackingConcurrencyCache{loadMap: map[int64]*AccountLoadInfo{71: {AccountID: 71}, 75: {AccountID: 75}}}
			svc := &OpenAIGatewayService{cfg: cfg, settingService: settings, cache: &schedulerTestGatewayCache{}, accountRepo: repo,
				concurrencyService: NewConcurrencyService(load), rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(advanced)}
			prepare := func(model string) context.Context {
				return svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, []byte("{\"model\":\""+model+"\"}"), false)
			}
			const a, b = "gpt-5.4", "gpt-5.5"
			selectModel := func(model string, want int64) {
				t.Helper()
				ctx := prepare(model)
				result, _, err := svc.SelectAccountWithScheduler(ctx, nil, "", "session", model, nil, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				require.Equal(t, want, result.Account.ID)
				result.ReleaseFunc()
			}
			selectModel(a, 71)
			for range adaptiveSchedulerMinSamples {
				for id, ms := range map[int64]int64{71: 3100, 75: 300} {
					settings.adaptiveScheduler.stats.record(time.Now(), adaptiveSchedulerStatsKey{accountID: id, platform: PlatformOpenAI, model: b, features: adaptiveRequestFromContext(prepare(b)).features}, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, durationMs: ms})
				}
			}
			selectModel(b, 75)
			selectModel(a, 71)
			for range 3 {
				ctx := BeginAdaptiveSchedulerAttempt(prepare(a))
				svc.ObserveAdaptiveSchedulerAttempt(ctx, &repo.accounts[0], a, nil, &UpstreamFailoverError{StatusCode: 502})
			}
			selectModel(a, 75)
			selectModel(b, 75)
			require.Equal(t, 5, load.totalAcquires())
		})
	}
}

func TestAdaptiveModelAvoidanceScopeAndExpiry(t *testing.T) {
	settings := modelRoutingSettings()
	group := int64(7)
	now := time.Now()
	rate := 1.0
	account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, RateMultiplier: &rate}
	peer := &Account{ID: 2, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, RateMultiplier: &rate}
	prepare := func(groupID int64, protocol AdaptiveSchedulerProtocol, model string) (context.Context, *adaptiveSchedulerSelection) {
		ctx := settings.prepareAdaptiveSchedulerRequest(context.Background(), protocol, []byte("{\"model\":\"alias\"}"), false)
		ctx, scope := newAdaptiveSchedulerSelection(ctx, &groupID, PlatformAnthropic, "alias", "session")
		scope.resolveModel = func(*Account) string { return model }
		scope.seed = 999
		return ctx, scope
	}
	observe := func(err error) {
		ctx, scope := prepare(group, AdaptiveSchedulerMessages, "real-a")
		scope.finish(&AccountSelectionResult{Account: account}, true)
		svc := &GatewayService{settingService: settings}
		for range 3 {
			svc.ObserveAdaptiveSchedulerAttempt(BeginAdaptiveSchedulerAttempt(ctx), account, "alias", nil, err)
		}
	}
	failed := &UpstreamFailoverError{StatusCode: 502}
	observe(failed)
	observe(context.Canceled)
	observe(&UpstreamFailoverError{StatusCode: 400, Scope: GatewayFailureScopeRequest})
	observe(failed)
	ctx, scope := prepare(group, AdaptiveSchedulerMessages, "real-a")
	require.False(t, scope.bypassModelSticky(account), "retries of two requests must not count as six")
	observe(failed)
	require.True(t, scope.bypassModelSticky(account))
	require.False(t, scope.bypassModelSticky(peer))
	_, otherModel := prepare(group, AdaptiveSchedulerMessages, "real-b")
	_, otherGroup := prepare(group+1, AdaptiveSchedulerMessages, "real-a")
	_, otherEndpoint := prepare(group, AdaptiveSchedulerChat, "real-a")
	for _, other := range []*adaptiveSchedulerSelection{otherModel, otherGroup, otherEndpoint} {
		require.False(t, other.bypassModelSticky(account))
	}
	_, _, avoid := scope.modelSignals(account, now.Add(2*time.Minute), true)
	require.False(t, avoid, "avoidance expires without upstream traffic")
	baseline := adaptiveSchedulerCandidate{account: account, load: &AccountLoadInfo{}}
	pool := []adaptiveSchedulerCandidate{baseline, {account: peer, load: &AccountLoadInfo{}}}
	require.Equal(t, peer.ID, scope.choose(ctx, baseline, pool, false, false))
	for _, tc := range []string{"pinned", "cost", "only_account", "shadow"} {
		local, s := prepare(group, AdaptiveSchedulerMessages, "real-a")
		choices := pool
		switch tc {
		case "pinned":
			s.pinned = true
			require.False(t, s.bypassModelSticky(account))
		case "cost":
			high := 2.0
			peer.RateMultiplier = &high
		case "only_account":
			choices = pool[:1]
		case "shadow":
			s.enforce = false
			s.policy.Mode = AdaptiveSchedulerShadow
			require.False(t, s.bypassModelSticky(account))
		}
		require.Zero(t, s.choose(local, baseline, choices, false, false), tc)
		peer.RateMultiplier = &rate
	}
	gateway := &GatewayService{settingService: settings}
	gateway.ObserveAdaptiveSchedulerAttempt(BeginAdaptiveSchedulerAttempt(ctx), account, "alias", &ForwardResult{UpstreamModel: "real-a"}, nil)
	require.False(t, scope.bypassModelSticky(account), "successful completion immediately clears avoidance")
}

func TestAdaptiveModelSignalsIgnoreUnrelatedAccountLatency(t *testing.T) {
	settings := modelRoutingSettings()
	group := int64(9)
	ctx := settings.prepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, []byte("{\"model\":\"gpt-5.4\"}"), true)
	ctx, scope := newAdaptiveSchedulerSelection(ctx, &group, PlatformOpenAI, "gpt-5.4", "session")
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 2}
	stats := newOpenAIAccountRuntimeStats()
	slow := 10000
	for range 10 {
		stats.report(account.ID, false, &slow)
	}
	scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{cfg: &config.Config{}, settingService: settings}, stats: stats}
	for range adaptiveSchedulerMinSamples {
		settings.adaptiveScheduler.stats.record(time.Now(), adaptiveSchedulerStatsKey{groupID: group, accountID: account.ID, platform: account.Platform, model: "gpt-5.4", features: scope.request.features}, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, semanticTTFTMs: 230})
	}
	build := func() openAIAccountCandidateScore {
		plan := scheduler.buildOpenAIAccountLoadPlan(ctx, OpenAIAccountScheduleRequest{GroupID: &group, Platform: PlatformOpenAI, RequestedModel: "gpt-5.4"}, []*Account{account}, map[int64]*AccountLoadInfo{1: {AccountID: 1}})
		return plan.candidates[0]
	}
	model := build()
	require.Zero(t, model.errorRate)
	require.Equal(t, 230.0, model.ttft)
	scope.enforce = false
	original := build()
	require.Positive(t, original.errorRate)
	require.Equal(t, float64(slow), original.ttft)
}

type modelReviewCache struct {
	schedulerTestGatewayCache
	reads int
}

func (c *modelReviewCache) GetSessionAccountID(ctx context.Context, groupID int64, session string) (int64, error) {
	c.reads++
	return c.schedulerTestGatewayCache.GetSessionAccountID(ctx, groupID, session)
}

func (c *modelReviewCache) SetSessionAccountIDWithHint(ctx context.Context, groupID int64, session, hint string, id int64, ttl time.Duration) error {
	if err := c.SetSessionAccountID(ctx, groupID, session, id, ttl); err != nil {
		return err
	}
	return c.SetSessionAccountID(ctx, groupID, hint, id, ttl)
}

func TestAdaptiveModelReviewUsesParentHintOnlyForReview(t *testing.T) {
	cache := &modelReviewCache{}
	svc := &OpenAIGatewayService{cache: cache, settingService: modelRoutingSettings()}
	group := int64(7)
	parent := DeriveSessionHashFromSeed("parent")
	a := svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, []byte("{\"model\":\"gpt-5.4\"}"), true)
	b := svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, []byte("{\"model\":\"gpt-5.5\"}"), true)
	require.NoError(t, svc.BindStickySession(a, &group, parent, 71))
	require.NoError(t, svc.BindStickySession(b, &group, parent, 75))
	id, err := svc.getStickySessionAccountID(a, &group, parent)
	require.NoError(t, err)
	require.Equal(t, int64(71), id)
	require.Equal(t, 1, cache.reads, "ordinary hit requires a single read")
	review := guardianAffinityTestContext(t, codexAutoReviewModel, "guardian", "parent", "")
	review = svc.PrepareAdaptiveSchedulerRequest(review, AdaptiveSchedulerResponses, []byte("{\"model\":\"codex-auto-review\"}"), true)
	require.Equal(t, int64(75), svc.resolveOpenAIGuardianParentAccountID(review, &group))
	require.Zero(t, svc.resolveOpenAIGuardianParentAccountID(a, &group))
}

func TestAdaptiveModelInterleavedRetries(t *testing.T) {
	var stats adaptiveSchedulerStats
	now := time.Now()
	key := adaptiveSchedulerStatsKey{groupID: 7, accountID: 1, platform: PlatformOpenAI, model: "model-a", features: adaptiveSchedulerFeatures{protocol: AdaptiveSchedulerResponses}}
	for _, id := range []uint64{1, 2, 1, 2} {
		stats.record(now, key, adaptiveSchedulerObservation{requestID: id, outcome: adaptiveSchedulerFailed})
	}
	require.True(t, stats.evidenceWithin(now, key, adaptiveSchedulerSeriesTTL).avoidUntil.IsZero())
	stats.record(now, key, adaptiveSchedulerObservation{requestID: 3, outcome: adaptiveSchedulerIncomplete})
	require.Equal(t, now.Add(adaptiveFailureAvoidance), stats.evidenceWithin(now, key, adaptiveSchedulerSeriesTTL).avoidUntil)
	later := now.Add(adaptiveFailureWindow + time.Second)
	stats.record(later, key, adaptiveSchedulerObservation{requestID: 4, outcome: adaptiveSchedulerFailed})
	require.True(t, stats.evidenceWithin(later, key, adaptiveSchedulerSeriesTTL).avoidUntil.IsZero())
}

func TestAdaptiveOptionalImageToolRouting(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"model":"gpt-6.1-sol","tools":[{"type":"image_generation"}]}`, true},
		{`{"model":"gpt-6.1-sol","tools":[{"type":"image_generation"}],"tool_choice":"auto"}`, true},
		{`{"model":"gpt-6.1-sol","tools":[{"type":"image_generation"}],"tool_choice":"required"}`, false},
		{`{"model":"gpt-6.1-sol","tool_choice":{"type":"image_generation"}}`, false},
		{`{"model":"gpt-image-1","tools":[{"type":"image_generation"}]}`, false},
	} {
		require.Equal(t, tc.want, OpenAIOptionalImageToolForScheduling([]byte(tc.body)), tc.body)
	}
}

type migrationCache struct{ schedulerTestGatewayCache }

func (c *migrationCache) CompareAndBindSessionAccountID(ctx context.Context, g int64, k string, id int64, replace []int64, ttl time.Duration) (bool, error) {
	old := c.sessionBindings[k]
	if old != 0 && old != id && (len(replace) == 0 || old != replace[0]) {
		return false, nil
	}
	return true, c.SetSessionAccountID(ctx, g, k, id, ttl)
}

func TestAdaptiveSlowStickyMigration(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
	for _, tc := range []struct {
		name               string
		delays             []int64
		peerMS             int64
		rate               float64
		want               int64
		failed, concurrent bool
	}{
		{"confirmed slow", []int64{34000, 32000, 42000, 21000, 19000}, 8000, 1.5, 75, false, false},
		{"transient", []int64{45000, 50000, 9000, 9000, 10000}, 3000, 1, 71, false, false},
		{"cost", []int64{45000, 45000, 45000, 45000, 45000}, 3000, 2.1, 71, false, false},
		{"little benefit", []int64{34000, 34000, 34000, 34000, 34000}, 27000, 1, 71, false, false},
		{"failed trial", []int64{34000, 34000, 34000, 34000, 34000}, 4000, 1, 75, true, false},
		{"concurrent rebind", []int64{34000, 34000, 34000, 34000, 34000}, 4000, 1, 75, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := modelRoutingSettings()
			cfg := settings.adaptiveScheduler.config.Load()
			cfg.config.Profile = AdaptiveSchedulerSpeed
			cfg.config.MaxCostPremiumPercent = 100
			conf := &config.Config{}
			conf.Gateway.Scheduling.LoadBatchEnabled = true
			base := 1.0
			a := Account{ID: 71, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 2, RateMultiplier: &base}
			b := a
			b.ID = 75
			b.RateMultiplier = &tc.rate
			cache := &migrationCache{}
			load := &upstreamCostTrackingConcurrencyCache{loadMap: map[int64]*AccountLoadInfo{71: {AccountID: 71}, 75: {AccountID: 75}}}
			svc := &OpenAIGatewayService{cfg: conf, settingService: settings, cache: cache, accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{a, b}}, concurrencyService: NewConcurrencyService(load), rateLimitService: newOpenAIAdvancedSchedulerRateLimitService("false")}
			prepare := func() context.Context {
				return svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, []byte(`{"model":"gpt-6.1-sol","reasoning":{"effort":"xhigh"}}`), true)
			}
			ctx := prepare()
			require.NoError(t, svc.BindStickySession(ctx, nil, "dialog", 71))
			record := func(account *Account, session string, ms int64, warm bool) {
				c, sc := newAdaptiveSchedulerSelection(prepare(), nil, PlatformOpenAI, "gpt-6.1-sol", session)
				sc.finish(&AccountSelectionResult{Account: account}, warm)
				c = BeginAdaptiveSchedulerAttempt(c)
				at := adaptiveAttemptFromContext(c)
				at.semantic.Store(ms)
				markAdaptiveStreamTerminal(at, true)
				svc.ObserveAdaptiveSchedulerAttempt(c, account, "gpt-6.1-sol", &OpenAIForwardResult{Usage: OpenAIUsage{InputTokens: 350000}}, nil)
			}
			for _, ms := range tc.delays {
				record(&a, "dialog", ms, true)
				record(&b, "peer", tc.peerMS, false)
			}
			pick, _, err := svc.SelectAccountWithScheduler(ctx, nil, "", "dialog", "gpt-6.1-sol", nil, OpenAIUpstreamTransportAny, false)
			require.NoError(t, err)
			require.Equal(t, tc.want, pick.Account.ID)
			defer pick.ReleaseFunc()
			bound, _ := svc.getStickySessionAccountID(ctx, nil, "dialog")
			require.Equal(t, int64(71), bound, "selection cannot move a live conversation before success")
			if tc.want != 75 {
				return
			}
			repeat, _, err := svc.SelectAccountWithScheduler(prepare(), nil, "", "dialog", "gpt-6.1-sol", nil, OpenAIUpstreamTransportAny, false)
			require.NoError(t, err)
			require.Equal(t, int64(71), repeat.Account.ID, "only one trial during the hold")
			repeat.ReleaseFunc()
			if tc.concurrent {
				require.NoError(t, svc.BindStickySession(ctx, nil, "dialog", 79))
			}
			ctx = BeginAdaptiveSchedulerAttempt(ctx)
			if tc.failed {
				svc.ObserveAdaptiveSchedulerAttempt(ctx, &b, "gpt-6.1-sol", nil, &UpstreamFailoverError{StatusCode: 502})
			} else {
				adaptiveAttemptFromContext(ctx).semantic.Store(tc.peerMS)
				markAdaptiveStreamTerminal(adaptiveAttemptFromContext(ctx), true)
				svc.ObserveAdaptiveSchedulerAttempt(ctx, &b, "gpt-6.1-sol", &OpenAIForwardResult{Usage: OpenAIUsage{InputTokens: 350000}}, nil)
			}
			wantBinding := int64(75)
			if tc.failed {
				wantBinding = 71
			}
			if tc.concurrent {
				wantBinding = 79
			}
			bound, _ = svc.getStickySessionAccountID(ctx, nil, "dialog")
			require.Equal(t, wantBinding, bound)
		})
	}
}

func TestAdaptiveMigrationWindow(t *testing.T) {
	tuning := defaultAdaptiveTuning()
	now := time.Now()
	for i, tc := range []struct {
		tokens    int
		threshold int64
	}{
		{32000, 5000}, {128000, 10000}, {256000, 15000}, {256001, 30000},
	} {
		band := migrationBand(tc.tokens)
		require.Equal(t, uint8(i+1), band)
		var stats adaptiveMigrationStats
		key := migrationKey{account: 71, session: 42}
		stats.add(now.Add(-tuning.window()), key, band, tc.threshold)
		for range 4 {
			stats.add(now, key, band, tc.threshold)
		}
		w := stats.windows[key]
		_, slow := w.estimateWith(now, tuning)
		require.Zero(t, slow, "the oldest sample expired")
		stats.add(now, key, band, tc.threshold-1)
		_, slow = w.estimateWith(now, tuning)
		require.Equal(t, 4, slow)
		w.holdUntil = now.Add(tuning.hold())
		_, slow = w.estimateWith(now, tuning)
		require.Zero(t, slow)
		_, slow = w.estimateWith(now.Add(tuning.hold()), tuning)
		require.Equal(t, 4, slow)
		stats.add(now, key, band%4+1, tc.threshold)
		_, slow = w.estimateWith(now.Add(tuning.hold()), tuning)
		require.Zero(t, slow, "changing context band restarts the session window")
	}
}

func TestAdaptiveOptionalPlannerSharesTextAffinity(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
	const model = "gpt-6.1-sol"
	const session = "planner-dialog"
	for _, mode := range []AdaptiveSchedulerMode{AdaptiveSchedulerEnforce, AdaptiveSchedulerShadow, AdaptiveSchedulerOff} {
		t.Run(string(mode), func(t *testing.T) {
			settings := modelRoutingSettings()
			cfg := settings.adaptiveScheduler.config.Load()
			cfg.config.Mode, cfg.config.Profile = mode, AdaptiveSchedulerSpeed
			conf := &config.Config{}
			conf.Gateway.Scheduling.LoadBatchEnabled = true
			rate := 1.0
			a := Account{ID: 71, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 2, RateMultiplier: &rate}
			b := a
			b.ID = 75
			load := &upstreamCostTrackingConcurrencyCache{loadMap: map[int64]*AccountLoadInfo{71: {AccountID: 71}, 75: {AccountID: 75}}}
			svc := &OpenAIGatewayService{
				cfg: conf, settingService: settings, cache: &migrationCache{},
				accountRepo:        schedulerTestOpenAIAccountRepo{accounts: []Account{a, b}},
				concurrencyService: NewConcurrencyService(load), rateLimitService: newOpenAIAdvancedSchedulerRateLimitService("false"),
			}
			text := svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, []byte(`{"model":"gpt-6.1-sol"}`), true)
			require.NoError(t, svc.BindStickySession(text, nil, session, a.ID))
			body := []byte(`{"model":"gpt-6.1-sol","tools":[{"type":"image_generation"}],"tool_choice":"auto"}`)
			require.True(t, OpenAIOptionalImageToolForScheduling(body))
			prepare := func() context.Context {
				return svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, body, true)
			}
			require.Equal(t, adaptiveStickyKey(text, 0, session), adaptiveStickyKey(prepare(), 0, session))
			_, seed, _ := adaptiveSchedulerCohort(0, 0, session)
			stats := &settings.adaptiveScheduler.stats.migrationStats
			base := migrationKey{account: a.ID, session: seed, model: model, size: 1}
			peer := migrationKey{account: b.ID, model: model, size: 1, band: 1}
			for range 5 {
				stats.add(time.Now(), base, 1, 9000)
				stats.add(time.Now(), peer, 1, 1000)
			}
			selectPlan := func(ctx context.Context, want int64) {
				t.Helper()
				pick, _, err := svc.SelectAccountWithSchedulerForImagePlanning(ctx, nil, "", session, model, nil, "", false, false, false, PlatformOpenAI)
				require.NoError(t, err)
				defer pick.ReleaseFunc()
				require.Equal(t, want, pick.Account.ID)
			}
			load.loadMap[75].LoadRate = 100
			selectPlan(prepare(), a.ID)
			load.loadMap[75].LoadRate = 0
			for _, change := range []func(*adaptiveSchedulerRequest){
				func(r *adaptiveSchedulerRequest) { r.config.Profile = AdaptiveSchedulerBalanced },
				func(r *adaptiveSchedulerRequest) { r.features.tier = "fast" },
				func(r *adaptiveSchedulerRequest) { r.features.stream = false },
				func(r *adaptiveSchedulerRequest) { r.features.effort = "xhigh" },
			} {
				ctx := prepare()
				change(adaptiveRequestFromContext(ctx))
				selectPlan(ctx, a.ID)
			}
			if mode == AdaptiveSchedulerEnforce {
				pinned, _, err := svc.SelectAccountWithScheduler(prepare(), nil, "resp_previous", session, model, nil, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				require.Equal(t, a.ID, pinned.Account.ID)
				pinned.ReleaseFunc()
				selectPlan(prepare(), b.ID)
				require.Positive(t, settings.adaptiveScheduler.stats.snapshot(time.Now()).Applied)
			} else {
				selectPlan(prepare(), a.ID)
			}
		})
	}
}
