//go:build unit

package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAdaptivePerformanceSignals(t *testing.T) {
	now := time.Now()
	key := adaptiveSchedulerStatsKey{groupID: 1, accountID: 2, model: "gpt-test", platform: PlatformOpenAI, features: adaptiveSchedulerFeatures{protocol: AdaptiveSchedulerResponses, stream: true, exact: true, effort: "high", size: 2}}
	var stats adaptiveSchedulerStats
	sample := adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, durationMs: 3000, semanticTTFTMs: 1000, outputTokens: 100}
	for range 5 {
		stats.record(now, key, sample)
	}
	rows := stats.snapshot(now).RecentModels
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].TPS, "streaming throughput must reach the cross-group model view")
	require.Equal(t, 50.0, *rows[0].TPS)
	nonStream := key
	nonStream.features.stream = false
	stats.record(now, nonStream, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, durationMs: 4000, semanticTTFTMs: 1000, outputTokens: 600})
	require.Equal(t, 50.0, *stats.snapshot(now).RecentModels[0].TPS)
	e := stats.evidenceWithin(now, key, adaptiveSchedulerSeriesTTL)
	require.Equal(t, 50.0, e.tps)
	other := key
	other.features.effort = "xhigh"
	require.Zero(t, stats.evidenceWithin(now, other, adaptiveSchedulerSeriesTTL).tps)
	other.features = key.features
	other.features.warm = true
	require.Zero(t, stats.evidenceWithin(now, other, adaptiveSchedulerSeriesTTL).tps)
	candidate := e
	candidate.tps = 100
	load := &AccountLoadInfo{}
	require.Greater(t, adaptiveSchedulerScore(AdaptiveSchedulerSpeed, e, candidate, 1, 1, load, load), 0.08)
	candidate.tps = 0
	require.Zero(t, adaptiveSchedulerScore(AdaptiveSchedulerSpeed, e, candidate, 1, 1, load, load))
	for _, bad := range []adaptiveSchedulerObservation{
		{outcome: adaptiveSchedulerIncomplete, durationMs: 3000, semanticTTFTMs: 1000, outputTokens: 100},
		{outcome: adaptiveSchedulerCompleted, durationMs: 1000, semanticTTFTMs: 1000, outputTokens: 100},
		{outcome: adaptiveSchedulerCompleted, durationMs: 3000, outputTokens: 100},
		{outcome: adaptiveSchedulerCompleted, durationMs: 3000, semanticTTFTMs: 1000, outputTokens: 1},
	} {
		require.Zero(t, bad.throughput())
	}
}

func TestAdaptiveTuningCompatibility(t *testing.T) {
	cfg, err := decodeAdaptiveSchedulerConfig(`{"mode":"enforce","profile":"speed"}`)
	require.NoError(t, err)
	require.Equal(t, defaultAdaptiveTuning(), cfg.Tuning)
	cfg.Tuning.ExplorationPercent = 0
	require.NoError(t, cfg.validate())
	cfg.Tuning.SlowSeconds[1] = 1
	require.Error(t, cfg.validate())
	cfg.Tuning = defaultAdaptiveTuning()
	cfg.Tuning.WindowMinutes = 0
	require.Error(t, cfg.validate())
}
