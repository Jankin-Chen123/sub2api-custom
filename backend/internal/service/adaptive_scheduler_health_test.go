//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type adaptiveHealthRepo struct {
	adaptivePolicyTestRepo
	legacy, enabled, monitor string
}

func (r *adaptiveHealthRepo) GetValue(ctx context.Context, key string) (string, error) {
	switch key {
	case SettingKeyChannelMonitorHealthMode:
		return r.legacy, nil
	case SettingKeyChannelMonitorEnabled:
		return r.enabled, nil
	case SettingKeyChannelMonitorMode:
		return r.monitor, nil
	}
	return r.adaptivePolicyTestRepo.GetValue(ctx, key)
}

func TestUnifiedHealthPolicyOwnership(t *testing.T) {
	ctx := context.Background()
	repo := &adaptiveHealthRepo{legacy: "enabled", enabled: "true", monitor: "v1"}
	settings := &SettingService{settingRepo: repo}
	status := settings.GetAdaptiveSchedulerStatus(ctx)
	require.Equal(t, ChannelMonitorHealthGateEnabled, status.LegacyHealthMode)
	require.Equal(t, ChannelMonitorHealthGateEnabled, channelMonitorHealthMode(ctx, settings))
	mode := AdaptiveSchedulerShadow
	status, err := settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{Mode: &mode})
	require.NoError(t, err)
	require.Empty(t, status.LegacyHealthMode)
	require.Equal(t, ChannelMonitorHealthGateOff, channelMonitorHealthMode(ctx, settings))
	prepared := settings.prepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, nil, true)
	require.True(t, adaptiveRequestFromContext(prepared).probeHealth)
	require.Nil(t, adaptiveRequestFromContext(settings.prepareAdaptiveSchedulerRequest(withChannelMonitorProbe(ctx), AdaptiveSchedulerResponses, nil, true)))
	for _, tc := range []struct{ enabled, monitor string }{{"false", "v1"}, {"true", "v2"}} {
		repo.enabled, repo.monitor = tc.enabled, tc.monitor
		settings.GetAdaptiveSchedulerStatus(ctx)
		prepared = settings.prepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, nil, true)
		require.False(t, adaptiveRequestFromContext(prepared).probeHealth)
	}
	mode = AdaptiveSchedulerOff
	_, err = settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{Mode: &mode})
	require.NoError(t, err)
	repo.enabled, repo.monitor = "true", "v1"
	settings.GetAdaptiveSchedulerStatus(ctx)
	require.Equal(t, ChannelMonitorHealthGateOff, channelMonitorHealthMode(ctx, settings))
	require.Nil(t, adaptiveRequestFromContext(settings.prepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, nil, true)))
}

