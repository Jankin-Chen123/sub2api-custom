//go:build unit

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const supplierCircuitTestModel = "gpt-5.4"

func supplierCircuitTestAccount(id int64, key, endpoint string, rate float64) Account {
	return Account{
		ID: id, Type: AccountTypeAPIKey, Platform: PlatformOpenAI,
		Status: StatusActive, Schedulable: true, Priority: int(id), Concurrency: 2, RateMultiplier: &rate,
		Credentials: map[string]any{"api_key": key, "base_url": endpoint},
		GroupIDs:    []int64{10},
	}
}

func seedSupplierCircuit(c *gatewaySupplierCircuit, target gatewaySupplierTarget, now time.Time) {
	c.observe(now, now, target, 1, gatewaySupplierFailure, false)
	c.observe(now, now, target, 2, gatewaySupplierFailure, false)
	target.credential++
	target.accountID++
	c.observe(now, now, target, 3, gatewaySupplierFailure, false)
}

func TestGatewaySupplierCircuitRequiresIndependentAccountsAndRequests(t *testing.T) {
	now := time.Unix(100, 0)
	circuit := &gatewaySupplierCircuit{}
	first := supplierCircuitTestAccount(1, "shared", "https://same.test/v1", 1)
	duplicate := supplierCircuitTestAccount(2, "shared", "https://same.test/v1", 1)
	second := supplierCircuitTestAccount(3, "different", "https://same.test/v1", 1)
	target := gatewaySupplierAccountTarget(10, AdaptiveSchedulerResponses, &first, supplierCircuitTestModel)
	duplicateTarget := gatewaySupplierAccountTarget(10, AdaptiveSchedulerResponses, &duplicate, supplierCircuitTestModel)
	secondTarget := gatewaySupplierAccountTarget(10, AdaptiveSchedulerResponses, &second, supplierCircuitTestModel)
	require.Equal(t, target.credential, duplicateTarget.credential)
	require.Equal(t, target.route, secondTarget.route)
	require.NotEqual(t, target.credential, secondTarget.credential)

	for range 5 {
		circuit.observe(now, now, target, 1, gatewaySupplierFailure, false)
		circuit.observe(now, now, duplicateTarget, 1, gatewaySupplierFailure, false)
		circuit.observe(now, now, secondTarget, 1, gatewaySupplierFailure, false)
	}
	require.Equal(t, gatewaySupplierClosed, circuit.phase(now, target.route), "one request cannot open a circuit even after failover")

	circuit.observe(now, now, target, 2, gatewaySupplierSuccess, false)
	now = now.Add(time.Second)
	circuit.observe(now, now, target, 3, gatewaySupplierFailure, false)
	circuit.observe(now, now, duplicateTarget, 4, gatewaySupplierFailure, false)
	circuit.observe(now, now, target, 5, gatewaySupplierFailure, false)
	require.Equal(t, gatewaySupplierClosed, circuit.phase(now, target.route), "duplicate account rows do not count as distinct credentials")

	circuit.observe(now, now, secondTarget, 6, gatewaySupplierFailure, false)
	require.Equal(t, gatewaySupplierOpen, circuit.phase(now, target.route))
	require.EqualValues(t, 1, circuit.snapshot(now).Opened)
	for _, other := range []gatewaySupplierTarget{
		gatewaySupplierAccountTarget(11, AdaptiveSchedulerResponses, &first, supplierCircuitTestModel),
		gatewaySupplierAccountTarget(10, AdaptiveSchedulerResponses, &first, "gpt-other"),
	} {
		require.NotEqual(t, target.route, other.route)
		require.Equal(t, gatewaySupplierClosed, circuit.phase(now, other.route))
	}
}

