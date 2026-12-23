package service

import (
	"container/list"
	"context"
	"encoding/json"
	"time"
)

const (
	SettingKeyAdaptiveSchedulerTelemetry = "gateway_adaptive_scheduler_telemetry"
	adaptiveSchedulerPersistInterval     = 30 * time.Second
	adaptiveSchedulerPersistMaxBytes     = 2 << 20
)

type adaptivePersistedFeatures struct {
	RouteOnly bool
	Protocol  AdaptiveSchedulerProtocol
	Stream    bool
	Warm      bool
	Exact     bool
	Size      uint8
	Effort    string
	Tier      string
}
type adaptivePersistedSeries struct {
	GroupID     int64
	AccountID   int64
	Platform    string
	Model       string
	Features    adaptivePersistedFeatures
	LastSeen    time.Time
	Counts      adaptiveSchedulerAttemptCounts
	Bad         adaptiveSchedulerEWMA
	Semantic    adaptiveSchedulerEWMA
	FirstEvent  adaptiveSchedulerEWMA
	Duration    adaptiveSchedulerEWMA
	CacheRead   adaptiveSchedulerEWMA
	TPS         adaptiveSchedulerEWMA
	LastTPS     time.Time
	LastLatency time.Time
}
type adaptivePersistedStats struct {
	SavedAt   time.Time
	Counts    adaptiveSchedulerAttemptCounts
	Decisions []AdaptiveSchedulerDecision
	Series    []adaptivePersistedSeries
}

func persistFeatures(f adaptiveSchedulerFeatures) adaptivePersistedFeatures {
	return adaptivePersistedFeatures{f.routeOnly, f.protocol, f.stream, f.warm, f.exact, f.size, f.effort, f.tier}
}
func (f adaptivePersistedFeatures) features() adaptiveSchedulerFeatures {
	return adaptiveSchedulerFeatures{f.RouteOnly, f.Protocol, f.Stream, f.Warm, f.Exact, f.Size, f.Effort, f.Tier}
}

func (s *adaptiveSchedulerStats) persistentSnapshot(now time.Time) adaptivePersistedStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := adaptivePersistedStats{SavedAt: now, Counts: s.counts, Decisions: make([]AdaptiveSchedulerDecision, 0, adaptiveSchedulerMaxDecisions)}
	start := s.nDecision - int64(adaptiveSchedulerMaxDecisions)
	if start < 0 {
		start = 0
	}
	for i := start; i < s.nDecision; i++ {
		out.Decisions = append(out.Decisions, s.decisions[i%adaptiveSchedulerMaxDecisions])
	}
	for element := s.lru.Front(); element != nil; element = element.Next() {
		series, ok := element.Value.(*adaptiveSchedulerSeries)
		if !ok || now.Sub(series.lastSeen) > adaptiveSchedulerSeriesTTL {
			continue
		}
		out.Series = append(out.Series, adaptivePersistedSeries{series.key.groupID, series.key.accountID, series.key.platform, series.key.model, persistFeatures(series.key.features), series.lastSeen, series.counts, series.bad, series.semantic, series.firstEvent, series.duration, series.cacheRead, series.tps, series.lastTPS, series.lastLatency})
	}
	return out
}

func (s *SettingService) ensureAdaptiveSchedulerStatsLoaded() {
	if s == nil || s.settingRepo == nil {
		return
	}
	runtime := &s.adaptiveScheduler
	if !runtime.statsLoaded.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer func() { _ = recover() }()
		ctx, cancel := context.WithTimeout(context.Background(), adaptiveSchedulerSettingsReadTimeout)
		defer cancel()
		raw, err := s.settingRepo.GetValue(ctx, SettingKeyAdaptiveSchedulerTelemetry)
		if err != nil || len(raw) > adaptiveSchedulerPersistMaxBytes {
			return
		}
		var snap adaptivePersistedStats
		if json.Unmarshal([]byte(raw), &snap) != nil {
			return
		}
		now := time.Now()
		runtime.stats.mu.Lock()
		defer runtime.stats.mu.Unlock()
		if runtime.stats.nDecision != 0 || len(runtime.stats.series) != 0 {
			return
		}
		runtime.stats.counts = snap.Counts
		for _, d := range snap.Decisions {
			runtime.stats.decisions[runtime.stats.nDecision%adaptiveSchedulerMaxDecisions] = d
			runtime.stats.nDecision++
		}
		for _, item := range snap.Series {
			if item.AccountID <= 0 || item.Model == "" || now.Sub(item.LastSeen) > adaptiveSchedulerSeriesTTL {
				continue
			}
			if runtime.stats.series == nil {
				runtime.stats.series = make(map[adaptiveSchedulerStatsKey]*list.Element)
			}
			key := adaptiveSchedulerStatsKey{item.GroupID, item.AccountID, item.Platform, item.Model, item.Features.features()}
			if len(runtime.stats.series) >= adaptiveSchedulerMaxSeries {
				break
			}
			series := &adaptiveSchedulerSeries{
				key: key, lastSeen: item.LastSeen, counts: item.Counts,
				bad: item.Bad, semantic: item.Semantic, firstEvent: item.FirstEvent,
				duration: item.Duration, cacheRead: item.CacheRead, tps: item.TPS,
				lastTPS: item.LastTPS, lastLatency: item.LastLatency,
			}
			runtime.stats.series[key] = runtime.stats.lru.PushBack(series)
		}
	}()
}

func (s *SettingService) persistAdaptiveSchedulerStats() {
	if s == nil || s.settingRepo == nil {
		return
	}
	runtime := &s.adaptiveScheduler
	now := time.Now()
	last := time.Unix(0, runtime.statsPersistedAt.Load())
	if now.Sub(last) < adaptiveSchedulerPersistInterval || !runtime.statsPersisting.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer runtime.statsPersisting.Store(false)
		defer func() { _ = recover() }()
		snap := runtime.stats.persistentSnapshot(time.Now())
		raw, err := json.Marshal(snap)
		if err != nil || len(raw) > adaptiveSchedulerPersistMaxBytes {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), adaptiveSchedulerSettingsReadTimeout)
		defer cancel()
		if err := s.settingRepo.Set(ctx, SettingKeyAdaptiveSchedulerTelemetry, string(raw)); err == nil {
			runtime.statsPersistedAt.Store(time.Now().UnixNano())
		}
	}()
}
