//go:build unit

package service

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestAdaptiveSchedulerOpenAILoadSelection(t *testing.T) {
	for _, tc := range []struct {
		name, advanced string
		mode           AdaptiveSchedulerMode
		expected       int64
	}{
		{name: "legacy_shadow", advanced: "false", mode: AdaptiveSchedulerShadow, expected: 71},
		{name: "advanced_shadow", advanced: "true", mode: AdaptiveSchedulerShadow, expected: 71},
		{name: "legacy_enforce", advanced: "false", mode: AdaptiveSchedulerEnforce, expected: 75},
		{name: "advanced_enforce", advanced: "true", mode: AdaptiveSchedulerEnforce, expected: 75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)

			settings := &SettingService{}
			settings.settingRepo = &adaptivePolicyTestRepo{}
			policy := AdaptiveSchedulerPolicy{Mode: tc.mode, Profile: AdaptiveSchedulerBalanced, RolloutPercent: 100}
			settings.adaptiveScheduler.config.Store(&cachedAdaptiveSchedulerConfig{
				config: AdaptiveSchedulerConfig{AdaptiveSchedulerPolicy: policy}, active: true, expiresAt: time.Now().Add(time.Hour),
			})

			rate := 0.87
			accounts := []Account{
				{ID: 71, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1, Concurrency: 2, RateMultiplier: &rate},
				{ID: 75, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 2, Concurrency: 2, RateMultiplier: &rate},
			}
			load := &upstreamCostTrackingConcurrencyCache{loadMap: map[int64]*AccountLoadInfo{
				71: {AccountID: 71}, 75: {AccountID: 75},
			}}
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			cfg.Gateway.OpenAIWS.LBTopK = 1
			cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
			svc := &OpenAIGatewayService{
				cfg: cfg, settingService: settings, concurrencyService: NewConcurrencyService(load),
				accountRepo:      schedulerTestOpenAIAccountRepo{accounts: accounts},
				rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(tc.advanced),
			}
			ctx := context.WithValue(context.Background(), ctxkey.RequestID, "adaptive-fixture")
			ctx = svc.PrepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, []byte("{\"reasoning\":{\"effort\":\"max\"}}"), true)
			request := adaptiveRequestFromContext(ctx)
			require.NotNil(t, request)
			for _, model := range []string{"gpt-5.4", "gpt-5.5"} {
				for i := range adaptiveSchedulerMinSamples {
					timing71, timing75 := int64(4500), int64(700)
					if model == "gpt-5.5" {
						timing71, timing75 = timing75, timing71
					}
					now := time.Now().Add(time.Duration(i) * time.Nanosecond)
					for accountID, timing := range map[int64]int64{71: timing71, 75: timing75} {
						key := adaptiveSchedulerStatsKey{accountID: accountID, platform: PlatformOpenAI, model: model, features: request.features}
						settings.adaptiveScheduler.stats.record(now, key, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, semanticTTFTMs: timing})
					}
				}
			}
			selection, _, err := svc.SelectAccountWithScheduler(ctx, nil, "", "stable-session", "gpt-5.4", nil, OpenAIUpstreamTransportAny, false)
			require.NoError(t, err)
			require.Equal(t, tc.expected, selection.Account.ID)
			require.Equal(t, 1, load.totalAcquires())
			selection.ReleaseFunc()

			selection, _, err = svc.SelectAccountWithScheduler(ctx, nil, "", "another-session", "gpt-5.5", nil, OpenAIUpstreamTransportAny, false)
			require.NoError(t, err)
			require.Equal(t, int64(71), selection.Account.ID)
			require.Equal(t, 2, load.totalAcquires())
			selection.ReleaseFunc()

			stats := settings.GetAdaptiveSchedulerStatus(ctx).Telemetry
			require.Len(t, stats.RecentDecisions, 2)
			require.Equal(t, "adaptive-fixture", stats.RecentDecisions[1].RequestID)
			require.Equal(t, int64(71), stats.RecentDecisions[1].BaselineAccountID)
			require.Equal(t, int64(75), stats.RecentDecisions[1].ProposedAccountID)
			require.Equal(t, tc.expected, stats.RecentDecisions[1].SelectedAccountID)
			require.Equal(t, tc.mode == AdaptiveSchedulerEnforce, stats.RecentDecisions[1].Applied)
		})
	}
}

