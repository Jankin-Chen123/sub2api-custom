package service

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	SettingKeyAdaptiveSchedulerTelemetry = "gateway_adaptive_scheduler_telemetry"
	adaptiveSchedulerPersistInterval     = time.Minute
	adaptiveSchedulerPersistMaxBytes     = 2 << 20
)

// Keep the original JSON names for existing snapshots. Older EWMA objects
// were empty, so their counts remain zero until real samples arrive.
type adaptivePersistedFeatures struct {
	RouteOnly bool                      `json:",omitempty"`
	Protocol  AdaptiveSchedulerProtocol `json:",omitempty"`
	Stream    bool                      `json:",omitempty"`
	Warm      bool                      `json:",omitempty"`
	Exact     bool                      `json:",omitempty"`
	Size      uint8                     `json:",omitempty"`
	Effort    string                    `json:",omitempty"`
	Tier      string                    `json:",omitempty"`
}

type adaptivePersistedEWMA struct {
	Value   float64 `json:"v,omitempty"`
	Samples int     `json:"n"`
}

func persistMetric(e adaptiveSchedulerEWMA) adaptivePersistedEWMA {
	return adaptivePersistedEWMA{e.value, e.samples}
}

func (e adaptivePersistedEWMA) metric() adaptiveSchedulerEWMA {
	if e.Samples <= 0 || e.Samples > adaptiveSchedulerMinSamples || e.Value < 0 {
		return adaptiveSchedulerEWMA{}
	}
	return adaptiveSchedulerEWMA{value: e.Value, samples: e.Samples}
}

type adaptivePersistedCounts struct {
	Attempts   int64 `json:"attempts,omitempty"`
	Completed  int64 `json:"completed,omitempty"`
	Failed     int64 `json:"failed,omitempty"`
	Incomplete int64 `json:"incomplete,omitempty"`
	Canceled   int64 `json:"canceled,omitempty"`
	Ignored    int64 `json:"ignored,omitempty"`
}

type adaptivePersistedSeries struct {
	GroupID    int64 `json:",omitempty"`
	AccountID  int64
	Platform   string
	Model      string
	Features   adaptivePersistedFeatures `json:",omitzero"`
	LastSeen   time.Time
	Counts     adaptivePersistedCounts
	Bad        adaptivePersistedEWMA `json:",omitzero"`
	Semantic   adaptivePersistedEWMA `json:",omitzero"`
	FirstEvent adaptivePersistedEWMA `json:",omitzero"`
	Duration   adaptivePersistedEWMA `json:",omitzero"`
	CacheRead  adaptivePersistedEWMA `json:",omitzero"`
	TPS        adaptivePersistedEWMA `json:",omitzero"`
	// Older snapshots had timestamps but no usable metrics for these fields.
	TPSAtNS     int64 `json:"t,omitempty"`
	LatencyAtNS int64 `json:"l,omitempty"`
}

type adaptivePersistedStats struct {
	SavedAt time.Time
	Counts  adaptiveSchedulerAttemptCounts
	Series  []adaptivePersistedSeries `json:",omitempty"`
}

func persistSampleTime(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func restoredSampleTime(ns int64) time.Time {
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns).UTC()
}

func persistFeatures(f adaptiveSchedulerFeatures) adaptivePersistedFeatures {
	return adaptivePersistedFeatures{f.routeOnly, f.protocol, f.stream, f.warm, f.exact, f.size, f.effort, f.tier}
}

func (f adaptivePersistedFeatures) features() adaptiveSchedulerFeatures {
	return adaptiveSchedulerFeatures{f.RouteOnly, f.Protocol, f.Stream, f.Warm, f.Exact, f.Size, f.Effort, f.Tier}
}