func TestGatewaySupplierCircuitOneHalfOpenLeaseAndLateGeneration(t *testing.T) {
	now := time.Unix(100, 0)
	account := supplierCircuitTestAccount(1, "one", "https://same.test/v1", 1)
	target := gatewaySupplierAccountTarget(10, AdaptiveSchedulerResponses, &account, supplierCircuitTestModel)
	circuit := &gatewaySupplierCircuit{}
	seedSupplierCircuit(circuit, target, now)
	now = now.Add(gatewaySupplierMinCooldown)
	require.Equal(t, gatewaySupplierReady, circuit.phase(now, target.route))

	const concurrentRequests = 24
	start := make(chan struct{})
	leases := make(chan *gatewaySupplierProbe, concurrentRequests)
	for range concurrentRequests {
		go func() {
			<-start
			leases <- circuit.reserve(now, target.route)
		}()
	}
	close(start)
	var owned []*gatewaySupplierProbe
	for range concurrentRequests {
		if probe := <-leases; probe != nil {
			owned = append(owned, probe)
		}
	}
	require.Len(t, owned, 1)
	old := owned[0]

	now = now.Add(gatewaySupplierRouteTTL + time.Second)
	require.Equal(t, 1, circuit.snapshot(now).TrackedRoutes)
	require.Equal(t, gatewaySupplierProbing, circuit.phase(now, target.route))
	require.Nil(t, circuit.reserve(now, target.route), "waiting for dispatch does not expire an active request's ownership")
	require.True(t, circuit.start(old))
	circuit.abandon(now, old)
	require.Nil(t, circuit.reserve(now.Add(gatewaySupplierNeutralDelay), target.route), "a canceled stream is still draining")
	circuit.complete(now, old, gatewaySupplierNeutral, true)
	now = now.Add(gatewaySupplierNeutralDelay)

	probe := circuit.reserve(now, target.route)
	require.NotNil(t, probe)
	require.True(t, circuit.start(probe))
	circuit.complete(now, old, gatewaySupplierSuccess, true)
	require.Equal(t, gatewaySupplierProbing, circuit.phase(now, target.route))
	require.Zero(t, circuit.snapshot(now).Recovered)

	circuit.complete(now, probe, gatewaySupplierFailure, true)
	require.Equal(t, gatewaySupplierOpen, circuit.phase(now.Add(gatewaySupplierMinCooldown), target.route))
	now = now.Add(2 * gatewaySupplierMinCooldown)
	probe = circuit.reserve(now, target.route)
	require.NotNil(t, probe)
	require.True(t, circuit.start(probe))
	circuit.complete(now, probe, gatewaySupplierSuccess, true)
	require.Equal(t, gatewaySupplierClosed, circuit.phase(now, target.route))
	telemetry := circuit.snapshot(now)
	require.EqualValues(t, 3, telemetry.HalfOpenAttempts)
	require.EqualValues(t, 1, telemetry.Recovered)
}

func TestGatewaySupplierCircuitBoundsAndShadowRecovery(t *testing.T) {
	now := time.Unix(100, 0)
	circuit := &gatewaySupplierCircuit{}
	account := supplierCircuitTestAccount(1, "one", "https://same.test/v1", 1)
	for i := range gatewaySupplierMaxRoutes + 1 {
		target := gatewaySupplierAccountTarget(10, AdaptiveSchedulerResponses, &account, "model-"+strconv.Itoa(i))
		circuit.observe(now, now, target, 1, gatewaySupplierFailure, true)
	}
	require.Equal(t, gatewaySupplierMaxRoutes, circuit.snapshot(now).TrackedRoutes)
	require.Zero(t, circuit.snapshot(now.Add(gatewaySupplierRouteTTL)).TrackedRoutes)

	now = now.Add(gatewaySupplierRouteTTL)
	target := gatewaySupplierAccountTarget(10, AdaptiveSchedulerResponses, &account, supplierCircuitTestModel)
	seedSupplierCircuit(circuit, target, now)
	now = now.Add(gatewaySupplierMinCooldown)
	circuit.observe(now, now, target, 4, gatewaySupplierSuccess, true)
	snapshot := circuit.snapshot(now)
	require.Equal(t, gatewaySupplierClosed, circuit.phase(now, target.route))
	require.EqualValues(t, 1, snapshot.Recovered)
	require.Zero(t, snapshot.HalfOpenAttempts)
}

func supplierCircuitSettings(mode AdaptiveSchedulerMode, rollout int) *SettingService {
	settings := &SettingService{settingRepo: &adaptivePolicyTestRepo{}}
	cfg := defaultAdaptiveSchedulerConfig()
	cfg.SupplierCircuit = GatewaySupplierCircuitPolicy{Mode: mode, RolloutPercent: rollout}
	settings.adaptiveScheduler.config.Store(&cachedAdaptiveSchedulerConfig{
		config: cfg, active: cfg.active(), expiresAt: time.Now().Add(time.Hour),
	})
	return settings
}