func TestAdaptiveSchedulerColdEvidenceAndCostGuard(t *testing.T) {
	ctx := context.Background()
	settings := &SettingService{}
	features := adaptiveSchedulerFeatures{protocol: AdaptiveSchedulerResponses, stream: true, exact: true}
	rate, premium := 0.87, 1.03
	baseline := adaptiveSchedulerCandidate{account: &Account{ID: 71, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, RateMultiplier: &rate, Concurrency: 2}, load: &AccountLoadInfo{}}
	moreExpensive := adaptiveSchedulerCandidate{account: &Account{ID: 75, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, RateMultiplier: &premium, Concurrency: 2}, load: &AccountLoadInfo{}}
	newScope := func(seed uint64, maxPremium int) *adaptiveSchedulerSelection {
		return &adaptiveSchedulerSelection{
			request: &adaptiveSchedulerRequest{settings: settings, features: features}, stable: true, enforce: true, seed: seed,
			policy:         AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerSpeed, MaxCostPremiumPercent: maxPremium},
			decision:       AdaptiveSchedulerDecision{Platform: PlatformOpenAI, Model: "gpt-5.4"},
			requestedModel: "gpt-5.4",
		}
	}
	pool := []adaptiveSchedulerCandidate{baseline, moreExpensive}
	scope := newScope(20, 0)
	require.Zero(t, scope.choose(ctx, baseline, pool, false, false))
	require.Equal(t, "cost_guard", scope.decision.Reason)

	scope = newScope(550, 20)
	require.Zero(t, scope.choose(ctx, baseline, pool, false, false))
	require.Equal(t, "insufficient_evidence", scope.decision.Reason)

	scope = newScope(20, 20)
	require.Zero(t, scope.choose(ctx, baseline, pool, false, true))
	require.False(t, scope.decision.Exploration)

	scope = newScope(20, 20)
	require.Zero(t, scope.choose(ctx, baseline, pool, true, false))
	require.Equal(t, "existing_affinity", scope.decision.Reason)

	scope = newScope(20, 20)
	require.Equal(t, int64(75), scope.choose(ctx, baseline, pool, false, false))
	require.True(t, scope.decision.Exploration)
	require.True(t, scope.allowFresh(moreExpensive.account))
	updatedRate := 1.2
	fresh := *moreExpensive.account
	fresh.RateMultiplier = &updatedRate
	require.False(t, scope.allowFresh(&fresh))
	require.True(t, scope.allowFresh(baseline.account))
}

func TestAdaptiveSchedulerFeatureAndSessionCohort(t *testing.T) {
	padding := strings.Repeat("x", 200<<10)
	first := "{\"reasoning\":{\"effort\":\"max\"},\"service_tier\":\"priority\",\"input\":\"" + padding + "\"}"
	last := "{\"input\":\"" + padding + "\",\"reasoning\":{\"effort\":\"max\"},\"service_tier\":\"priority\"}"
	f := adaptiveSchedulerRequestFeatures(AdaptiveSchedulerResponses, []byte(first), true)
	require.Equal(t, f, adaptiveSchedulerRequestFeatures(AdaptiveSchedulerResponses, []byte(last), true))
	require.Equal(t, "max", f.effort)
	require.Equal(t, "fast", f.tier)
	require.Equal(t, uint8(3), f.size)

	a, e, stable := adaptiveSchedulerCohort(1, 3, "session")
	b, f2, another := adaptiveSchedulerCohort(1, 4, "session")
	require.True(t, stable && another)
	require.Equal(t, a, b)
	require.Equal(t, e, f2)
	c, _, stable := adaptiveSchedulerCohort(1, 3, "")
	d, _, another := adaptiveSchedulerCohort(1, 4, "")
	require.True(t, stable && another)
	require.NotEqual(t, c, d)
	_, _, stable = adaptiveSchedulerCohort(1, 0, "")
	require.False(t, stable)
}