func (s *adaptiveSchedulerStats) persistentSnapshot(now time.Time) adaptivePersistedStats {
	// Allocate outside the critical section. Request accounting also uses this lock.
	s.mu.RLock()
	size := min(len(s.series)+8, adaptiveSchedulerMaxSeries)
	s.mu.RUnlock()
	out := adaptivePersistedStats{SavedAt: now, Series: make([]adaptivePersistedSeries, 0, size)}
	s.mu.RLock()
	defer s.mu.RUnlock()
	// Clear under the same lock as the copy. Later updates set dirty again.
	s.dirty.Store(false)
	out.Counts = s.counts
	for element := s.lru.Front(); element != nil; element = element.Next() {
		row, ok := element.Value.(*adaptiveSchedulerSeries)
		if !ok || row == nil || now.Sub(row.lastSeen) > adaptiveSchedulerSeriesTTL {
			continue
		}
		out.Series = append(out.Series, adaptivePersistedSeries{
			GroupID: row.key.groupID, AccountID: row.key.accountID, Platform: row.key.platform, Model: row.key.model,
			Features: persistFeatures(row.key.features), LastSeen: row.lastSeen, Counts: adaptivePersistedCounts(row.counts),
			Bad: persistMetric(row.bad), Semantic: persistMetric(row.semantic), FirstEvent: persistMetric(row.firstEvent),
			Duration: persistMetric(row.duration), CacheRead: persistMetric(row.cacheRead), TPS: persistMetric(row.tps),
			TPSAtNS: persistSampleTime(row.lastTPS), LatencyAtNS: persistSampleTime(row.lastLatency),
		})
	}
	return out
}

// Encode most-recent-first in bounded batches. Only the boundary batch needs
// a smaller retry. Never marshal the whole snapshot repeatedly to find a fit.
func (snap adaptivePersistedStats) encode() (string, error) {
	rows := snap.Series
	snap.Series = nil
	header, err := json.Marshal(snap)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.Grow(min(adaptiveSchedulerPersistMaxBytes, len(header)+len(rows)*400+16))
	// Series is omitted in the header. Reopen the object to stream its array.
	_, _ = out.Write(header[:len(header)-1])
	_, _ = out.WriteString(`,"Series":[`)
	batch := 64
	for i := 0; i < len(rows); {
		n := min(batch, len(rows)-i)
		data, err := json.Marshal(rows[i : i+n])
		if err != nil {
			return "", err
		}
		// Strip both array delimiters and reserve two bytes for the final ]}.
		if out.Len()+len(data)+1 > adaptiveSchedulerPersistMaxBytes {
			if n == 1 {
				break
			}
			batch = n / 2
			continue
		}
		if i != 0 {
			_ = out.WriteByte(',')
		}
		_, _ = out.Write(data[1 : len(data)-1])
		i += n
	}
	_, _ = out.WriteString("]}")
	return out.String(), nil
}

func (c *adaptiveSchedulerAttemptCounts) merge(old adaptiveSchedulerAttemptCounts) {
	c.Attempts += old.Attempts
	c.Completed += old.Completed
	c.Failed += old.Failed
	c.Incomplete += old.Incomplete
	c.Canceled += old.Canceled
	c.Ignored += old.Ignored
}

// A request can finish before the asynchronous read. Keep live observations
// ahead of restored rows in the LRU and never replace a newer measurement.
func (s *adaptiveSchedulerStats) restore(snap adaptivePersistedStats, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts.merge(snap.Counts)
	if s.series == nil {
		s.series = make(map[adaptiveSchedulerStatsKey]*list.Element, min(len(snap.Series), adaptiveSchedulerMaxSeries))
	}
	for _, item := range snap.Series {
		if item.AccountID <= 0 || item.Model == "" || now.Sub(item.LastSeen) > adaptiveSchedulerSeriesTTL {
			continue
		}
		key := adaptiveSchedulerStatsKey{item.GroupID, item.AccountID, item.Platform, item.Model, item.Features.features()}
		if existing := s.series[key]; existing != nil {
			live, ok := existing.Value.(*adaptiveSchedulerSeries)
			if !ok || live == nil {
				continue
			}
			live.counts.merge(adaptiveSchedulerAttemptCounts(item.Counts))
			if live.bad.samples == 0 {
				live.bad = item.Bad.metric()
			}
			if live.semantic.samples == 0 {
				live.semantic = item.Semantic.metric()
			}
			if live.firstEvent.samples == 0 {
				live.firstEvent = item.FirstEvent.metric()
			}
			if live.duration.samples == 0 {
				live.duration = item.Duration.metric()
			}
			if live.cacheRead.samples == 0 {
				live.cacheRead = item.CacheRead.metric()
			}
			if live.tps.samples == 0 {
				live.tps = item.TPS.metric()
				live.lastTPS = restoredSampleTime(item.TPSAtNS)
			}
			if live.lastLatency.IsZero() {
				live.lastLatency = restoredSampleTime(item.LatencyAtNS)
			}
			continue
		}
		if len(s.series) >= adaptiveSchedulerMaxSeries {
			continue
		}
		series := &adaptiveSchedulerSeries{
			key: key, lastSeen: item.LastSeen, counts: adaptiveSchedulerAttemptCounts(item.Counts),
			bad: item.Bad.metric(), semantic: item.Semantic.metric(), firstEvent: item.FirstEvent.metric(),
			duration: item.Duration.metric(), cacheRead: item.CacheRead.metric(), tps: item.TPS.metric(),
			lastTPS: restoredSampleTime(item.TPSAtNS), lastLatency: restoredSampleTime(item.LatencyAtNS),
		}
		s.series[key] = s.lru.PushBack(series)
	}
}

