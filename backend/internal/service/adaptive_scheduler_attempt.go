package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tidwall/gjson"
)

type adaptiveSchedulerAttemptKey struct{}

type adaptiveSchedulerAttempt struct {
	start                time.Time
	firstEvent           atomic.Int64
	semantic             atomic.Int64
	terminal             atomic.Uint32
	requestRejected      atomic.Bool
	deterministicFailure atomic.Bool
	warm                 bool
	disconnected         bool
	supplier             *gatewaySupplierSelection
	supplierDispatch     *gatewaySupplierDispatch
	supplierTerminal     atomic.Bool
	supplierMessageStart atomic.Bool
}

const (
	adaptiveStreamTerminalUnknown uint32 = iota
	adaptiveStreamTerminalComplete
	adaptiveStreamTerminalIncomplete
)

// BeginAdaptiveSchedulerAttempt wraps a single forward call or WebSocket turn.
// The caller passes the same context to the forwarder and to the result recorder.
func BeginAdaptiveSchedulerAttempt(ctx context.Context) context.Context {
	request := adaptiveRequestFromContext(ctx)
	if request == nil {
		return ctx
	}
	supplier := request.supplierSelected.Swap(nil)
	if supplier == nil && request.config.forGroup(request.groupID.Load()).Mode == AdaptiveSchedulerOff {
		return ctx
	}
	attempt := &adaptiveSchedulerAttempt{start: time.Now(), supplier: supplier}
	request.streamAttempt.Store(attempt)
	return context.WithValue(ctx, adaptiveSchedulerAttemptKey{}, attempt)
}

func adaptiveAttemptFromContext(ctx context.Context) *adaptiveSchedulerAttempt {
	attempt, _ := ctx.Value(adaptiveSchedulerAttemptKey{}).(*adaptiveSchedulerAttempt)
	return attempt
}

func adaptiveHTTPStreamAttempt(ctx context.Context) *adaptiveSchedulerAttempt {
	if attempt := adaptiveAttemptFromContext(ctx); attempt != nil {
		return attempt
	}
	// Compatibility helpers that only receive gin.Context still share the
	// attempt started by their handler for that outbound forward call.
	request := adaptiveRequestFromContext(ctx)
	if request == nil || request.features.protocol == AdaptiveSchedulerWS {
		return nil
	}
	return request.streamAttempt.Load()
}

// markAdaptiveStreamEvent tracks upstream frame arrival independently of the
// established usage-log TTFT configuration. Semantic events must contain
// output or reasoning rather than response metadata, ACKs or keepalives.
func markAdaptiveStreamEvent(attempt *adaptiveSchedulerAttempt, semantic bool) {
	if attempt == nil {
		return
	}
	if attempt.firstEvent.Load() != 0 && (!semantic || attempt.semantic.Load() != 0) {
		return
	}
	elapsed := time.Since(attempt.start).Milliseconds()
	if elapsed < 1 {
		elapsed = 1
	}
	attempt.firstEvent.CompareAndSwap(0, elapsed)
	if semantic {
		attempt.semantic.CompareAndSwap(0, elapsed)
	}
}

func markAdaptiveStreamTerminal(attempt *adaptiveSchedulerAttempt, complete bool) {
	if attempt == nil {
		return
	}
	terminal := adaptiveStreamTerminalIncomplete
	if complete {
		terminal = adaptiveStreamTerminalComplete
	}
	attempt.terminal.Store(terminal)
}

