package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	SettingKeyAdaptiveScheduler          = "gateway_adaptive_scheduler"
	adaptiveSchedulerSettingsTTL         = 5 * time.Second
	adaptiveSchedulerSettingsErrorTTL    = time.Second
	adaptiveSchedulerSettingsReadTimeout = 2 * time.Second
	adaptiveSchedulerMaxGroupOverrides   = 128
	adaptiveSchedulerSettingsWriteTrials = 6
)

type AdaptiveSchedulerMode string

const (
	AdaptiveSchedulerOff     AdaptiveSchedulerMode = "off"
	AdaptiveSchedulerShadow  AdaptiveSchedulerMode = "shadow"
	AdaptiveSchedulerEnforce AdaptiveSchedulerMode = "enforce"
)

type AdaptiveSchedulerProfile string

const (
	AdaptiveSchedulerEconomy  AdaptiveSchedulerProfile = "economy"
	AdaptiveSchedulerBalanced AdaptiveSchedulerProfile = "balanced"
	AdaptiveSchedulerSpeed    AdaptiveSchedulerProfile = "speed"
)

type AdaptiveSchedulerPolicy struct {
	Mode                  AdaptiveSchedulerMode    `json:"mode"`
	Profile               AdaptiveSchedulerProfile `json:"profile"`
	RolloutPercent        int                      `json:"rollout_percent"`
	MaxCostPremiumPercent int                      `json:"max_cost_premium_percent"`
}

type AdaptiveSchedulerConfig struct {
	Tuning AdaptiveTuning `json:"tuning"`
	AdaptiveSchedulerPolicy
	GroupOverrides  map[string]AdaptiveSchedulerPolicy `json:"group_overrides,omitempty"`
	SupplierCircuit GatewaySupplierCircuitPolicy       `json:"supplier_circuit"`
}

type GatewaySupplierCircuitPolicy struct {
	Mode           AdaptiveSchedulerMode `json:"mode"`
	RolloutPercent int                   `json:"rollout_percent"`
}

type GatewaySupplierCircuitPolicyUpdate struct {
	Mode           *AdaptiveSchedulerMode `json:"mode"`
	RolloutPercent *int                   `json:"rollout_percent"`
}

type AdaptiveSchedulerPolicyUpdate struct {
	Tuning                *AdaptiveTuning                     `json:"tuning"`
	Mode                  *AdaptiveSchedulerMode              `json:"mode"`
	Profile               *AdaptiveSchedulerProfile           `json:"profile"`
	RolloutPercent        *int                                `json:"rollout_percent"`
	MaxCostPremiumPercent *int                                `json:"max_cost_premium_percent"`
	GroupOverrides        *map[string]AdaptiveSchedulerPolicy `json:"group_overrides"`
	SupplierCircuit       *GatewaySupplierCircuitPolicyUpdate `json:"supplier_circuit"`
}

type AdaptiveSchedulerStatus struct {
	LegacyHealthMode ChannelMonitorHealthGateMode `json:"legacy_health_mode,omitempty"`
	Policy           AdaptiveSchedulerConfig      `json:"policy"`
	Telemetry        AdaptiveSchedulerTelemetry   `json:"telemetry"`
	ConfigError      string                       `json:"config_error,omitempty"`
}

type cachedAdaptiveSchedulerConfig struct {
	legacyHealthMode ChannelMonitorHealthGateMode
	probeHealth      bool
	config           AdaptiveSchedulerConfig
	active           bool
	loadError        string
	expiresAt        time.Time
}

type gatewayAdaptiveScheduler struct {
	config           atomic.Pointer[cachedAdaptiveSchedulerConfig]
	refreshing       atomic.Bool
	statsLoaded      atomic.Bool
	statsPersisting  atomic.Bool
	statsLoading     atomic.Bool
	statsRetryReadAt atomic.Int64
	statsNextWrite   time.Time // owned by the single statsPersisting worker
	mu               sync.Mutex
	stats            adaptiveSchedulerStats
	supplier         gatewaySupplierCircuit
}

