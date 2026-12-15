package service

import (
	"container/list"
	"sync"
	"time"
)

const (
	adaptiveSchedulerMaxSeries     = 4096
	adaptiveSchedulerMaxDecisions  = 64
	adaptiveSchedulerMaxModelViews = 50
	adaptiveSchedulerSeriesTTL     = 2 * time.Hour
	adaptiveSchedulerEWMAAlpha     = 0.20
	adaptiveSchedulerMinSamples    = 5
)

type AdaptiveSchedulerTelemetry struct {
	adaptiveSchedulerAttemptCounts
	Decisions       int64                            `json:"decisions"`
	Differences     int64                            `json:"differences"`
	Applied         int64                            `json:"applied"`
	Explorations    int64                            `json:"explorations"`
	TrackedSeries   int                              `json:"tracked_series"`
	RecentDecisions []AdaptiveSchedulerDecision      `json:"recent_decisions"`
	RecentModels    []AdaptiveSchedulerModelSnapshot `json:"recent_models"`
	SupplierCircuit GatewaySupplierCircuitTelemetry  `json:"supplier_circuit"`
}

type AdaptiveSchedulerDecision struct {
	ProbeHealthUsed   bool                      `json:"probe_health_used,omitempty"`
	RequestID         string                    `json:"request_id,omitempty"`
	At                time.Time                 `json:"at"`
	GroupID           int64                     `json:"group_id"`
	Platform          string                    `json:"platform"`
	Model             string                    `json:"model"`
	Protocol          AdaptiveSchedulerProtocol `json:"protocol"`
	Mode              AdaptiveSchedulerMode     `json:"mode"`
	Profile           AdaptiveSchedulerProfile  `json:"profile"`
	CandidateCount    int                       `json:"candidate_count"`
	BaselineAccountID int64                     `json:"baseline_account_id"`
	ProposedAccountID int64                     `json:"proposed_account_id"`
	SelectedAccountID int64                     `json:"selected_account_id"`
	Applied           bool                      `json:"applied"`
	Exploration       bool                      `json:"exploration"`
	Reason            string                    `json:"reason"`
}

type AdaptiveSchedulerModelSnapshot struct {
	AccountID int64  `json:"account_id"`
	Platform  string `json:"platform"`
	Model     string `json:"model"`
	adaptiveSchedulerAttemptCounts
	SemanticTTFTMs *float64  `json:"semantic_ttft_ms,omitempty"`
	FirstEventMs   *float64  `json:"first_event_ms,omitempty"`
	DurationMs     *float64  `json:"duration_ms,omitempty"`
	CacheReadRatio *float64  `json:"cache_read_ratio,omitempty"`
	LastSeen       time.Time `json:"last_seen"`
}

type adaptiveSchedulerAttemptCounts struct {
	Attempts   int64 `json:"attempts"`
	Completed  int64 `json:"completed"`
	Failed     int64 `json:"failed"`
	Incomplete int64 `json:"incomplete"`
	Canceled   int64 `json:"canceled"`
	Ignored    int64 `json:"ignored"`
}

type adaptiveSchedulerOutcome uint8

const (
	adaptiveSchedulerIgnored adaptiveSchedulerOutcome = iota
	adaptiveSchedulerCompleted
	adaptiveSchedulerFailed
	adaptiveSchedulerIncomplete
	adaptiveSchedulerCanceled
)

type adaptiveSchedulerObservation struct {
	outcome           adaptiveSchedulerOutcome
	semanticTTFTMs    int64
	firstEventMs      int64
	durationMs        int64
	cacheReadRatio    float64
	cacheReadObserved bool
}

type adaptiveSchedulerStatsKey struct {
	accountID int64
	platform  string
	model     string
	features  adaptiveSchedulerFeatures
}

type adaptiveSchedulerSeries struct {
	key        adaptiveSchedulerStatsKey
	lastSeen   time.Time
	counts     adaptiveSchedulerAttemptCounts
	bad        adaptiveSchedulerEWMA
	semantic   adaptiveSchedulerEWMA
	firstEvent adaptiveSchedulerEWMA
	duration   adaptiveSchedulerEWMA
	cacheRead  adaptiveSchedulerEWMA
}