func TestGatewaySupplierCircuitOpenAIScheduling(t *testing.T) {
	for _, tc := range []struct {
		name, advanced string
		mode           AdaptiveSchedulerMode
		rollout        int
		secondRate     float64
		sticky         bool
		guardian       bool
		expected       int64
		wouldAvoid     int64
		avoided        int64
	}{
		{name: "legacy", advanced: "false", mode: AdaptiveSchedulerEnforce, rollout: 100, secondRate: 1, expected: 2, wouldAvoid: 1, avoided: 1},
		{name: "advanced", advanced: "true", mode: AdaptiveSchedulerEnforce, rollout: 100, secondRate: 1, expected: 2, wouldAvoid: 1, avoided: 1},
		{name: "shadow", advanced: "true", mode: AdaptiveSchedulerShadow, rollout: 100, secondRate: 1, expected: 1, wouldAvoid: 1},
		{name: "outside_rollout", advanced: "true", mode: AdaptiveSchedulerEnforce, rollout: 0, secondRate: 1, expected: 1, wouldAvoid: 1},
		{name: "only_higher_cost", advanced: "true", mode: AdaptiveSchedulerEnforce, rollout: 100, secondRate: 1.2, expected: 1},
		{name: "sticky", advanced: "true", mode: AdaptiveSchedulerEnforce, rollout: 100, secondRate: 1, expected: 1, sticky: true},
		{name: "off", advanced: "true", mode: AdaptiveSchedulerOff, rollout: 100, secondRate: 1, expected: 1},
		{name: "shadow_guardian_fallback", advanced: "false", mode: AdaptiveSchedulerShadow, rollout: 100, secondRate: 1, expected: 2, guardian: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetOpenAIAdvancedSchedulerSettingCacheForTest()
			t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
			settings := supplierCircuitSettings(tc.mode, tc.rollout)
			groupID := int64(10)
			first := supplierCircuitTestAccount(1, "first", "https://primary.test/v1", 1)
			second := supplierCircuitTestAccount(2, "second", "https://alternate.test/v1", tc.secondRate)
			circuit := &settings.adaptiveScheduler.supplier
			seedSupplierCircuit(circuit, gatewaySupplierAccountTarget(groupID, AdaptiveSchedulerResponses, &first, supplierCircuitTestModel), time.Now())

			load := &upstreamCostTrackingConcurrencyCache{loadMap: map[int64]*AccountLoadInfo{
				1: {AccountID: 1},
				2: {AccountID: 2},
			}}
			cfg := &config.Config{}
			cfg.Gateway.Scheduling.LoadBatchEnabled = true
			cfg.Gateway.OpenAIWS.LBTopK = 1
			cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
			gateway := &OpenAIGatewayService{
				cfg: cfg, settingService: settings, concurrencyService: NewConcurrencyService(load),
				accountRepo: schedulerGroupAwareOpenAIAccountRepo{
					schedulerTestOpenAIAccountRepo{accounts: []Account{first, second}},
				},
				rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(tc.advanced),
			}
			if tc.sticky {
				gateway.cache = &schedulerTestGatewayCache{sessionBindings: map[string]int64{gateway.openAISessionCacheKey("ordinary"): 1}}
			}
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxkey.ClientRequestID, "real-request"))
			defer cancel()
			if tc.guardian {
				cached := *settings.adaptiveScheduler.config.Load()
				cached.config.Mode = AdaptiveSchedulerEnforce
				cached.config.RolloutPercent = 100
				settings.adaptiveScheduler.config.Store(&cached)
				parent := openAIGuardianParentAffinity{currentSessionHash: "parent-session"}
				ctx = context.WithValue(ctx, openAIGuardianParentAffinityContextKey{}, parent)
				gateway.cache = &schedulerTestGatewayCache{sessionBindings: map[string]int64{gateway.openAISessionCacheKey(parent.currentSessionHash): 990}}
			}
			ctx = gateway.PrepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, []byte("{}"), false)
			if tc.guardian {
				features := adaptiveRequestFromContext(ctx).features
				for range adaptiveSchedulerMinSamples {
					for id, duration := range map[int64]int64{1: 4500, 2: 500} {
						settings.adaptiveScheduler.stats.record(time.Now(), adaptiveSchedulerStatsKey{
							groupID: groupID, accountID: id, platform: PlatformOpenAI, model: supplierCircuitTestModel, features: features,
						}, adaptiveSchedulerObservation{outcome: adaptiveSchedulerCompleted, durationMs: duration})
					}
				}
			}
			result, _, err := gateway.SelectAccountWithScheduler(ctx, &groupID, "", "ordinary", supplierCircuitTestModel, nil, OpenAIUpstreamTransportHTTPSSE, false)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, tc.expected, result.Account.ID)
			require.Equal(t, 1, load.totalAcquires())
			result.ReleaseFunc()
			telemetry := settings.adaptiveScheduler.telemetry(time.Now())
			require.EqualValues(t, tc.wouldAvoid, telemetry.SupplierCircuit.WouldAvoid)
			require.EqualValues(t, tc.avoided, telemetry.SupplierCircuit.Avoided)
			if tc.guardian {
				require.Len(t, telemetry.RecentDecisions, 1)
				require.True(t, telemetry.RecentDecisions[0].Applied, "shadow must preserve the existing performance governor")
			} else {
				require.Zero(t, telemetry.Decisions, "the performance policy is still off")
			}
		})
	}
}