func TestAdaptiveSchedulerStreamCompletion(t *testing.T) {
	ctx := context.Background()
	settings := &SettingService{}
	cfg := AdaptiveSchedulerConfig{AdaptiveSchedulerPolicy: AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerShadow, Profile: AdaptiveSchedulerBalanced}}
	request := &adaptiveSchedulerRequest{settings: settings, config: cfg, features: adaptiveSchedulerFeatures{protocol: AdaptiveSchedulerResponses, stream: true, exact: true}}
	ctx = context.WithValue(ctx, adaptiveSchedulerRequestKey{}, request)
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	svc := &OpenAIGatewayService{}
	doneResult := &OpenAIForwardResult{Stream: true, UpstreamModel: "gpt-5.4", Duration: 2 * time.Second,
		Usage: OpenAIUsage{InputTokens: 200, CacheReadInputTokens: 140}}
	attemptCtx := func() (context.Context, *adaptiveSchedulerAttempt) {
		attemptCtx := BeginAdaptiveSchedulerAttempt(ctx)
		return attemptCtx, adaptiveAttemptFromContext(attemptCtx)
	}

	unknown, _ := attemptCtx()
	svc.ObserveAdaptiveSchedulerAttempt(unknown, account, "gpt-5.4", doneResult, nil)

	incomplete, timing := attemptCtx()
	markAdaptiveResponsesEvent(timing, "{}", "response.created")
	require.Positive(t, timing.firstEvent.Load())
	require.Zero(t, timing.semantic.Load())
	svc.ObserveAdaptiveSchedulerAttempt(incomplete, account, "gpt-5.4", doneResult, nil)

	complete, timing := attemptCtx()
	markAdaptiveResponsesEvent(timing, "{\"delta\":\"hello\"}", "response.output_text.delta")
	require.Positive(t, timing.semantic.Load())
	markAdaptiveResponsesEvent(timing, "{}", "response.completed")
	svc.ObserveAdaptiveSchedulerAttempt(complete, account, "gpt-5.4", doneResult, nil)

	failed, _ := attemptCtx()
	svc.ObserveAdaptiveSchedulerAttempt(failed, account, "gpt-5.4", nil, &UpstreamFailoverError{StatusCode: 502})
	canceled, _ := attemptCtx()
	svc.ObserveAdaptiveSchedulerAttempt(canceled, account, "gpt-5.4", nil, context.Canceled)

	stats := settings.adaptiveScheduler.stats.snapshot(time.Now())
	require.Equal(t, int64(5), stats.Attempts)
	require.Equal(t, int64(1), stats.Completed)
	require.Equal(t, int64(1), stats.Incomplete)
	require.Equal(t, int64(1), stats.Failed)
	require.Equal(t, int64(1), stats.Canceled)
	require.Equal(t, int64(1), stats.Ignored)
	require.Len(t, stats.RecentModels, 1)
	require.Equal(t, int64(5), stats.RecentModels[0].Attempts)
	require.Positive(t, *stats.RecentModels[0].SemanticTTFTMs)
	require.Positive(t, *stats.RecentModels[0].FirstEventMs)
	require.InDelta(t, 0.7, *stats.RecentModels[0].CacheReadRatio, 1e-12)
	require.Zero(t, settings.adaptiveScheduler.stats.snapshot(time.Now().Add(3*time.Hour)).TrackedSeries)
}

type adaptivePolicyTestRepo struct {
	SettingRepository
	mu     sync.Mutex
	value  string
	racing string
}

func (r *adaptivePolicyTestRepo) GetValue(ctx context.Context, _ string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.value == "" {
		return "", ErrSettingNotFound
	}
	return r.value, ctx.Err()
}

func (r *adaptivePolicyTestRepo) CompareAndSwapAdaptiveSchedulerConfig(_ context.Context, previous *string, next string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.racing != "" {
		r.value, r.racing = r.racing, ""
	}
	if previous == nil && r.value != "" || previous != nil && r.value != *previous {
		return false, nil
	}
	r.value = next
	return true, nil
}