type adaptiveSchedulerSettingsStore interface {
	CompareAndSwapAdaptiveSchedulerConfig(ctx context.Context, previous *string, next string) (bool, error)
}

func defaultAdaptiveSchedulerConfig() AdaptiveSchedulerConfig {
	return AdaptiveSchedulerConfig{
		Tuning:                  defaultAdaptiveTuning(),
		AdaptiveSchedulerPolicy: AdaptiveSchedulerPolicy{Mode: AdaptiveSchedulerOff, Profile: AdaptiveSchedulerBalanced},
		SupplierCircuit:         GatewaySupplierCircuitPolicy{Mode: AdaptiveSchedulerOff},
	}
}

func (c AdaptiveSchedulerConfig) forGroup(groupID int64) AdaptiveSchedulerPolicy {
	if policy, ok := c.GroupOverrides[strconv.FormatInt(groupID, 10)]; ok {
		return policy
	}
	return c.AdaptiveSchedulerPolicy
}

func (c AdaptiveSchedulerConfig) active() bool {
	if c.Mode != AdaptiveSchedulerOff || c.SupplierCircuit.active() {
		return true
	}
	for _, override := range c.GroupOverrides {
		if override.Mode != AdaptiveSchedulerOff {
			return true
		}
	}
	return false
}

func (p GatewaySupplierCircuitPolicy) active() bool {
	return p.Mode == AdaptiveSchedulerShadow || p.Mode == AdaptiveSchedulerEnforce
}

func (p GatewaySupplierCircuitPolicy) validate() error {
	switch p.Mode {
	case AdaptiveSchedulerOff, AdaptiveSchedulerShadow, AdaptiveSchedulerEnforce:
	default:
		return fmt.Errorf("supplier_circuit.mode must be off, shadow or enforce")
	}
	if p.RolloutPercent < 0 || p.RolloutPercent > 100 {
		return fmt.Errorf("supplier_circuit.rollout_percent must be between 0 and 100")
	}
	return nil
}

func (p AdaptiveSchedulerPolicy) validate() error {
	switch p.Mode {
	case AdaptiveSchedulerOff, AdaptiveSchedulerShadow, AdaptiveSchedulerEnforce:
	default:
		return fmt.Errorf("mode must be off, shadow or enforce")
	}
	switch p.Profile {
	case AdaptiveSchedulerEconomy, AdaptiveSchedulerBalanced, AdaptiveSchedulerSpeed:
	default:
		return fmt.Errorf("profile must be economy, balanced or speed")
	}
	if p.RolloutPercent < 0 || p.RolloutPercent > 100 {
		return fmt.Errorf("rollout_percent must be between 0 and 100")
	}
	if p.MaxCostPremiumPercent < 0 || p.MaxCostPremiumPercent > 100 {
		return fmt.Errorf("max_cost_premium_percent must be between 0 and 100")
	}
	return nil
}

func (c AdaptiveSchedulerConfig) validate() error {
	if err := c.tuning().validate(); err != nil {
		return err
	}
	if err := c.AdaptiveSchedulerPolicy.validate(); err != nil {
		return err
	}
	if err := c.SupplierCircuit.validate(); err != nil {
		return err
	}
	if len(c.GroupOverrides) > adaptiveSchedulerMaxGroupOverrides {
		return fmt.Errorf("group_overrides can have at most %d entries", adaptiveSchedulerMaxGroupOverrides)
	}
	for key, policy := range c.GroupOverrides {
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != key {
			return fmt.Errorf("group_overrides keys must be positive decimal group IDs")
		}
		if err := policy.validate(); err != nil {
			return fmt.Errorf("group %d: %w", id, err)
		}
	}
	return nil
}

func decodeAdaptiveSchedulerConfig(value string) (AdaptiveSchedulerConfig, error) {
	c := defaultAdaptiveSchedulerConfig()
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "{") {
		return c, fmt.Errorf("adaptive scheduler policy must be a JSON object")
	}
	if err := json.Unmarshal([]byte(value), &c); err != nil {
		return defaultAdaptiveSchedulerConfig(), err
	}
	if err := c.validate(); err != nil {
		return defaultAdaptiveSchedulerConfig(), err
	}
	return c, nil
}