func (s *OpenAIGatewayService) ObserveAdaptiveSchedulerAttempt(ctx context.Context, account *Account, model string, result *OpenAIForwardResult, forwardErr error) {
	if account == nil || account.Platform != PlatformOpenAI {
		return
	}
	attempt := adaptiveAttemptFromContext(ctx)
	if attempt == nil {
		return
	}

	if result != nil && result.UpstreamTerminalEvent != "" && attempt.terminal.Load() == adaptiveStreamTerminalUnknown {
		markAdaptiveResponsesTerminal(attempt, result.UpstreamTerminalEvent, "")
	}
	outcome := adaptiveSchedulerClassifyOutcome(ctx, attempt, result != nil, (result != nil && result.ClientDisconnect) || attempt.disconnected, forwardErr)
	observeGatewaySupplierAttempt(ctx, attempt, outcome, forwardErr)
	request := adaptiveRequestFromContext(ctx)
	if request == nil || request.config.forGroup(request.groupID.Load()).Mode == AdaptiveSchedulerOff {
		return
	}
	s.observeAdaptiveMigration(ctx, request, account, model, result, outcome)
	rememberAdaptiveSupplierFailure(ctx, account, outcome, forwardErr)
	observation := adaptiveSchedulerObservation{outcome: outcome}
	if result != nil {
		if result.UpstreamModel != "" {
			model = result.UpstreamModel
		}
		if result.ImageCount == 0 && len(result.TurnUsages) <= 1 {
			observation.outputTokens = result.Usage.OutputTokens
		}
		observation.durationMs = result.Duration.Milliseconds()
		if input := result.Usage.InputTokens; input > 0 {
			observation.cacheReadRatio = clamp01(float64(result.Usage.CacheReadInputTokens) / float64(input))
			observation.cacheReadObserved = true
		}
	} else {
		model = resolveOpenAIAccountUpstreamModelForRequest(account, model, false)
	}
	adaptiveSchedulerRecordAttempt(ctx, account, model, observation)
	request.settings.persistAdaptiveSchedulerStats()
}

func (s *OpenAIGatewayService) ObserveAdaptiveSchedulerWSTurn(ctx context.Context, account *Account, model string, turn int, result *OpenAIForwardResult, forwardErr error) {
	request := adaptiveRequestFromContext(ctx)
	if request == nil || request.config.forGroup(request.groupID.Load()).Mode == AdaptiveSchedulerOff {
		return
	}
	var attempt *adaptiveSchedulerAttempt
	if result != nil {
		attempt = result.adaptiveStreamTiming
	}
	if attempt == nil {
		attempt = &adaptiveSchedulerAttempt{}
	}
	attempt.warm = turn > 1
	s.ObserveAdaptiveSchedulerAttempt(context.WithValue(ctx, adaptiveSchedulerAttemptKey{}, attempt), account, model, result, forwardErr)
}

func (s *GatewayService) ObserveAdaptiveSchedulerAttempt(ctx context.Context, account *Account, model string, result *ForwardResult, forwardErr error) {
	if account == nil || account.Platform != PlatformAnthropic {
		return
	}
	attempt := adaptiveAttemptFromContext(ctx)
	if attempt == nil {
		return
	}

	outcome := adaptiveSchedulerClassifyOutcome(ctx, attempt, result != nil, result != nil && result.ClientDisconnect, forwardErr)
	observeGatewaySupplierAttempt(ctx, attempt, outcome, forwardErr)
	request := adaptiveRequestFromContext(ctx)
	if request == nil || request.config.forGroup(request.groupID.Load()).Mode == AdaptiveSchedulerOff {
		return
	}
	rememberAdaptiveSupplierFailure(ctx, account, outcome, forwardErr)
	observation := adaptiveSchedulerObservation{outcome: outcome}
	if result != nil {
		if result.UpstreamModel != "" {
			model = result.UpstreamModel
		} else if result.Model != "" {
			model = result.Model
		}
		observation.outputTokens = result.Usage.OutputTokens
		observation.durationMs = result.Duration.Milliseconds()
		if input := result.Usage.InputTokens + result.Usage.CacheCreationInputTokens + result.Usage.CacheReadInputTokens; input > 0 {
			observation.cacheReadRatio = clamp01(float64(result.Usage.CacheReadInputTokens) / float64(input))
			observation.cacheReadObserved = true
		}
	} else {
		request := adaptiveRequestFromContext(ctx)
		if selected := request.selectedModel.Load(); selected != nil && selected.accountID == account.ID && selected.model != "" {
			model = selected.model
		} else {
			model = resolveAccountUpstreamModel(account, model)
		}
	}
	adaptiveSchedulerRecordAttempt(ctx, account, model, observation)
	request.settings.persistAdaptiveSchedulerStats()
}