type adaptiveSchedulerEWMA struct {
	value   float64
	samples int
}

func (e *adaptiveSchedulerEWMA) add(value float64) {
	if e.samples == 0 {
		e.value = value
	} else {
		e.value += adaptiveSchedulerEWMAAlpha * (value - e.value)
	}
	if e.samples < adaptiveSchedulerMinSamples {
		e.samples++
	}
}

func (e adaptiveSchedulerEWMA) ptr() *float64 {
	if e.samples == 0 {
		return nil
	}
	return &e.value
}

type adaptiveSchedulerStats struct {
	mu        sync.Mutex
	series    map[adaptiveSchedulerStatsKey]*list.Element
	lru       list.List
	counts    adaptiveSchedulerAttemptCounts
	decisions [adaptiveSchedulerMaxDecisions]AdaptiveSchedulerDecision
	nDecision int64
	nDiff     int64
	nApplied  int64
	nExplore  int64
}

func (c *adaptiveSchedulerAttemptCounts) add(outcome adaptiveSchedulerOutcome) {
	c.Attempts++
	switch outcome {
	case adaptiveSchedulerCompleted:
		c.Completed++
	case adaptiveSchedulerFailed:
		c.Failed++
	case adaptiveSchedulerIncomplete:
		c.Incomplete++
	case adaptiveSchedulerCanceled:
		c.Canceled++
	default:
		c.Ignored++
	}
}

func (s *adaptiveSchedulerStats) record(now time.Time, key adaptiveSchedulerStatsKey, sample adaptiveSchedulerObservation) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.counts.add(sample.outcome)
	if key.accountID <= 0 || key.model == "" {
		return
	}

	s.pruneExpired(now)
	s.recordSeries(now, key, sample)
	if key.features.protocol != "" {
		broad := key.features.broader()
		if broad != key.features {
			key.features = broad
			s.recordSeries(now, key, sample)
		}
		key.features = adaptiveSchedulerFeatures{}
		s.recordSeries(now, key, sample)
	}
}

func (s *adaptiveSchedulerStats) recordSeries(now time.Time, key adaptiveSchedulerStatsKey, sample adaptiveSchedulerObservation) {
	if s.series == nil {
		s.series = make(map[adaptiveSchedulerStatsKey]*list.Element)
	}

	element := s.series[key]
	var series *adaptiveSchedulerSeries
	if element == nil {
		if len(s.series) >= adaptiveSchedulerMaxSeries {
			s.drop(s.lru.Back())
		}
		series = &adaptiveSchedulerSeries{key: key}
		s.series[key] = s.lru.PushFront(series)
	} else {
		var ok bool
		series, ok = element.Value.(*adaptiveSchedulerSeries)
		if !ok {
			return
		}
		s.lru.MoveToFront(element)
	}
	series.lastSeen = now
	series.counts.add(sample.outcome)

	switch sample.outcome {
	case adaptiveSchedulerFailed, adaptiveSchedulerIncomplete:
		series.bad.add(1)
	case adaptiveSchedulerCompleted:
		series.bad.add(0)
		if sample.semanticTTFTMs > 0 {
			series.semantic.add(float64(sample.semanticTTFTMs))
		}
		if sample.firstEventMs > 0 {
			series.firstEvent.add(float64(sample.firstEventMs))
		}
		if sample.durationMs > 0 {
			series.duration.add(float64(sample.durationMs))
		}
		if sample.cacheReadObserved {
			series.cacheRead.add(sample.cacheReadRatio)
		}
	}
}

func (s *adaptiveSchedulerStats) drop(element *list.Element) {
	if series, ok := element.Value.(*adaptiveSchedulerSeries); ok {
		delete(s.series, series.key)
	}
	s.lru.Remove(element)
}