// adaptiveSchedulerConfig can run on an inference request. A single
// background reader refreshes an expired snapshot; inference never waits
// for a database or a concurrent administrator.
func (s *SettingService) adaptiveSchedulerConfig() cachedAdaptiveSchedulerConfig {
	if s == nil || s.settingRepo == nil {
		return cachedAdaptiveSchedulerConfig{config: defaultAdaptiveSchedulerConfig()}
	}
	runtime := &s.adaptiveScheduler
	cached := runtime.config.Load()
	now := time.Now()
	if cached != nil && now.Before(cached.expiresAt) {
		return *cached
	}
	if runtime.refreshing.CompareAndSwap(false, true) {
		go func() {
			defer runtime.refreshing.Store(false)
			fresh := s.readAdaptiveSchedulerConfig(context.Background())
			runtime.config.CompareAndSwap(cached, &fresh)
		}()
	}
	if cached != nil && now.Sub(cached.expiresAt) <= adaptiveSchedulerSettingsReadTimeout {
		return *cached
	}
	return cachedAdaptiveSchedulerConfig{config: defaultAdaptiveSchedulerConfig()}
}

func (s *SettingService) readAdaptiveSchedulerConfig(ctx context.Context) cachedAdaptiveSchedulerConfig {
	c := cachedAdaptiveSchedulerConfig{config: defaultAdaptiveSchedulerConfig()}
	if s == nil || s.settingRepo == nil {
		return c
	}
	readCtx, cancel := context.WithTimeout(ctx, adaptiveSchedulerSettingsReadTimeout)
	defer cancel()

	raw, err := s.settingRepo.GetValue(readCtx, SettingKeyAdaptiveScheduler)
	ttl := adaptiveSchedulerSettingsTTL
	switch {
	case err == nil:
		c.config, err = decodeAdaptiveSchedulerConfig(raw)
		if err != nil {
			c.loadError = "invalid_policy"
		}
	case errors.Is(err, ErrSettingNotFound):
		// Only installations that never saved an adaptive policy can still run
		// the standalone health draw. Even an explicit off policy supersedes it.
		if legacy, legacyErr := s.settingRepo.GetValue(readCtx, SettingKeyChannelMonitorHealthMode); legacyErr == nil {
			if mode := normalizeChannelMonitorHealthMode(legacy); mode != ChannelMonitorHealthGateOff {
				c.legacyHealthMode = mode
			}
		}
	default:
		c.loadError = "unavailable"
		ttl = adaptiveSchedulerSettingsErrorTTL
	}
	c.expiresAt = time.Now().Add(ttl)
	c.active = c.config.active()
	if c.active || c.legacyHealthMode != "" {
		c.probeHealth = s.activeProbeHealthAvailable(readCtx)
	}
	return c
}

// Called only on settings refresh/save. Inference reads the cached flag.
func (s *SettingService) activeProbeHealthAvailable(ctx context.Context) bool {
	enabled, err := s.settingRepo.GetValue(ctx, SettingKeyChannelMonitorEnabled)
	if (err != nil && !errors.Is(err, ErrSettingNotFound)) || isFalseSettingValue(enabled) {
		return false
	}
	mode, err := s.settingRepo.GetValue(ctx, SettingKeyChannelMonitorMode)
	return (err == nil || errors.Is(err, ErrSettingNotFound)) && normalizeChannelMonitorMode(mode) == ChannelMonitorModeV1
}

func (s *SettingService) GetAdaptiveSchedulerStatus(ctx context.Context) AdaptiveSchedulerStatus {
	runtime := &s.adaptiveScheduler
	previous := runtime.config.Load()
	cached := s.readAdaptiveSchedulerConfig(ctx)
	// A late database read must never replace a newer PUT's value.
	if !runtime.config.CompareAndSwap(previous, &cached) {
		if latest := runtime.config.Load(); latest != nil {
			cached = *latest
		}
	}
	policy := cached.config
	policy.GroupOverrides = maps.Clone(policy.GroupOverrides)
	return AdaptiveSchedulerStatus{
		Policy: policy, ConfigError: cached.loadError, LegacyHealthMode: cached.legacyHealthMode,
		Telemetry: runtime.telemetry(time.Now()),
	}
}