func TestAdaptiveSchedulerSettingsCASAndInvalidPolicy(t *testing.T) {
	ctx := context.Background()
	repo := &adaptivePolicyTestRepo{
		value:  "{\"mode\":\"shadow\",\"profile\":\"balanced\"}",
		racing: "{\"mode\":\"shadow\",\"profile\":\"speed\"}",
	}
	settings := &SettingService{settingRepo: repo}
	rollout := 45
	status, err := settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{RolloutPercent: &rollout})
	require.NoError(t, err)
	require.Equal(t, AdaptiveSchedulerSpeed, status.Policy.Profile)
	require.Equal(t, 45, status.Policy.RolloutPercent)
	require.Equal(t, AdaptiveSchedulerShadow, settings.adaptiveSchedulerConfig().config.Mode)

	tooHigh := 101
	_, err = settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{RolloutPercent: &tooHigh})
	require.ErrorContains(t, err, "rollout_percent")
	overrides := map[string]AdaptiveSchedulerPolicy{"033": {Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerEconomy}}
	_, err = settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{GroupOverrides: &overrides})
	require.ErrorContains(t, err, "positive decimal group IDs")
	overrides = map[string]AdaptiveSchedulerPolicy{"33": {Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerEconomy}}
	status, err = settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{GroupOverrides: &overrides})
	require.NoError(t, err)
	require.Equal(t, AdaptiveSchedulerEnforce, status.Policy.forGroup(33).Mode)
	require.Equal(t, AdaptiveSchedulerShadow, status.Policy.forGroup(34).Mode)

	repo.value = "null"
	status = settings.GetAdaptiveSchedulerStatus(ctx)
	require.Equal(t, "invalid_policy", status.ConfigError)
	require.Equal(t, AdaptiveSchedulerOff, status.Policy.Mode)
}

type adaptivePolicySlowRepo struct {
	adaptivePolicyTestRepo
	readStarted chan struct{}
	release     chan struct{}
}

func (r *adaptivePolicySlowRepo) GetValue(ctx context.Context, _ string) (string, error) {
	select {
	case r.readStarted <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case <-r.release:
		return "", ctx.Err()
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestAdaptiveSchedulerRequestReadDoesNotWaitForDB(t *testing.T) {
	settings := &SettingService{settingRepo: &adaptivePolicySlowRepo{
		readStarted: make(chan struct{}, 1), release: make(chan struct{}),
	}}
	repo := settings.settingRepo.(*adaptivePolicySlowRepo)
	t.Cleanup(func() { close(repo.release) })
	ctx := context.Background()
	prepared := make(chan context.Context, 1)
	go func() {
		prepared <- settings.prepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, []byte("{}"), true)
	}()
	select {
	case result := <-prepared:
		require.Equal(t, ctx, result)
	case <-time.After(time.Second):
		t.Fatal("request waited for blocked settings read")
	}
	select {
	case <-repo.readStarted:
	case <-time.After(time.Second):
		t.Fatal("settings refresh did not start")
	}
	cfg := AdaptiveSchedulerConfig{AdaptiveSchedulerPolicy: AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerSpeed, RolloutPercent: 100}}
	settings.adaptiveScheduler.config.Store(&cachedAdaptiveSchedulerConfig{config: cfg, active: true, expiresAt: time.Now().Add(-3 * time.Second)})
	require.Equal(t, ctx, settings.prepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, nil, true))
}

