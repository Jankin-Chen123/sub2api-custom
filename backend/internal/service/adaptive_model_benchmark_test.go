//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// Includes request preparation, account checks and slot acquisition, using
// in-memory fakes for Redis and the repository. It does not measure TTFT.
func BenchmarkAdaptiveHTTPSelection(b *testing.B) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	b.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
	for _, scenario := range []string{"sticky", "switch", "cold"} {
		b.Run(scenario, func(b *testing.B) {
			settings := &SettingService{settingRepo: &adaptivePolicyTestRepo{}}
			settings.adaptiveScheduler.config.Store(&cachedAdaptiveSchedulerConfig{
				config: AdaptiveSchedulerConfig{AdaptiveSchedulerPolicy: AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerEnforce, Profile: AdaptiveSchedulerBalanced, RolloutPercent: 100}}, active: true, expiresAt: time.Now().Add(time.Hour),
			})
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			cfg.Gateway.OpenAIWS.LBTopK = 1
			cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
			rate := 1.0
			repo := schedulerTestOpenAIAccountRepo{}
			load := &upstreamCostTrackingConcurrencyCache{loadMap: map[int64]*AccountLoadInfo{}}
			for i := int64(1); i <= 100; i++ {
				repo.accounts = append(repo.accounts, Account{ID: i, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Priority: int(i), Concurrency: 4, RateMultiplier: &rate})
				load.loadMap[i] = &AccountLoadInfo{AccountID: i}
			}
			cache := &schedulerTestGatewayCache{}
			svc := &OpenAIGatewayService{cfg: cfg, settingService: settings, cache: cache, accountRepo: repo, concurrencyService: NewConcurrencyService(load), rateLimitService: newOpenAIAdvancedSchedulerRateLimitService("true")}
			models := [2]string{"gpt-5.4", "gpt-5.5"}
			bodies := [2][]byte{[]byte("{\"model\":\"gpt-5.4\"}"), []byte("{\"model\":\"gpt-5.5\"}")}
			// Include sampled routes so both versions exercise real ranking.
			for i, model := range models {
				ctx := svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, bodies[i], true)
				features := adaptiveRequestFromContext(ctx).features
				now := time.Now()
				for id := range load.loadMap {
					for range adaptiveSchedulerMinSamples {
						settings.adaptiveScheduler.stats.record(now, adaptiveSchedulerStatsKey{accountID: id, platform: PlatformOpenAI, model: model, features: features}, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, semanticTTFTMs: 500})
					}
				}
			}
			run := func(index int) {
				ctx := svc.PrepareAdaptiveSchedulerRequest(context.Background(), AdaptiveSchedulerResponses, bodies[index], true)
				result, _, err := svc.SelectAccountWithScheduler(ctx, nil, "", "session", models[index], nil, OpenAIUpstreamTransportAny, false)
				if err != nil {
					b.Fatal(err)
				}
				result.ReleaseFunc()
				load.acquireLimits[result.Account.ID] = load.acquireLimits[result.Account.ID][:0]
			}
			run(0)
			run(1)
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				if scenario == "cold" {
					clear(cache.sessionBindings)
				}
				if scenario == "switch" {
					i = 1 - i
				}
				run(i)
			}
		})
	}
}