func (r *gatewayAdaptiveScheduler) telemetry(now time.Time) AdaptiveSchedulerTelemetry {
	telemetry := r.stats.snapshot(now)
	telemetry.SupplierCircuit = r.supplier.snapshot(now)
	return telemetry
}

func (s *SettingService) UpdateAdaptiveSchedulerPolicy(ctx context.Context, patch AdaptiveSchedulerPolicyUpdate) (AdaptiveSchedulerStatus, error) {
	store, ok := s.settingRepo.(adaptiveSchedulerSettingsStore)
	if !ok {
		return AdaptiveSchedulerStatus{}, infraerrors.InternalServer("ADAPTIVE_SCHEDULER_STORE", "Adaptive scheduling settings storage is unavailable")
	}
	runtime := &s.adaptiveScheduler
	runtime.mu.Lock()
	defer runtime.mu.Unlock()

	for range adaptiveSchedulerSettingsWriteTrials {
		current, err := s.settingRepo.GetValue(ctx, SettingKeyAdaptiveScheduler)
		var previous *string
		config := defaultAdaptiveSchedulerConfig()
		switch {
		case err == nil:
			previous = &current
			config, _ = decodeAdaptiveSchedulerConfig(current)
		case !errors.Is(err, ErrSettingNotFound):
			return AdaptiveSchedulerStatus{}, err
		}
		if patch.Tuning != nil {
			config.Tuning = *patch.Tuning
		}
		if patch.Mode != nil {
			config.Mode = *patch.Mode
		}
		if patch.Profile != nil {
			config.Profile = *patch.Profile
		}
		if patch.RolloutPercent != nil {
			config.RolloutPercent = *patch.RolloutPercent
		}
		if patch.MaxCostPremiumPercent != nil {
			config.MaxCostPremiumPercent = *patch.MaxCostPremiumPercent
		}
		if patch.GroupOverrides != nil {
			config.GroupOverrides = maps.Clone(*patch.GroupOverrides)
		}
		if update := patch.SupplierCircuit; update != nil {
			if update.Mode != nil {
				config.SupplierCircuit.Mode = *update.Mode
			}
			if update.RolloutPercent != nil {
				config.SupplierCircuit.RolloutPercent = *update.RolloutPercent
			}
		}
		if err := config.validate(); err != nil {
			return AdaptiveSchedulerStatus{}, infraerrors.BadRequest("INVALID_ADAPTIVE_SCHEDULER_POLICY", err.Error())
		}
		raw, err := json.Marshal(config)
		if err != nil {
			return AdaptiveSchedulerStatus{}, err
		}
		written, err := store.CompareAndSwapAdaptiveSchedulerConfig(ctx, previous, string(raw))
		if err != nil {
			return AdaptiveSchedulerStatus{}, err
		}
		if !written {
			continue
		}
		now := time.Now()
		cached := &cachedAdaptiveSchedulerConfig{config: config, active: config.active(), expiresAt: now.Add(adaptiveSchedulerSettingsTTL)}
		if cached.active {
			readCtx, cancel := context.WithTimeout(ctx, adaptiveSchedulerSettingsReadTimeout)
			cached.probeHealth = s.activeProbeHealthAvailable(readCtx)
			cancel()
		}
		runtime.config.Store(cached)
		config.GroupOverrides = maps.Clone(config.GroupOverrides)
		return AdaptiveSchedulerStatus{Policy: config, Telemetry: runtime.telemetry(now)}, nil
	}
	return AdaptiveSchedulerStatus{}, infraerrors.Conflict("ADAPTIVE_SCHEDULER_POLICY_CHANGED", "Adaptive scheduling settings changed concurrently")
}