func TestGatewaySupplierCircuitLearnsFromNativeResponsesForward(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
	gin.SetMode(gin.TestMode)

	settings := supplierCircuitSettings(AdaptiveSchedulerEnforce, 100)
	const unstable = "https://primary.test/v1"
	first := supplierCircuitTestAccount(1, "first", unstable, 1)
	second := supplierCircuitTestAccount(2, "second", unstable, 1)
	alternative := supplierCircuitTestAccount(3, "third", "https://alternate.test/v1", 1)
	groupID := int64(10)

	upstream := &httpUpstreamRecorder{}
	for range 3 {
		upstream.responses = append(upstream.responses, &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader("{\"error\":{\"code\":\"upstream_unavailable\",\"message\":\"relay unavailable\"}}")),
		})
	}
	cfg := &config.Config{}
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	cfg.Gateway.OpenAIWS.LBTopK = 1
	cfg.Gateway.OpenAIWS.SchedulerScoreWeights.Priority = 1
	load := &upstreamCostTrackingConcurrencyCache{loadMap: map[int64]*AccountLoadInfo{
		1: {AccountID: 1}, 2: {AccountID: 2}, 3: {AccountID: 3},
	}}
	gateway := &OpenAIGatewayService{
		cfg: cfg, settingService: settings, concurrencyService: NewConcurrencyService(load),
		accountRepo: schedulerGroupAwareOpenAIAccountRepo{
			schedulerTestOpenAIAccountRepo{accounts: []Account{first, second, alternative}},
		},
		rateLimitService: newOpenAIAdvancedSchedulerRateLimitService("true"),
		httpUpstream:     upstream,
	}

	circuit := &settings.adaptiveScheduler.supplier
	actualRoute := gatewaySupplierAccountTarget(groupID, AdaptiveSchedulerResponses, &first, supplierCircuitTestModel).route
	body := []byte("{\"model\":\"gpt-5.4\",\"input\":\"test\",\"stream\":false}")
	for i, expectedAccount := range []int64{1, 2, 1, 3} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)

		id := strconv.Itoa(i)
		requestCtx, cancel := context.WithCancel(context.WithValue(c.Request.Context(), ctxkey.ClientRequestID, "mock-request-"+id))
		ctx := gateway.PrepareAdaptiveSchedulerRequest(requestCtx, AdaptiveSchedulerResponses, body, false)
		c.Request = c.Request.WithContext(ctx)
		var excluded map[int64]struct{}
		if expectedAccount == 2 {
			excluded = map[int64]struct{}{first.ID: {}}
		}
		selected, _, err := gateway.SelectAccountWithScheduler(ctx, &groupID, "", "session-"+id, supplierCircuitTestModel, excluded, OpenAIUpstreamTransportHTTPSSE, false)
		require.NoError(t, err)
		require.NotNil(t, selected)
		require.Equal(t, expectedAccount, selected.Account.ID)
		if expectedAccount != alternative.ID {
			attemptCtx := BeginAdaptiveSchedulerAttempt(ctx)
			result, err := gateway.Forward(attemptCtx, c, selected.Account, body)
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, http.StatusServiceUnavailable, failover.StatusCode)
			require.False(t, failover.RequestScopedTransient)
			require.NotEmpty(t, upstream.lastReq)
			require.Equal(t, unstable+"/responses", upstream.lastReq.URL.String())
			require.Equal(t, "Bearer "+selected.Account.GetCredential("api_key"), upstream.lastReq.Header.Get("Authorization"))
			gateway.ObserveAdaptiveSchedulerAttempt(attemptCtx, selected.Account, supplierCircuitTestModel, result, err)
		}
		selected.ReleaseFunc()
		cancel()
		if i < 2 {
			require.Equal(t, gatewaySupplierClosed, circuit.phase(time.Now(), actualRoute))
		}
	}
	require.Equal(t, gatewaySupplierOpen, circuit.phase(time.Now(), actualRoute))
	require.Len(t, upstream.requests, 3)
	require.EqualValues(t, 1, circuit.snapshot(time.Now()).Avoided)
}