func (s *adaptiveSchedulerStats) pruneExpired(now time.Time) {
	for s.lru.Len() > 0 {
		oldest := s.lru.Back()
		if series, ok := oldest.Value.(*adaptiveSchedulerSeries); ok && now.Sub(series.lastSeen) <= adaptiveSchedulerSeriesTTL {
			break
		}
		s.drop(oldest)
	}
}

type adaptiveSchedulerEvidence struct {
	reliability   adaptiveSchedulerEWMA
	previousTries int64
	exactLatency  float64
	broadLatency  float64
}

func (s *adaptiveSchedulerStats) evidenceLocked(key adaptiveSchedulerStatsKey) adaptiveSchedulerEvidence {
	var evidence adaptiveSchedulerEvidence
	for _, features := range []adaptiveSchedulerFeatures{key.features, key.features.broader(), {}} {
		key.features = features
		element := s.series[key]
		if element == nil {
			continue
		}
		series, ok := element.Value.(*adaptiveSchedulerSeries)
		if !ok {
			continue
		}
		if features.protocol == "" {
			evidence.previousTries = series.counts.Attempts
		}
		// Keep partial evidence until a sufficiently sampled broader series
		// replaces it. It can veto a cold promotion but cannot qualify for ranking.
		if evidence.reliability.samples < adaptiveSchedulerMinSamples && series.bad.samples > evidence.reliability.samples {
			evidence.reliability = series.bad
		}
		// The model aggregate may combine different protocols, streaming modes
		// or warm and cold sessions. Keep its latency out of the ranking.
		if features.protocol == "" {
			continue
		}
		metric := series.duration
		if features.stream {
			metric = series.semantic
		}
		if metric.samples >= adaptiveSchedulerMinSamples && metric.value > 0 {
			if features.exact {
				evidence.exactLatency = metric.value
			} else {
				evidence.broadLatency = metric.value
			}
		}
	}
	return evidence
}

func (s *adaptiveSchedulerStats) recordDecision(d AdaptiveSchedulerDecision) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.decisions[s.nDecision%adaptiveSchedulerMaxDecisions] = d
	s.nDecision++
	if d.ProposedAccountID > 0 && d.ProposedAccountID != d.SelectedAccountID {
		s.nDiff++
	}
	if d.Applied {
		s.nApplied++
		if d.Exploration {
			s.nExplore++
		}
	}
}

func (s *adaptiveSchedulerStats) snapshot(now time.Time) AdaptiveSchedulerTelemetry {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneExpired(now)
	result := AdaptiveSchedulerTelemetry{
		adaptiveSchedulerAttemptCounts: s.counts,
		Decisions:                      s.nDecision, Differences: s.nDiff, Applied: s.nApplied,
		Explorations: s.nExplore, TrackedSeries: len(s.series),
		RecentDecisions: make([]AdaptiveSchedulerDecision, 0, min(s.nDecision, adaptiveSchedulerMaxDecisions)),
		RecentModels:    make([]AdaptiveSchedulerModelSnapshot, 0, adaptiveSchedulerMaxModelViews),
	}
	for index := s.nDecision - 1; index >= 0 && len(result.RecentDecisions) < adaptiveSchedulerMaxDecisions; index-- {
		result.RecentDecisions = append(result.RecentDecisions, s.decisions[index%adaptiveSchedulerMaxDecisions])
	}
	for element := s.lru.Front(); element != nil && len(result.RecentModels) < adaptiveSchedulerMaxModelViews; element = element.Next() {
		series, ok := element.Value.(*adaptiveSchedulerSeries)
		if !ok || series.key.features.protocol != "" {
			continue
		}
		result.RecentModels = append(result.RecentModels, AdaptiveSchedulerModelSnapshot{
			AccountID: series.key.accountID, Platform: series.key.platform, Model: series.key.model,
			adaptiveSchedulerAttemptCounts: series.counts,
			SemanticTTFTMs:                 series.semantic.ptr(), FirstEventMs: series.firstEvent.ptr(),
			DurationMs: series.duration.ptr(), CacheReadRatio: series.cacheRead.ptr(),
			LastSeen: series.lastSeen,
		})
	}
	return result
}