func adaptiveSchedulerClassifyOutcome(ctx context.Context, attempt *adaptiveSchedulerAttempt, hasResult, clientDisconnected bool, forwardErr error) adaptiveSchedulerOutcome {
	if clientDisconnected || ctx.Err() != nil || errors.Is(forwardErr, context.Canceled) {
		return adaptiveSchedulerCanceled
	}
	var failover *UpstreamFailoverError
	hasFailover := errors.As(forwardErr, &failover)
	if attempt.requestRejected.Load() ||
		(hasFailover && (!failover.ShouldReportAccountScheduleFailure() || failover.RequestScopedTransient ||
			failover.Scope == GatewayFailureScopeRequest || failover.ConnectionResetBeforeOutput)) {
		return adaptiveSchedulerIgnored
	}

	terminal := attempt.terminal.Load()
	if terminal == adaptiveStreamTerminalIncomplete {
		return adaptiveSchedulerIncomplete
	}
	if forwardErr == nil {
		if !hasResult {
			return adaptiveSchedulerIgnored
		}
		request := adaptiveRequestFromContext(ctx)
		if request != nil && request.features.stream && terminal != adaptiveStreamTerminalComplete {
			if attempt.firstEvent.Load() > 0 {
				return adaptiveSchedulerIncomplete
			}
			return adaptiveSchedulerIgnored
		}
		return adaptiveSchedulerCompleted
	}
	if hasFailover {
		if attempt.firstEvent.Load() > 0 && terminal != adaptiveStreamTerminalComplete {
			return adaptiveSchedulerIncomplete
		}
		return adaptiveSchedulerFailed
	}
	if attempt.firstEvent.Load() > 0 && terminal != adaptiveStreamTerminalComplete {
		return adaptiveSchedulerIncomplete
	}
	var networkErr net.Error
	var eventErr *sseStreamErrorEventError
	if errors.As(forwardErr, &networkErr) || errors.Is(forwardErr, io.ErrUnexpectedEOF) || errors.As(forwardErr, &eventErr) {
		return adaptiveSchedulerFailed
	}
	// Request validation and account-independent failures generally return
	// ordinary errors. Without a positive upstream signal they cannot train
	// an account's failure rate.
	return adaptiveSchedulerIgnored
}

// Supplier affinity is advisory within the same request. A key, quota, model
// or request rejection says nothing about other credentials at the same host.
func rememberAdaptiveSupplierFailure(ctx context.Context, account *Account, outcome adaptiveSchedulerOutcome, forwardErr error) {
	if outcome != adaptiveSchedulerFailed && outcome != adaptiveSchedulerIncomplete {
		return
	}
	var failover *UpstreamFailoverError
	if errors.As(forwardErr, &failover) &&
		(failover.IsDeterministicGatewayRejection() || failover.Stage == GatewayFailureStageAccountAuth || failover.StatusCode < 500) {
		return
	}
	request := adaptiveRequestFromContext(ctx)
	attempt := adaptiveAttemptFromContext(ctx)
	if request == nil || (attempt != nil && attempt.deterministicFailure.Load()) {
		return
	}
	if supplier := gatewayProviderFingerprint(account); supplier != "" {
		request.lastBadSupplier.Store(&supplier)
	}
}