func TestUnifiedHealthSelection(t *testing.T) {
	resetChannelMonitorHealthCacheForTest()
	t.Cleanup(resetChannelMonitorHealthCacheForTest)
	now := time.Now()
	group := int64(41)
	model := "Model-A"
	for _, platform := range []string{PlatformOpenAI, PlatformAnthropic} {
		t.Run(platform, func(t *testing.T) {
			settings := &SettingService{}
			rate := 1.0
			candidate := func(id int64) adaptiveSchedulerCandidate {
				return adaptiveSchedulerCandidate{account: &Account{ID: id, Platform: platform, Type: AccountTypeAPIKey, RateMultiplier: &rate, Concurrency: 2}, load: &AccountLoadInfo{}}
			}
			a, b := candidate(1), candidate(2)
			pool := []adaptiveSchedulerCandidate{a, b}
			put := func(id int64, state string, expiry time.Time) {
				cacheChannelMonitorHealthSnapshots([]*ChannelMonitorAccountHealthSnapshot{{
					GroupID: group, AccountID: id, Provider: platform, Model: model, HealthState: state, Score: 20, SampleCount: 6, ConsecutiveFailures: 3, LastProbeAt: now, ExpiresAt: expiry,
				}})
			}
			put(1, ChannelMonitorHealthStateUnhealthy, now.Add(time.Minute))
			put(2, ChannelMonitorHealthStateHealthy, now.Add(time.Minute))
			cfg := defaultAdaptiveSchedulerConfig()
			cfg.Mode = AdaptiveSchedulerShadow
			request := &adaptiveSchedulerRequest{settings: settings, config: cfg, probeHealth: true, features: adaptiveSchedulerFeatures{protocol: AdaptiveSchedulerResponses, stream: true}}
			ctx := context.WithValue(context.Background(), adaptiveSchedulerRequestKey{}, request)
			choose := func(groupID int64, sticky bool) (int64, *adaptiveSchedulerSelection) {
				local, scope := newAdaptiveSchedulerSelection(ctx, &groupID, platform, model, "stable-session")
				require.NotNil(t, scope)
				scope.seed = 999
				return scope.choose(local, a, pool, sticky, false), scope
			}
			id, scope := choose(group, false)
			require.Zero(t, id)
			require.Equal(t, int64(2), scope.decision.ProposedAccountID)
			require.Equal(t, "probe_health", scope.decision.Reason)
			request.config.Mode = AdaptiveSchedulerEnforce
			id, scope = choose(group, false)
			require.Zero(t, id)
			require.Equal(t, "outside_rollout", scope.decision.Reason)
			request.config.RolloutPercent = 100
			id, _ = choose(group, false)
			require.Equal(t, int64(2), id)
			id, _ = choose(group, true)
			require.Zero(t, id)
			id, _ = choose(group+1, false)
			require.Zero(t, id)
			request.config.GroupOverrides = map[string]AdaptiveSchedulerPolicy{"41": {Mode: AdaptiveSchedulerOff, Profile: AdaptiveSchedulerBalanced}}
			_, disabled := newAdaptiveSchedulerSelection(ctx, &group, platform, model, "session")
			require.Nil(t, disabled)
			require.Equal(t, ChannelMonitorHealthGateOff, channelMonitorHealthMode(ctx, settings))
			request.config.GroupOverrides = nil
			expensive := 1.1
			b.account.RateMultiplier = &expensive
			id, scope = choose(group, false)
			require.Zero(t, id)
			require.Equal(t, "cost_guard", scope.decision.Reason)
			b.account.RateMultiplier = &rate
			b.account.Priority = 2
			id, _ = choose(group, false)
			require.Zero(t, id)
			b.account.Priority = 0
			put(2, ChannelMonitorHealthStateUnhealthy, now.Add(time.Minute))
			id, _ = choose(group, false)
			require.Zero(t, id)
			put(2, ChannelMonitorHealthStateHealthy, now.Add(-time.Minute))
			id, _ = choose(group, false)
			require.Zero(t, id)
			put(2, ChannelMonitorHealthStateHealthy, now.Add(time.Minute))
			request.probeHealth = false
			id, _ = choose(group, false)
			require.Zero(t, id)
			request.probeHealth = true
			// Early real failures must override a healthy probe even before
			// five usable requests exist. Use a separate request runtime below.
			for range 2 {
				settings.adaptiveScheduler.stats.record(now, adaptiveSchedulerStatsKey{groupID: group,
					accountID: 2, platform: platform, model: "model-a", features: request.features,
				}, adaptiveSchedulerObservation{outcome: adaptiveSchedulerFailed})
			}
			id, _ = choose(group, false)
			require.Zero(t, id)
			settings = &SettingService{}
			request.settings = settings
			for range adaptiveSchedulerMinSamples {
				for account, ms := range map[int64]int64{1: 3000, 2: 500} {
					settings.adaptiveScheduler.stats.record(now, adaptiveSchedulerStatsKey{groupID: group, accountID: account, platform: platform, model: "model-a", features: request.features}, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, semanticTTFTMs: ms})
				}
			}
			put(1, ChannelMonitorHealthStateHealthy, now.Add(time.Minute))
			put(2, ChannelMonitorHealthStateUnhealthy, now.Add(time.Minute))
			id, scope = choose(group, false)
			require.Zero(t, id)
			require.True(t, scope.decision.ProbeHealthUsed)
			put(2, ChannelMonitorHealthStateUnhealthy, now.Add(-time.Minute))
			id, _ = choose(group, false)
			require.Equal(t, int64(2), id)
		})
	}
}

func TestUnifiedHealthDoesNotStackFailures(t *testing.T) {
	resetChannelMonitorHealthCacheForTest()
	t.Cleanup(resetChannelMonitorHealthCacheForTest)
	now := time.Now()
	group := int64(7)
	rate := 1.0
	settings := &SettingService{}
	cfg := defaultAdaptiveSchedulerConfig()
	cfg.Mode, cfg.RolloutPercent = AdaptiveSchedulerEnforce, 100
	request := &adaptiveSchedulerRequest{settings: settings, config: cfg, probeHealth: true, features: adaptiveSchedulerFeatures{protocol: AdaptiveSchedulerResponses, stream: true}}
	ctx := context.WithValue(context.Background(), adaptiveSchedulerRequestKey{}, request)
	var pool []adaptiveSchedulerCandidate
	for _, id := range []int64{1, 2} {
		pool = append(pool, adaptiveSchedulerCandidate{account: &Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, RateMultiplier: &rate}, load: &AccountLoadInfo{}})
		key := adaptiveSchedulerStatsKey{groupID: group, accountID: id, platform: PlatformOpenAI, model: "gpt-test", features: request.features}
		for range adaptiveSchedulerMinSamples {
			settings.adaptiveScheduler.stats.record(now, key, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, semanticTTFTMs: 800})
		}
		settings.adaptiveScheduler.stats.record(now, key, adaptiveSchedulerObservation{outcome: adaptiveSchedulerFailed})
	}
	// Both accounts have identical measured risk (20%). A degraded probe
	// on the baseline alone must not add another 6% and flip the decision.
	cacheChannelMonitorHealthSnapshots([]*ChannelMonitorAccountHealthSnapshot{{
		GroupID: group, AccountID: 1, Provider: PlatformOpenAI, Model: "gpt-test", SampleCount: 6,
		HealthState: ChannelMonitorHealthStateDegraded, LastProbeAt: now, ExpiresAt: now.Add(time.Minute),
	}})
	local, scope := newAdaptiveSchedulerSelection(ctx, &group, PlatformOpenAI, "gpt-test", "s")
	require.Zero(t, scope.choose(local, pool[0], pool, false, false))
	require.True(t, scope.decision.ProbeHealthUsed)
	require.Equal(t, int64(1), scope.decision.ProposedAccountID)
}