func TestAdaptiveSchedulerNativeClaudeLoadSelection(t *testing.T) {
	settings := &SettingService{settingRepo: &adaptivePolicyTestRepo{}}
	policy := AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerSpeed, RolloutPercent: 100}
	settings.adaptiveScheduler.config.Store(&cachedAdaptiveSchedulerConfig{
		config: AdaptiveSchedulerConfig{AdaptiveSchedulerPolicy: policy}, active: true, expiresAt: time.Now().Add(time.Hour),
	})
	rate := 1.0
	repo := schedulerTestOpenAIAccountRepo{accounts: []Account{
		{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1, Concurrency: 2, RateMultiplier: &rate},
		{ID: 2, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 2, Concurrency: 2, RateMultiplier: &rate},
	}}
	load := &upstreamCostTrackingConcurrencyCache{loadMap: map[int64]*AccountLoadInfo{
		1: {AccountID: 1}, 2: {AccountID: 2},
	}}
	cfg := &config.Config{}
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	groupID := int64(10)
	const requestedModel = "claude-sonnet-alias"
	const upstreamModel = "claude-sonnet-4-6"
	channel := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{groupID}, ModelMapping: map[string]map[string]string{
		PlatformAnthropic: {requestedModel: upstreamModel},
	}}
	channelService := newTestChannelService(makeStandardRepo(channel, map[int64]string{groupID: PlatformAnthropic}))
	gateway := &GatewayService{cfg: cfg, settingService: settings, accountRepo: repo, concurrencyService: NewConcurrencyService(load), channelService: channelService}
	ctx := context.WithValue(context.Background(), ctxkey.ForcePlatform, PlatformAnthropic)
	ctx = gateway.PrepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerMessages, []byte("{}"), true)
	features := adaptiveRequestFromContext(ctx).features

	for range adaptiveSchedulerMinSamples {
		for id, latency := range map[int64]int64{1: 3500, 2: 800} {
			key := adaptiveSchedulerStatsKey{groupID: groupID, accountID: id, platform: PlatformAnthropic, model: upstreamModel, features: features}
			settings.adaptiveScheduler.stats.record(time.Now(), key, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, semanticTTFTMs: latency})
		}
	}
	selected, err := gateway.SelectAccountWithLoadAwareness(ctx, &groupID, "stable-session", requestedModel, nil, "", 0)
	require.NoError(t, err)
	require.Equal(t, int64(2), selected.Account.ID)
	require.Equal(t, 1, load.totalAcquires())
	selected.ReleaseFunc()

	// A rejected attempt may have no result model. It still belongs to the
	// target chosen through the channel for this account.
	attemptCtx := BeginAdaptiveSchedulerAttempt(ctx)
	gateway.ObserveAdaptiveSchedulerAttempt(attemptCtx, selected.Account, requestedModel, nil, &UpstreamFailoverError{StatusCode: 502})
	rows := settings.adaptiveScheduler.stats.snapshot(time.Now()).RecentModels
	require.Len(t, rows, 2)
	require.Equal(t, selected.Account.ID, rows[0].AccountID)
	require.Equal(t, upstreamModel, rows[0].Model)
	require.Equal(t, int64(1), rows[0].Failed)
}

func TestAdaptiveSchedulerProfilesAndRetrySupplierEvidence(t *testing.T) {
	baseline := adaptiveSchedulerEvidence{exactLatency: 1200}
	faster := adaptiveSchedulerEvidence{exactLatency: 950}
	load := &AccountLoadInfo{}
	require.Negative(t, adaptiveSchedulerScore(AdaptiveSchedulerEconomy, baseline, faster, 0.87, 1.03, load, load))
	require.Greater(t, adaptiveSchedulerScore(AdaptiveSchedulerSpeed, baseline, faster, 0.87, 1.03, load, load), 0.08)

	settings := &SettingService{}
	features := adaptiveSchedulerFeatures{protocol: AdaptiveSchedulerResponses, stream: true, exact: true}
	request := &adaptiveSchedulerRequest{settings: settings, features: features}
	ctx := context.WithValue(context.Background(), adaptiveSchedulerRequestKey{}, request)
	rate := 1.0
	first := adaptiveSchedulerCandidate{account: &Account{
		ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, RateMultiplier: &rate, Concurrency: 2,
		Credentials: map[string]any{"base_url": "https://same.invalid/v1"},
	}, load: load}
	second := adaptiveSchedulerCandidate{account: &Account{
		ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, RateMultiplier: &rate, Concurrency: 2,
		Credentials: map[string]any{"base_url": "https://alternative.invalid/v1"},
	}, load: load}
	for range adaptiveSchedulerMinSamples {
		for _, item := range []adaptiveSchedulerCandidate{first, second} {
			key := adaptiveSchedulerStatsKey{accountID: item.account.ID, platform: PlatformOpenAI, model: "gpt-5.4", features: features}
			settings.adaptiveScheduler.stats.record(time.Now(), key, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, semanticTTFTMs: 1200})
		}
	}
	scope := func() *adaptiveSchedulerSelection {
		return &adaptiveSchedulerSelection{
			request: request, enforce: true, policy: AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerBalanced},
			decision: AdaptiveSchedulerDecision{Platform: PlatformOpenAI, Model: "gpt-5.4"}, requestedModel: "gpt-5.4",
		}
	}
	rememberAdaptiveSupplierFailure(ctx, first.account, adaptiveSchedulerFailed, &UpstreamFailoverError{
		StatusCode: 402, Stage: GatewayFailureStageAccountAuth, Scope: GatewayFailureScopeAccount,
	})
	require.Nil(t, request.lastBadSupplier.Load())
	require.Zero(t, scope().choose(ctx, first, []adaptiveSchedulerCandidate{first, second}, false, true))

	rememberAdaptiveSupplierFailure(ctx, first.account, adaptiveSchedulerFailed, &UpstreamFailoverError{StatusCode: 502})
	require.Equal(t, int64(2), scope().choose(ctx, first, []adaptiveSchedulerCandidate{first, second}, false, true))
	require.Zero(t, scope().choose(ctx, first, []adaptiveSchedulerCandidate{first, second}, false, false))
}

