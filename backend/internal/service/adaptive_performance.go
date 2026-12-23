package service

import (
	"fmt"
	"time"
)

// Global controls are separate from per-group rollout and cost restrictions.
type AdaptiveTuning struct {
	SlowSeconds        [4]int `json:"slow_seconds"`
	MinGainPercent     int    `json:"min_gain_percent"`
	HoldMinutes        int    `json:"hold_minutes"`
	WindowMinutes      int    `json:"window_minutes"`
	ExplorationPercent int    `json:"exploration_percent"`
}

func defaultAdaptiveTuning() AdaptiveTuning {
	return AdaptiveTuning{SlowSeconds: [4]int{5, 10, 15, 30}, MinGainPercent: 30, HoldMinutes: 5, WindowMinutes: 30, ExplorationPercent: 5}
}

func (c AdaptiveSchedulerConfig) tuning() AdaptiveTuning {
	if c.Tuning == (AdaptiveTuning{}) {
		return defaultAdaptiveTuning()
	}
	return c.Tuning
}

func (p AdaptiveTuning) validate() error {
	for i, v := range p.SlowSeconds {
		if v < 1 || v > 300 || (i > 0 && p.SlowSeconds[i-1] > v) {
			return fmt.Errorf("slow_seconds must contain four ascending thresholds between 1 and 300")
		}
	}
	if p.MinGainPercent < 5 || p.MinGainPercent > 90 || p.HoldMinutes < 1 || p.HoldMinutes > 60 ||
		p.WindowMinutes < 5 || p.WindowMinutes > 120 || p.ExplorationPercent < 0 || p.ExplorationPercent > 20 {
		return fmt.Errorf("invalid scheduler tuning limits")
	}
	return nil
}

func (p AdaptiveTuning) hold() time.Duration   { return time.Duration(p.HoldMinutes) * time.Minute }
func (p AdaptiveTuning) window() time.Duration { return time.Duration(p.WindowMinutes) * time.Minute }

// A terminal-only stream, a tiny output or an implausibly short interval
// cannot establish a reliable generation rate. Never substitute a heartbeat.
func (o adaptiveSchedulerObservation) throughput() float64 {
	elapsed := o.durationMs - o.semanticTTFTMs
	if o.outcome != adaptiveSchedulerCompleted || o.semanticTTFTMs <= 0 || elapsed < 250 || o.outputTokens < 8 {
		return 0
	}
	tps := float64(o.outputTokens) * 1000 / float64(elapsed)
	if tps > 10000 {
		return 0
	}
	return tps
}

type AdaptiveCandidateTrace struct {
	AccountID int64   `json:"account_id"`
	Reason    string  `json:"reason"`
	Score     float64 `json:"score_delta,omitempty"`
	TTFT      float64 `json:"ttft_ms,omitempty"`
	TPS       float64 `json:"tps,omitempty"`
}

func (s *adaptiveSchedulerSelection) trace(id int64, reason string, score float64, e adaptiveSchedulerEvidence) {
	if len(s.decision.Candidates) >= 16 {
		return
	}
	t := AdaptiveCandidateTrace{AccountID: id, Reason: reason, Score: score, TPS: e.tps}
	if s.request.features.stream {
		t.TTFT = e.exactLatency
	}
	s.decision.Candidates = append(s.decision.Candidates, t)
}