func (s *SettingService) ensureAdaptiveSchedulerStatsLoaded() {
	if s == nil || s.settingRepo == nil {
		return
	}
	runtime := &s.adaptiveScheduler
	if runtime.statsLoaded.Load() || !runtime.statsLoading.CompareAndSwap(false, true) {
		return
	}
	if runtime.statsLoaded.Load() || time.Now().UnixNano() < runtime.statsRetryReadAt.Load() {
		runtime.statsLoading.Store(false)
		return
	}
	go func() {
		defer runtime.statsLoading.Store(false)
		defer func() {
			_ = recover()
			if !runtime.statsLoaded.Load() {
				runtime.statsRetryReadAt.Store(time.Now().Add(adaptiveSchedulerPersistInterval).UnixNano())
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), adaptiveSchedulerSettingsReadTimeout)
		defer cancel()
		raw, err := s.settingRepo.GetValue(ctx, SettingKeyAdaptiveSchedulerTelemetry)
		if err != nil && !errors.Is(err, ErrSettingNotFound) {
			return
		}
		var snap adaptivePersistedStats
		if err == nil && len(raw) <= adaptiveSchedulerPersistMaxBytes && json.Unmarshal([]byte(raw), &snap) == nil {
			runtime.stats.restore(snap, time.Now())
		}
		runtime.statsLoaded.Store(true)
		s.persistAdaptiveSchedulerStats()
	}()
}

func (s *SettingService) persistAdaptiveSchedulerStats() {
	if s == nil || s.settingRepo == nil {
		return
	}
	runtime := &s.adaptiveScheduler
	if !runtime.statsLoaded.Load() || runtime.statsPersisting.Load() || !runtime.stats.dirty.Load() || !runtime.statsPersisting.CompareAndSwap(false, true) {
		return
	}
	// A single delayed write covers the last requests in a burst even if traffic stops.
	if delay := time.Until(runtime.statsNextWrite); delay > 0 {
		time.AfterFunc(delay, s.flushAdaptiveSchedulerStats)
	} else {
		go s.flushAdaptiveSchedulerStats()
	}
}

func (s *SettingService) flushAdaptiveSchedulerStats() {
	runtime := &s.adaptiveScheduler
	defer func() {
		_ = recover()
		runtime.statsNextWrite = time.Now().Add(adaptiveSchedulerPersistInterval)
		runtime.statsPersisting.Store(false)
		// A write that raced with the snapshot must not get lost.
		s.persistAdaptiveSchedulerStats()
	}()
	if !runtime.stats.dirty.Load() {
		return
	}
	raw, err := runtime.stats.persistentSnapshot(time.Now()).encode()
	if err != nil {
		runtime.stats.dirty.Store(true)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), adaptiveSchedulerSettingsReadTimeout)
	defer cancel()
	if err := s.settingRepo.Set(ctx, SettingKeyAdaptiveSchedulerTelemetry, raw); err != nil {
		runtime.stats.dirty.Store(true)
	}
}