func TestAdaptiveSchedulerRequestScopedStreamFailuresDontTrainAccount(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name, payload string
		err           error
		expected      adaptiveSchedulerOutcome
	}{
		{name: "content policy frame", payload: "{\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"content_policy_violation\"}}}", expected: adaptiveSchedulerIgnored},
		{name: "content filter incomplete", payload: "{\"type\":\"response.failed\",\"response\":{\"incomplete_details\":{\"reason\":\"content_filter\"}}}", expected: adaptiveSchedulerIgnored},
		{name: "typed request failure", payload: "{\"type\":\"response.failed\"}", err: &UpstreamFailoverError{StatusCode: 400, Scope: GatewayFailureScopeRequest}, expected: adaptiveSchedulerIgnored},
		{name: "real incomplete", payload: "{\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"server_error\"}}}", expected: adaptiveSchedulerIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempt := &adaptiveSchedulerAttempt{start: time.Now()}
			markAdaptiveResponsesEvent(attempt, tc.payload, "response.failed")
			require.Equal(t, tc.expected, adaptiveSchedulerClassifyOutcome(ctx, attempt, true, false, tc.err))
		})
	}
}

type adaptivePolicyLateRefreshRepo struct {
	adaptivePolicyTestRepo
	started chan struct{}
	release chan struct{}
	reads   atomic.Int64
}

