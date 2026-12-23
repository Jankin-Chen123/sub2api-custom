//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type telemetryTestRepo struct {
	SettingRepository
	raw       string
	writes    int
	fail      bool
	readFail  bool
	reads     int
	readGate  chan struct{}
	writeGate chan struct{}
}

func (r *telemetryTestRepo) GetValue(_ context.Context, _ string) (string, error) {
	r.reads++
	if r.readFail {
		return "", errors.New("read failed")
	}
	if r.readGate != nil {
		<-r.readGate
	}
	if r.raw == "" {
		return "", ErrSettingNotFound
	}
	return r.raw, nil
}

func (r *telemetryTestRepo) Set(_ context.Context, _ string, value string) error {
	r.writes++
	if r.writeGate != nil {
		<-r.writeGate
	}
	if r.fail {
		return errors.New("store unavailable")
	}
	r.raw = value
	return nil
}

func telemetryKey(id int64) adaptiveSchedulerStatsKey {
	return adaptiveSchedulerStatsKey{groupID: 7, accountID: id, platform: PlatformOpenAI, model: "gpt-test", features: adaptiveSchedulerFeatures{protocol: AdaptiveSchedulerResponses, stream: true, exact: true, effort: "high", size: 2}}
}

func telemetrySample() adaptiveSchedulerObservation {
	return adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, durationMs: 3000, semanticTTFTMs: 1000, firstEventMs: 400, outputTokens: 100, cacheReadObserved: true, cacheReadRatio: .25}
}

func TestAdaptivePersistenceRoundTrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &telemetryTestRepo{}
		s := &SettingService{settingRepo: repo}
		s.ensureAdaptiveSchedulerStatsLoaded()
		synctest.Wait()
		k := telemetryKey(1)
		for range 5 {
			s.adaptiveScheduler.stats.record(time.Now(), k, telemetrySample())
		}
		s.persistAdaptiveSchedulerStats()
		synctest.Wait()
		require.Equal(t, 1, repo.writes)
		next := &SettingService{settingRepo: repo}
		next.ensureAdaptiveSchedulerStatsLoaded()
		synctest.Wait()
		got := next.adaptiveScheduler.stats.snapshot(time.Now())
		require.Len(t, got.RecentModels, 1)
		row := got.RecentModels[0]
		require.Equal(t, int64(5), row.Completed)
		require.Equal(t, 1000., requireMetric(t, row.SemanticTTFTMs))
		require.Equal(t, 400., requireMetric(t, row.FirstEventMs))
		require.Equal(t, 3000., requireMetric(t, row.DurationMs))
		require.Equal(t, .25, requireMetric(t, row.CacheReadRatio))
		require.Equal(t, 50., requireMetric(t, row.TPS))
		evidence := next.adaptiveScheduler.stats.evidenceWithin(time.Now(), k, time.Minute)
		require.Equal(t, 50., evidence.tps)
		require.Equal(t, 1000., evidence.exactLatency)
		require.Equal(t, 5, evidence.reliability.samples)
		expired := next.adaptiveScheduler.stats.evidenceWithin(time.Now().Add(2*time.Minute), k, time.Minute)
		require.Zero(t, expired.tps)
		require.Zero(t, expired.exactLatency)
		require.Zero(t, evidence.reliability.value)
		time.Sleep(2 * time.Minute)
		next.persistAdaptiveSchedulerStats()
		synctest.Wait()
		require.Equal(t, 1, repo.writes, "unchanged stats must not be rewritten")
	})
}

func requireMetric(t *testing.T, v *float64) float64 {
	t.Helper()
	require.NotNil(t, v)
	return *v
}

func TestAdaptivePersistenceFailureCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &telemetryTestRepo{fail: true}
		s := &SettingService{settingRepo: repo}
		s.ensureAdaptiveSchedulerStatsLoaded()
		synctest.Wait()
		for range 50 {
			s.adaptiveScheduler.stats.record(time.Now(), telemetryKey(1), telemetrySample())
			s.persistAdaptiveSchedulerStats()
			synctest.Wait()
		}
		require.Equal(t, 1, repo.writes)
		time.Sleep(59 * time.Second)
		require.Equal(t, 1, repo.writes)
		repo.fail = false
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, 2, repo.writes)
		var snapshot adaptivePersistedStats
		require.NoError(t, json.Unmarshal([]byte(repo.raw), &snapshot))
		require.Equal(t, int64(50), snapshot.Counts.Completed)
	})
}

func TestAdaptivePersistenceBoundedNewestFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &telemetryTestRepo{}
		s := &SettingService{settingRepo: repo}
		s.ensureAdaptiveSchedulerStatsLoaded()
		synctest.Wait()
		for id := int64(1); id <= adaptiveSchedulerMaxSeries; id++ {
			k := telemetryKey(id)
			k.model = strings.Repeat("m", 128)
			k.features.effort = strings.Repeat("x", 700)
			k.features.protocol = ""
			s.adaptiveScheduler.stats.record(time.Now(), k, telemetrySample())
		}
		s.persistAdaptiveSchedulerStats()
		synctest.Wait()
		require.Equal(t, 1, repo.writes)
		require.LessOrEqual(t, len(repo.raw), adaptiveSchedulerPersistMaxBytes)
		var snap adaptivePersistedStats
		require.NoError(t, json.Unmarshal([]byte(repo.raw), &snap))
		require.NotEmpty(t, snap.Series)
		require.Less(t, len(snap.Series), adaptiveSchedulerMaxSeries)
		for i, row := range snap.Series {
			require.Equal(t, int64(adaptiveSchedulerMaxSeries-i), row.AccountID)
		}
		require.Equal(t, int64(adaptiveSchedulerMaxSeries), snap.Counts.Attempts)
		require.Equal(t, adaptiveSchedulerMaxSeries, len(s.adaptiveScheduler.stats.series))
	})
}

func TestAdaptivePersistenceStartupAndConcurrentWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &telemetryTestRepo{}
		s := &SettingService{settingRepo: repo}
		s.ensureAdaptiveSchedulerStatsLoaded()
		synctest.Wait()
		for range 5 {
			s.adaptiveScheduler.stats.record(time.Now(), telemetryKey(1), telemetrySample())
		}
		s.persistAdaptiveSchedulerStats()
		synctest.Wait()
		repo.readGate = make(chan struct{})
		repo.writeGate = make(chan struct{})
		next := &SettingService{settingRepo: repo}
		next.ensureAdaptiveSchedulerStatsLoaded()
		next.adaptiveScheduler.stats.record(time.Now(), telemetryKey(2), telemetrySample())
		next.persistAdaptiveSchedulerStats()
		synctest.Wait()
		assert.Equal(t, 1, repo.writes, "never overwrite an unread snapshot")
		close(repo.readGate)
		synctest.Wait()
		assert.Equal(t, int64(6), next.adaptiveScheduler.stats.snapshot(time.Now()).Attempts)
		assert.Equal(t, 2, repo.writes)
		next.adaptiveScheduler.stats.record(time.Now(), telemetryKey(2), telemetrySample())
		next.persistAdaptiveSchedulerStats()
		close(repo.writeGate)
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, 3, repo.writes)
		var saved adaptivePersistedStats
		require.NoError(t, json.Unmarshal([]byte(repo.raw), &saved))
		require.Equal(t, int64(7), saved.Counts.Attempts)
	})
}

func TestAdaptivePersistenceReadFailureAndLegacySnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &telemetryTestRepo{readFail: true}
		s := &SettingService{settingRepo: repo}
		s.adaptiveScheduler.stats.record(time.Now(), telemetryKey(3), telemetrySample())
		for range 10 {
			s.ensureAdaptiveSchedulerStatsLoaded()
			s.persistAdaptiveSchedulerStats()
			synctest.Wait()
		}
		require.Equal(t, 1, repo.reads)
		require.Zero(t, repo.writes)
		repo.readFail = false
		repo.raw = `{"Counts":{"attempts":9},"Series":[{"AccountID":1,"Model":"old","LastSeen":"` + time.Now().Format(time.RFC3339) + `","Semantic":{},"TPS":{},"Counts":{"completed":3}},{"AccountID":2,"Model":"expired","LastSeen":"1999-01-01T00:00:00Z"}]}`
		time.Sleep(time.Minute)
		s.ensureAdaptiveSchedulerStatsLoaded()
		synctest.Wait()
		got := s.adaptiveScheduler.stats.snapshot(time.Now())
		require.Equal(t, 2, repo.reads)
		require.Equal(t, 1, repo.writes)
		require.Equal(t, int64(10), got.Attempts)
		require.Len(t, got.RecentModels, 2)
		require.Equal(t, "old", got.RecentModels[1].Model)
		require.Equal(t, int64(3), got.RecentModels[1].Completed)
		require.Nil(t, got.RecentModels[1].TPS)
		require.Nil(t, got.RecentModels[1].SemanticTTFTMs)
	})
}

func TestAdaptivePersistenceLiveSamplesWin(t *testing.T) {
	var old, live adaptiveSchedulerStats
	now := time.Now()
	for range 5 {
		old.record(now, telemetryKey(1), telemetrySample())
	}
	sample := telemetrySample()
	sample.semanticTTFTMs = 200
	sample.outputTokens = 0
	live.record(now, telemetryKey(1), sample)
	live.restore(old.persistentSnapshot(now), now)
	rows := live.snapshot(now).RecentModels
	require.Len(t, rows, 1)
	require.Equal(t, int64(6), rows[0].Attempts)
	require.Equal(t, 200., requireMetric(t, rows[0].SemanticTTFTMs))
	require.Equal(t, 50., requireMetric(t, rows[0].TPS))
}