func TestGatewaySupplierCircuitRejectsUnattributedFailuresAndBareStreamEnd(t *testing.T) {
	groupID := int64(10)
	settings := supplierCircuitSettings(AdaptiveSchedulerEnforce, 100)
	first := supplierCircuitTestAccount(1, "first", "https://primary.test/v1", 1)
	second := supplierCircuitTestAccount(2, "second", "https://primary.test/v1", 1)
	gateway := &OpenAIGatewayService{settingService: settings}
	circuit := &settings.adaptiveScheduler.supplier
	target := gatewaySupplierAccountTarget(groupID, AdaptiveSchedulerResponses, &first, supplierCircuitTestModel)

	observe := func(account *Account, requestNumber int, status int, wireErr, forwardErr error, sentEndpoint, terminal, payload string, canceled bool) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxkey.ClientRequestID, "request-"+strconv.Itoa(requestNumber)))
		defer cancel()
		ctx = gateway.PrepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, []byte("{}"), terminal != "" && terminal != "json")
		ctx, scope := newAdaptiveSchedulerSelection(ctx, &groupID, PlatformOpenAI, supplierCircuitTestModel, "ordinary")
		require.NotNil(t, scope)
		candidate := adaptiveSchedulerCandidate{account: account, load: &AccountLoadInfo{}}
		scope.choose(ctx, candidate, []adaptiveSchedulerCandidate{candidate}, false, false)
		scope.finish(&AccountSelectionResult{Account: account, Acquired: true}, false)
		ctx = BeginAdaptiveSchedulerAttempt(ctx)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, sentEndpoint, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+account.GetCredential("api_key"))
		transport := beginGatewaySupplierDispatch(ctx, req, "", account, supplierCircuitTestModel)
		var resp *http.Response
		if status > 0 {
			resp = &http.Response{StatusCode: status, Request: req}
		}
		transport.finish(resp, wireErr)
		if terminal == "json" {
			markGatewaySupplierJSONCompleted(ctx, []byte(payload))
		} else if terminal != "" {
			markAdaptiveResponsesTerminal(adaptiveAttemptFromContext(ctx), terminal, payload)
		}
		if canceled {
			cancel()
		}
		result := &OpenAIForwardResult{UpstreamModel: supplierCircuitTestModel}
		if forwardErr != nil {
			result = nil
		}
		gateway.ObserveAdaptiveSchedulerAttempt(ctx, account, supplierCircuitTestModel, result, forwardErr)
	}

	const actualEndpoint = "https://primary.test/v1/responses"
	const unexpectedEndpoint = "https://primary.test/v1/chat/completions"
	genericFailover := &UpstreamFailoverError{StatusCode: 502}
	for i := range 8 {
		account := []*Account{&first, &second}[i%2]
		observe(account, i, 0, errors.New("local error"), genericFailover, actualEndpoint, "", "", false)
		observe(account, i, 502, nil, genericFailover, unexpectedEndpoint, "", "", false)
		observe(account, i, 502, nil, genericFailover, actualEndpoint, "", "", true)
		observe(account, i, 502, nil, errors.New("unrelated final compatibility error"), actualEndpoint, "", "", false)
		observe(account, i, 502, nil, &UpstreamFailoverError{StatusCode: 400}, actualEndpoint, "", "", false)
		observe(account, i, 502, nil, &UpstreamFailoverError{StatusCode: 502, Scope: GatewayFailureScopeRequest}, actualEndpoint, "", "", false)
		observe(account, i, 502, nil, &UpstreamFailoverError{
			StatusCode: 502, ResponseBody: []byte("{\"error\":{\"code\":\"insufficient_balance\"}}"),
		}, actualEndpoint, "", "", false)
	}
	require.Zero(t, circuit.snapshot(time.Now()).TrackedRoutes)

	observe(&first, 10, 0, syscall.ECONNRESET, genericFailover, actualEndpoint, "", "", false)
	observe(&second, 11, http.StatusBadGateway, nil, genericFailover, actualEndpoint, "", "", false)
	observe(&first, 12, http.StatusServiceUnavailable, nil, &UpstreamFailoverError{StatusCode: 503}, actualEndpoint, "", "", false)
	require.Equal(t, gatewaySupplierOpen, circuit.phase(time.Now(), target.route))

	// Move the expiry rather than sleeping for the production cooldown.
	ready := func() {
		circuit.mu.Lock()
		defer circuit.mu.Unlock()
		circuit.routes[target.route].openUntil = time.Now().Add(-time.Second)
	}
	for i, frame := range []struct{ event, payload string }{
		{event: "[DONE]"},
		{event: "response.completed", payload: "{}"},
		{event: "response.completed", payload: `{"type":"response.completed","response":{"id":"resp_1","status":"in_progress"}}`},
		{event: "response.completed", payload: `{"type":"response.failed","response":{"id":"resp_1","status":"completed"}}`},
		{event: "json", payload: "{}"},
	} {
		ready()
		observe(&first, 13+i, http.StatusOK, nil, nil, actualEndpoint, frame.event, frame.payload, false)
		require.Equal(t, gatewaySupplierOpen, circuit.phase(time.Now(), target.route))
		require.Zero(t, circuit.snapshot(time.Now()).Recovered)
	}
	ready()
	observe(&first, 20, http.StatusOK, nil, nil, actualEndpoint, "response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed"}}`, false)
	telemetry := circuit.snapshot(time.Now())
	require.Equal(t, gatewaySupplierClosed, circuit.phase(time.Now(), target.route))
	require.EqualValues(t, 6, telemetry.HalfOpenAttempts)
	require.EqualValues(t, 1, telemetry.Recovered)
}

func TestGatewaySupplierCircuitChecksRedirectedMethodCredentialAndClaudeTerminal(t *testing.T) {
	account := supplierCircuitTestAccount(1, "one", "https://primary.test/v1", 1)
	target := gatewaySupplierAccountTarget(10, AdaptiveSchedulerResponses, &account, supplierCircuitTestModel)
	for _, tc := range []struct {
		method string
		key    string
		sent   bool
	}{
		{method: http.MethodGet, key: "one"},
		{method: http.MethodPost},
		{method: http.MethodPost, key: "different"},
		{method: http.MethodPost, key: "one", sent: true},
	} {
		req, err := http.NewRequestWithContext(context.Background(), tc.method, "https://primary.test/v1/responses", nil)
		require.NoError(t, err)
		if tc.key != "" {
			req.Header.Set("Authorization", "Bearer "+tc.key)
		}
		dispatch := &gatewaySupplierDispatch{target: target}
		dispatch.finish(&http.Response{StatusCode: http.StatusServiceUnavailable, Request: req}, nil)
		require.Equal(t, tc.sent, dispatch.sent)
	}

	header := http.Header{"X-Api-Key": []string{"one"}, "Authorization": []string{"Bearer two"}}
	require.Empty(t, gatewaySupplierDispatchCredential(header, AdaptiveSchedulerMessages))
	attempt := &adaptiveSchedulerAttempt{supplier: &gatewaySupplierSelection{}}
	markAdaptiveAnthropicEvent(attempt, "{\"type\":\"message_stop\"}", "message_stop")
	require.False(t, attempt.supplierTerminal.Load())
	markAdaptiveAnthropicEvent(attempt, "{\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\"}}", "message_start")
	markAdaptiveAnthropicEvent(attempt, "null", "message_stop")
	require.False(t, attempt.supplierTerminal.Load())
	markAdaptiveAnthropicEvent(attempt, "{\"type\":\"message_stop\"}", "message_stop")
	require.True(t, attempt.supplierTerminal.Load())
}

func TestGatewaySupplierCircuitCancellationAndEmptySelectionRelease(t *testing.T) {
	for _, selected := range []bool{false, true} {
		t.Run(fmt.Sprintf("selected=%t", selected), func(t *testing.T) {
			groupID := int64(10)
			settings := supplierCircuitSettings(AdaptiveSchedulerEnforce, 100)
			account := supplierCircuitTestAccount(1, "one", "https://primary.test/v1", 1)
			target := gatewaySupplierAccountTarget(groupID, AdaptiveSchedulerResponses, &account, supplierCircuitTestModel)
			circuit := &settings.adaptiveScheduler.supplier
			seedSupplierCircuit(circuit, target, time.Now().Add(-gatewaySupplierMinCooldown-time.Second))
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxkey.ClientRequestID, "real-request"))
			defer cancel()
			ctx = settings.prepareAdaptiveSchedulerRequest(ctx, AdaptiveSchedulerResponses, []byte("{}"), false)
			ctx, scope := newAdaptiveSchedulerSelection(ctx, &groupID, PlatformOpenAI, supplierCircuitTestModel, "session")
			baseline := adaptiveSchedulerCandidate{account: &account, load: &AccountLoadInfo{}}
			require.Zero(t, scope.choose(ctx, baseline, []adaptiveSchedulerCandidate{baseline}, false, false))
			require.Equal(t, gatewaySupplierProbing, circuit.phase(time.Now(), target.route))
			if selected {
				scope.finish(&AccountSelectionResult{Account: &account, Acquired: true}, false)
				cancel()
				require.Eventually(t, func() bool {
					return circuit.phase(time.Now(), target.route) == gatewaySupplierOpen
				}, time.Second, time.Millisecond)
			} else {
				scope.finish(nil, false)
				require.Equal(t, gatewaySupplierOpen, circuit.phase(time.Now(), target.route))
			}
			require.Zero(t, circuit.snapshot(time.Now()).HalfOpenAttempts)
		})
	}
}

func TestGatewaySupplierCircuitPolicyIsIndependentAndPreservedByOldUpdates(t *testing.T) {
	ctx := context.Background()
	repo := &adaptivePolicyTestRepo{value: "{\"mode\":\"shadow\",\"profile\":\"speed\"}"}
	settings := &SettingService{settingRepo: repo}
	require.Equal(t, AdaptiveSchedulerOff, settings.GetAdaptiveSchedulerStatus(ctx).Policy.SupplierCircuit.Mode)

	mode := AdaptiveSchedulerEnforce
	rollout := 10
	status, err := settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{
		SupplierCircuit: &GatewaySupplierCircuitPolicyUpdate{Mode: &mode, RolloutPercent: &rollout},
	})
	require.NoError(t, err)
	require.Equal(t, GatewaySupplierCircuitPolicy{Mode: mode, RolloutPercent: 10}, status.Policy.SupplierCircuit)

	oldClientRollout := 42
	status, err = settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{RolloutPercent: &oldClientRollout})
	require.NoError(t, err)
	require.Equal(t, 42, status.Policy.RolloutPercent)
	require.Equal(t, GatewaySupplierCircuitPolicy{Mode: mode, RolloutPercent: 10}, status.Policy.SupplierCircuit)
	require.Equal(t, status.Policy.SupplierCircuit, settings.GetAdaptiveSchedulerStatus(ctx).Policy.SupplierCircuit)

	invalid := 101
	_, err = settings.UpdateAdaptiveSchedulerPolicy(ctx, AdaptiveSchedulerPolicyUpdate{
		SupplierCircuit: &GatewaySupplierCircuitPolicyUpdate{RolloutPercent: &invalid},
	})
	require.ErrorContains(t, err, "supplier_circuit.rollout_percent")
}