func (r *adaptivePolicyLateRefreshRepo) GetValue(ctx context.Context, key string) (string, error) {
	if r.reads.Add(1) != 1 {
		return r.adaptivePolicyTestRepo.GetValue(ctx, key)
	}
	value, err := r.adaptivePolicyTestRepo.GetValue(ctx, key)
	close(r.started)
	select {
	case <-r.release:
		return value, err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestAdaptiveSchedulerBackgroundRefreshDoesNotReplaceSavedPolicy(t *testing.T) {
	repo := &adaptivePolicyLateRefreshRepo{
		adaptivePolicyTestRepo: adaptivePolicyTestRepo{value: "{\"mode\":\"shadow\",\"profile\":\"balanced\"}"},
		started:                make(chan struct{}), release: make(chan struct{}),
	}
	settings := &SettingService{settingRepo: repo}
	ctx := context.Background()
	require.Equal(t, AdaptiveSchedulerOff, settings.adaptiveSchedulerConfig().config.Mode)
	select {
	case <-repo.started:
	case <-time.After(time.Second):
		t.Fatal("settings refresh did not start")
	}
	mode := AdaptiveSchedulerEnforce
	status, err := settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{Mode: &mode})
	close(repo.release)
	require.NoError(t, err)
	require.Equal(t, AdaptiveSchedulerEnforce, status.Policy.Mode)
	require.Eventually(t, func() bool {
		return !settings.adaptiveScheduler.refreshing.Load()
	}, time.Second, time.Millisecond)
	require.Equal(t, AdaptiveSchedulerEnforce, settings.adaptiveSchedulerConfig().config.Mode)
}

type adaptiveFreshRateAccountRepo struct {
	schedulerTestOpenAIAccountRepo
	accountID int64
	freshRate float64
}

func (r *adaptiveFreshRateAccountRepo) GetByID(ctx context.Context, id int64) (*Account, error) {
	account, err := r.schedulerTestOpenAIAccountRepo.GetByID(ctx, id)
	if err != nil || id != r.accountID {
		return account, err
	}
	fresh := *account
	fresh.RateMultiplier = &r.freshRate
	return &fresh, nil
}

func TestAdaptiveSchedulerPromotionCostChangeKeepsOrdinaryFallback(t *testing.T) {
	for _, test := range []struct {
		name, advanced string
		acquires       []int64
	}{
		{name: "advanced", advanced: "true", acquires: []int64{75, 71, 75}},
		{name: "legacy", advanced: "false", acquires: []int64{71, 75}},
	} {
		t.Run(test.name, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			policy := AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerSpeed, RolloutPercent: 100}
			settings := &SettingService{settingRepo: &adaptivePolicyTestRepo{}}
			settings.adaptiveScheduler.config.Store(&cachedAdaptiveSchedulerConfig{
				config: AdaptiveSchedulerConfig{AdaptiveSchedulerPolicy: policy}, active: true, expiresAt: time.Now().Add(time.Hour),
			})
			rate := 0.87
			const requestedModel = "gpt-5.4"
			repo := &adaptiveFreshRateAccountRepo{
				schedulerTestOpenAIAccountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{
					{ID: 71, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 1, Concurrency: 2, RateMultiplier: &rate},
					{ID: 75, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: 2, Concurrency: 2, RateMultiplier: &rate},
				}},
				accountID: 75, freshRate: 1.03,
			}
			var acquired, released []int64
			cache := schedulerTestConcurrencyCache{
				loadMap:        map[int64]*AccountLoadInfo{71: {AccountID: 71}, 75: {AccountID: 75}},
				acquireResults: map[int64]bool{71: false, 75: true},
				acquiredIDs:    &acquired, releasedIDs: &released,
			}
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			cfg.Gateway.OpenAIWS.LBTopK = 2
			cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 9
			snapshot := &openAISnapshotCacheStub{
				snapshotAccounts: []*Account{&repo.accounts[0], &repo.accounts[1]},
				accountsByID:     map[int64]*Account{71: &repo.accounts[0], 75: &repo.accounts[1]},
			}
			svc := &OpenAIGatewayService{
				cfg: cfg, settingService: settings, accountRepo: repo,
				schedulerSnapshot:  &SchedulerSnapshotService{cache: snapshot},
				concurrencyService: NewConcurrencyService(cache),
				rateLimitService:   newOpenAIAdvancedSchedulerRateLimitService(test.advanced),
			}
			ctx := svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, []byte("{}"), true)
			features := adaptiveRequestFromContext(ctx).features
			for range adaptiveSchedulerMinSamples {
				for id, timing := range map[int64]int64{71: 4500, 75: 700} {
					settings.adaptiveScheduler.stats.record(time.Now(), adaptiveSchedulerStatsKey{
						accountID: id, platform: PlatformOpenAI, model: requestedModel, features: features,
					}, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, semanticTTFTMs: timing})
				}
			}
			selection, _, err := svc.SelectAccountWithScheduler(ctx, nil, "", "baseline-71", requestedModel, nil, OpenAIUpstreamTransportAny, false)
			require.NoError(t, err)
			require.NotNil(t, selection)
			require.Equal(t, int64(75), selection.Account.ID)
			require.True(t, selection.Acquired)
			selection.ReleaseFunc()
			require.Equal(t, test.acquires, acquired)
			if test.advanced == "true" {
				require.Equal(t, []int64{75, 75}, released, "release the cost-vetoed slot and the later ordinary slot")
			} else {
				require.Equal(t, []int64{75}, released)
			}
			state := settings.adaptiveScheduler.stats.snapshot(time.Now())
			require.Len(t, state.RecentDecisions, 1)
			require.Equal(t, int64(71), state.RecentDecisions[0].BaselineAccountID)
			require.Equal(t, int64(75), state.RecentDecisions[0].ProposedAccountID)
			require.Equal(t, "cost_guard", state.RecentDecisions[0].Reason)
			require.False(t, state.RecentDecisions[0].Applied, "ordinary fallback does not count as an adaptive choice")
		})
	}
}