func adaptiveSchedulerRecordAttempt(ctx context.Context, account *Account, model string, observation adaptiveSchedulerObservation) {
	request := adaptiveRequestFromContext(ctx)
	attempt := adaptiveAttemptFromContext(ctx)
	if request == nil || attempt == nil {
		return
	}

	features := request.features
	features.warm = attempt.warm || request.warm.Load() == account.ID
	if attempt.warm {
		features = features.broader()
	}
	observation.requestID = request.sequence
	observation.firstEventMs = attempt.firstEvent.Load()
	observation.semanticTTFTMs = attempt.semantic.Load()
	request.settings.adaptiveScheduler.stats.record(time.Now(), adaptiveSchedulerStatsKey{
		groupID: request.groupID.Load(), accountID: account.ID, platform: account.Platform, model: adaptiveSchedulerModel(model), features: features,
	}, observation)
}

func markAdaptiveUpstreamRejection(attempt *adaptiveSchedulerAttempt, payload string) {
	requestScoped, deterministic := classifyAdaptiveUpstreamRejection(payload)
	if requestScoped {
		attempt.requestRejected.Store(true)
	}
	if deterministic {
		attempt.deterministicFailure.Store(true)
	}
}

func classifyAdaptiveUpstreamRejection(payload string) (requestScoped, deterministic bool) {
	body := []byte(payload)
	reason := classifyGatewayUpstreamRejection(http.StatusForbidden, body)
	cyberPolicy, _, _ := detectOpenAICyberPolicy(body)
	requestScoped = reason == GatewayFailureReasonContentPolicy || cyberPolicy ||
		isOpenAIContextWindowError("", body) || isOpenAIRequestScopedCapacityShed("", body) ||
		gjson.Get(payload, "response.incomplete_details.reason").String() == "content_filter" ||
		gjson.Get(payload, "incomplete_details.reason").String() == "content_filter"
	deterministic = reason == GatewayFailureReasonUpstreamBalance || reason == GatewayFailureReasonUpstreamKey ||
		reason == GatewayFailureReasonUpstreamModel
	if deterministic {
		return requestScoped, deterministic
	}
	errorDetail := gjson.Get(payload, "response.error")
	if !errorDetail.Exists() {
		errorDetail = gjson.Get(payload, "error")
	}
	if !errorDetail.Exists() {
		errorDetail = gjson.Parse(payload)
	}
	for _, marker := range []string{errorDetail.Get("code").String(), errorDetail.Get("type").String()} {
		switch marker {
		case "invalid_request_error", "invalid_parameter", "missing_required_parameter",
			"invalid_tool_arguments", "invalid_encrypted_content", "previous_response_not_found":
			requestScoped = true
		}
	}
	return requestScoped, deterministic
}

func markAdaptiveResponsesTerminal(attempt *adaptiveSchedulerAttempt, eventType, payload string) {
	if attempt == nil {
		return
	}
	switch eventType {
	case "response.completed", "response.done":
		switch gjson.Get(payload, "response.status").String() {
		case "failed", "incomplete", "cancelled", "canceled":
			markAdaptiveStreamTerminal(attempt, false)
		default:
			attempt.requestRejected.Store(false)
			attempt.deterministicFailure.Store(false)
			markAdaptiveStreamTerminal(attempt, true)
			if attempt.supplier != nil && gjson.Valid(payload) &&
				gjson.Get(payload, "type").String() == eventType && gatewaySupplierCompletedResponse(gjson.Get(payload, "response")) {
				attempt.supplierTerminal.Store(true)
			}
		}
	case "response.incomplete", "response.failed", "response.cancelled", "response.canceled":
		markAdaptiveStreamTerminal(attempt, false)
	case "[DONE]":
		if attempt.terminal.Load() == adaptiveStreamTerminalUnknown {
			markAdaptiveStreamTerminal(attempt, true)
		}
	}
}

func markAdaptiveResponsesEvent(attempt *adaptiveSchedulerAttempt, payload, eventType string) {
	if attempt == nil || strings.TrimSpace(payload) == "" {
		return
	}
	if strings.TrimSpace(payload) == "[DONE]" {
		markAdaptiveResponsesTerminal(attempt, "[DONE]", "")
		return
	}
	// A terminal frame can contain the entire result. Keep that response's
	// latency in duration without counting its total time as first-token time.
	semantic := attempt.semantic.Load() == 0 &&
		!openAIStreamEventTypeIsTerminal(eventType) && openAIStreamDataStartsVisibleOutput(payload, eventType)
	markAdaptiveStreamEvent(attempt, semantic)
	markAdaptiveResponsesTerminal(attempt, eventType, payload)
	switch eventType {
	case "error", "response.failed", "response.incomplete":
		markAdaptiveUpstreamRejection(attempt, payload)
	case "response.completed", "response.done":
		if attempt.terminal.Load() == adaptiveStreamTerminalIncomplete {
			markAdaptiveUpstreamRejection(attempt, payload)
		}
	}
}

func markAdaptiveAnthropicEvent(attempt *adaptiveSchedulerAttempt, payload, eventType string) {
	if attempt == nil || strings.TrimSpace(payload) == "" {
		return
	}
	if anthropicStreamEventIsTerminal(eventType, payload) {
		markAdaptiveStreamTerminal(attempt, true)
	}
	if strings.TrimSpace(payload) == "[DONE]" {
		return
	}
	if eventType == "" {
		eventType = gjson.Get(payload, "type").String()
	}
	if attempt.supplier != nil {
		switch eventType {
		case "message_start":
			if gjson.Valid(payload) && gjson.Get(payload, "type").String() == eventType &&
				gjson.Get(payload, "message.id").String() != "" {
				attempt.supplierMessageStart.Store(true)
			}
		case "message_stop":
			if attempt.supplierMessageStart.Load() && gjson.Valid(payload) && gjson.Get(payload, "type").String() == eventType {
				attempt.supplierTerminal.Store(true)
			}
		}
	}
	if eventType == "error" {
		markAdaptiveUpstreamRejection(attempt, payload)
	}
	semantic := false
	if attempt.semantic.Load() == 0 {
		switch eventType {
		case "content_block_start":
			block := gjson.Get(payload, "content_block")
			semantic = block.Get("text").String() != "" || block.Get("thinking").String() != "" ||
				(block.Get("type").String() == "tool_use" && block.Get("name").String() != "")
		case "content_block_delta":
			delta := gjson.Get(payload, "delta")
			semantic = delta.Get("text").String() != "" || delta.Get("thinking").String() != "" ||
				delta.Get("partial_json").String() != ""
		}
	}
	markAdaptiveStreamEvent(attempt, semantic)
}

func markAdaptiveChatEvent(attempt *adaptiveSchedulerAttempt, payload string) {
	if attempt == nil || strings.TrimSpace(payload) == "" {
		return
	}
	if strings.TrimSpace(payload) == "[DONE]" {
		markAdaptiveStreamTerminal(attempt, true)
		return
	}
	semantic := false
	gjson.Get(payload, "choices").ForEach(func(_, choice gjson.Result) bool {
		if reason := choice.Get("finish_reason").String(); reason != "" {
			markAdaptiveStreamTerminal(attempt, true)
			if reason == "content_filter" {
				attempt.requestRejected.Store(true)
			}
		}
		if attempt.semantic.Load() == 0 {
			delta := choice.Get("delta")
			semantic = semantic || delta.Get("content").String() != "" || delta.Get("reasoning_content").String() != "" ||
				delta.Get("reasoning").String() != "" || delta.Get("tool_calls.0.id").String() != "" ||
				delta.Get("tool_calls.0.function.arguments").String() != "" || delta.Get("function_call.name").String() != ""
		}
		return true
	})
	markAdaptiveStreamEvent(attempt, semantic)
}

func adaptiveWSStreamEnabled(ctx context.Context) bool {
	request := adaptiveRequestFromContext(ctx)
	return request != nil && request.config.forGroup(request.groupID.Load()).Mode != AdaptiveSchedulerOff
}

func adaptiveWSStreamAttempt(ctx context.Context, start time.Time) *adaptiveSchedulerAttempt {
	if !adaptiveWSStreamEnabled(ctx) {
		return nil
	}
	return &adaptiveSchedulerAttempt{start: start}
}
