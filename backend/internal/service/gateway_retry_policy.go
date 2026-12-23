package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	GatewayFailureReasonUpstreamBalance GatewayFailureReason = "upstream_balance_exhausted"
	GatewayFailureReasonUpstreamKey     GatewayFailureReason = "upstream_api_key_rejected"
	GatewayFailureReasonUpstreamModel   GatewayFailureReason = "upstream_model_unavailable"
	GatewayFailureReasonContentPolicy   GatewayFailureReason = "upstream_content_policy"

	gatewayBalanceCooldown = 2 * time.Minute
	gatewayAPIKeyCooldown  = 5 * time.Minute
	gatewayModelCooldown   = 5 * time.Minute
)

var gatewayUnavailableModelMessage = regexp.MustCompile(`^model [a-z0-9_.:\x27"\-]+ (?:does not exist|is unavailable|is not supported|not found)\.?$`)

func gatewayRejectionStatus(status int) bool {
	switch status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusPaymentRequired,
		http.StatusForbidden, http.StatusNotFound, http.StatusUnprocessableEntity,
		http.StatusTooManyRequests, http.StatusUnavailableForLegalReasons:
		return true
	}
	return false
}

// Classify only an upstream error envelope. Arbitrary strings in request
// echoes, HTML challenge pages and successful response objects are ignored.
func classifyGatewayUpstreamRejection(status int, body []byte) GatewayFailureReason {
	if !gatewayRejectionStatus(status) || len(body) == 0 || len(body) > 64<<10 || !gjson.ValidBytes(body) {
		return ""
	}
	root := gjson.ParseBytes(body)
	node := root.Get("error")
	if !node.IsObject() {
		node = root.Get("response.error")
	}
	if !node.IsObject() {
		// Some relays return exactly {code,message} without an error wrapper.
		// Require a matching pair, HTTP status and shape: echoed inputs, user
		// quota errors and ambiguous 403s must never cool an upstream key.
		if gatewayBalanceStatus(status) && flatAccountBalanceRejection(root) {
			return GatewayFailureReasonUpstreamBalance
		}
		if root.Get("type").String() != "error" || root.Get("code").String() == "" {
			return ""
		}
		node = root
	}
	code := strings.ToLower(strings.TrimSpace(node.Get("code").String()))
	typ := strings.ToLower(strings.TrimSpace(node.Get("type").String()))
	return classifyGatewayRejectionFields(status, code, typ, node.Get("message").String())
}

func flatAccountBalanceRejection(root gjson.Result) bool {
	if !root.IsObject() {
		return false
	}
	var code, message bool
	valid := true
	root.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "code":
			valid = !code && value.Type == gjson.String && (strings.EqualFold(value.Str, "insufficient_balance") || strings.EqualFold(value.Str, "insufficient_account_balance"))
			code = true
		case "message":
			msg := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value.Str)), ".")
			valid = !message && value.Type == gjson.String && (msg == "insufficient account balance" || msg == "insufficient balance")
			message = true
		default:
			valid = false
		}
		return valid
	})
	return valid && code && message
}

func classifyGatewayRejectionFields(status int, code, typ, message string) GatewayFailureReason {
	msg := strings.ToLower(strings.Join(strings.Fields(message), " "))

	// Explicit request-level codes take priority over a provider message that
	// happens to quote a rejected prompt or mention the caller's quota.
	for _, value := range []string{code, typ} {
		switch value {
		case "content_policy_violation", "content_filter", "content_filtered", "content_filter_error",
			"safety_violation", "prompt_blocked", "moderation_blocked":
			return GatewayFailureReasonContentPolicy
		}
	}
	switch code {
	case "user_quota_exceeded", "insufficient_user_quota", "end_user_quota_exceeded",
		"user_balance_exhausted", "api_key_required", "invalid_request_error":
		return ""
	}

	for _, value := range []string{code, typ} {
		switch value {
		case "insufficient_balance", "insufficient_account_balance", "billing_hard_limit_reached", "credit_balance_too_low":
			if gatewayBalanceStatus(status) {
				return GatewayFailureReasonUpstreamBalance
			}
		case "invalid_api_key", "api_key_invalid", "api_key_disabled", "api_key_revoked":
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				return GatewayFailureReasonUpstreamKey
			}
		case "model_not_found", "unsupported_model", "model_not_supported", "model_not_available":
			if gatewayModelRejectionStatus(status) {
				return GatewayFailureReasonUpstreamModel
			}
		}
	}

	if gatewayMessageStartsWith(msg, "your request was rejected by the content policy") ||
		gatewayMessageStartsWith(msg, "your request was blocked by the content filter") {
		return GatewayFailureReasonContentPolicy
	}
	if gatewayBalanceStatus(status) &&
		(gatewayMessageStartsWith(msg, "insufficient balance") ||
			gatewayMessageStartsWith(msg, "insufficient account balance") ||
			gatewayMessageStartsWith(msg, "your credit balance is too low to access the anthropic api") ||
			gatewayMessageStartsWith(msg, "you exceeded your current quota, please check your plan and billing details")) {
		return GatewayFailureReasonUpstreamBalance
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		if gatewayMessageStartsWith(msg, "invalid api key") || gatewayMessageStartsWith(msg, "incorrect api key provided") ||
			gatewayMessageStartsWith(msg, "invalid x-api-key") {
			return GatewayFailureReasonUpstreamKey
		}
	}
	if gatewayModelRejectionStatus(status) &&
		(gatewayMessageStartsWith(msg, "model not found") ||
			gatewayMessageStartsWith(msg, "unknown model") ||
			gatewayUnavailableModelMessage.MatchString(msg) ||
			(status == http.StatusNotFound && typ == "not_found_error" && strings.HasPrefix(msg, "model: "))) {
		return GatewayFailureReasonUpstreamModel
	}
	return ""
}

func gatewayMessageStartsWith(message, prefix string) bool {
	if message == prefix || message == prefix+"." {
		return true
	}
	for _, separator := range []string{": ", ", ", ". ", " ("} {
		if strings.HasPrefix(message, prefix+separator) {
			return true
		}
	}
	return false
}

func gatewayBalanceStatus(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusPaymentRequired ||
		status == http.StatusForbidden || status == http.StatusTooManyRequests
}

func gatewayModelRejectionStatus(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusUnauthorized ||
		status == http.StatusForbidden || status == http.StatusNotFound ||
		status == http.StatusUnprocessableEntity
}

// Existing OAuth credential recovery and provider-specific health policies
// continue to own key/balance faults on other account types.
func gatewayAccountRejection(account *Account, status int, body []byte) GatewayFailureReason {
	reason := classifyGatewayUpstreamRejection(status, body)
	if (reason == GatewayFailureReasonUpstreamKey || reason == GatewayFailureReasonUpstreamBalance) &&
		(account == nil || account.Type != AccountTypeAPIKey) {
		return ""
	}
	return reason
}

func openAIGatewayAccountRejection(account *Account, status int, body []byte) GatewayFailureReason {
	if !account.IsOpenAICompatible() {
		return ""
	}
	reason := gatewayAccountRejection(account, status, body)
	if (reason == GatewayFailureReasonUpstreamKey || reason == GatewayFailureReasonUpstreamBalance) &&
		account.Platform != PlatformOpenAI && !account.IsMultiProtocolAPIKey() {
		return ""
	}
	return reason
}

func gatewayStreamRejectionStatus(status int, payload []byte) (int, GatewayFailureReason) {
	inferredStatus := status
	if status == http.StatusBadGateway {
		inferredStatus = http.StatusForbidden
	}
	reason := classifyGatewayUpstreamRejection(inferredStatus, payload)
	switch reason {
	case GatewayFailureReasonContentPolicy:
		return http.StatusBadRequest, reason
	case GatewayFailureReasonUpstreamBalance:
		return http.StatusPaymentRequired, reason
	case GatewayFailureReasonUpstreamKey:
		if status == http.StatusForbidden {
			return status, reason
		}
		return http.StatusUnauthorized, reason
	case GatewayFailureReasonUpstreamModel:
		return http.StatusNotFound, reason
	}
	return status, ""
}

func applyGatewayRejectionToFailover(err *UpstreamFailoverError, reason GatewayFailureReason) {
	if reason == "" {
		return
	}
	err.Reason = reason
	err.RetryableOnSameAccount = false
	err.SameAccountRetryDeadline = time.Time{}
	err.SameAccountRetryDelay = 0
	err.SameAccountRetryMax = 0
	err.RequestScopedTransient = false
	switch reason {
	case GatewayFailureReasonContentPolicy:
		err.Stage = GatewayFailureStageRequestCompatibility
		err.Scope = GatewayFailureScopeRequest
		err.NextAccountAction = NextAccountStop
		err.ClientStatusCode = http.StatusBadRequest
		err.ClientMessage = "The provider rejected this request under its content policy"
	case GatewayFailureReasonUpstreamKey:
		err.Stage = GatewayFailureStageAccountAuth
		err.Scope = GatewayFailureScopeAccount
		err.NextAccountAction = NextAccountRetry
	default:
		err.Stage = GatewayFailureStageInference
		err.Scope = GatewayFailureScopeAccount
		err.NextAccountAction = NextAccountRetry
	}
}

func (e *UpstreamFailoverError) IsDeterministicGatewayRejection() bool {
	switch e.Reason {
	case GatewayFailureReasonUpstreamBalance, GatewayFailureReasonUpstreamKey, GatewayFailureReasonUpstreamModel, GatewayFailureReasonContentPolicy:
		return true
	}
	return false
}

func (s *GatewayService) classifiedGatewayHTTPError(
	ctx context.Context, c *gin.Context, account *Account, resp *http.Response, model string, passthrough bool,
) *UpstreamFailoverError {
	if !gatewayRejectionStatus(resp.StatusCode) {
		return nil
	}
	body, err := s.readUpstreamErrorBody(resp)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	reason := gatewayAccountRejection(account, resp.StatusCode, body)
	if reason == "" {
		return nil
	}
	s.rateLimitService.handleGatewayProviderRejection(ctx, account, model, resp.StatusCode, body, reason)
	recordGatewayRejection(c, account, resp, body, reason, passthrough)
	failoverErr := &UpstreamFailoverError{
		StatusCode:      resp.StatusCode,
		ResponseBody:    body,
		ResponseHeaders: resp.Header.Clone(),
	}
	applyGatewayRejectionToFailover(failoverErr, reason)
	return failoverErr
}

func recordGatewayRejection(c *gin.Context, account *Account, resp *http.Response, body []byte, reason GatewayFailureReason, passthrough bool) {
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: resp.StatusCode,
		UpstreamRequestID:  resp.Header.Get("x-request-id"),
		Kind:               string(reason),
		Message:            sanitizeUpstreamErrorMessage(extractUpstreamErrorMessage(body)),
		Passthrough:        passthrough,
	})
}

type gatewayProviderCooldownRepository interface {
	SetGatewayAccountCooldown(context.Context, int64, time.Time, time.Time, string) error
	SetGatewayModelCooldown(context.Context, int64, time.Time, string, time.Time, string) error
}

func (s *RateLimitService) handleGatewayProviderRejection(ctx context.Context, account *Account, model string, status int, body []byte, reason GatewayFailureReason) {
	if s == nil || account == nil || ctx == nil || ctx.Err() != nil || isChannelMonitorProbe(ctx) ||
		!account.ShouldHandleErrorCode(status) || reason == GatewayFailureReasonContentPolicy {
		return
	}
	// Explicit account rules win. Pool mode's default optimistic handling
	// applies to ambiguous failures, while these errors identify a credential
	// or a model that cannot succeed immediately.
	ruleCtx := withTempUnschedulableModel(ctx, []string{model})
	if !account.IsCustomErrorCodesEnabled() && tempUnschedRulesApply(account, status, body, model) &&
		s.tryTempUnschedulable(ruleCtx, account, status, body, model) {
		return
	}
	repo, ok := s.accountRepo.(gatewayProviderCooldownRepository)
	if !ok {
		return
	}
	persistCtx, cancel := context.WithTimeout(ctx, openAIAccountStateUpdateTimeout)
	defer cancel()
	// The scheduler updates last_used in a side cache, so the dispatch
	// snapshot's updated_at can be stale even when its credentials are valid.
	// Reload only after a confirmed rejection, then compare the credentials
	// and route before using the current DB revision for the conditional write.
	current, err := s.accountRepo.GetByID(persistCtx, account.ID)
	if err != nil {
		slog.Warn("gateway_provider_cooldown_account_read_failed", "account_id", account.ID, "error", err)
		return
	}
	if current == nil || !current.Schedulable || current.Status != StatusActive ||
		current.Platform != account.Platform || current.Type != account.Type ||
		!reflect.DeepEqual(current.Credentials, account.Credentials) || !reflect.DeepEqual(current.ProxyID, account.ProxyID) {
		return
	}
	now := time.Now()
	switch reason {
	case GatewayFailureReasonUpstreamModel:
		modelKey := strings.TrimSpace(model)
		if modelKey == "" || current.getRateLimitRemainingForKey(modelKey) > 0 {
			return
		}
		err = repo.SetGatewayModelCooldown(persistCtx, account.ID, current.UpdatedAt, modelKey, now.Add(gatewayModelCooldown), string(GatewayFailureReasonUpstreamModel))
	case GatewayFailureReasonUpstreamKey, GatewayFailureReasonUpstreamBalance:
		duration := gatewayBalanceCooldown
		if reason == GatewayFailureReasonUpstreamKey {
			duration = gatewayAPIKeyCooldown
		}
		err = repo.SetGatewayAccountCooldown(persistCtx, account.ID, current.UpdatedAt, now.Add(duration),
			BuildTempUnschedReasonPayload(string(reason), gatewayProviderCooldownMessage(reason)))
	}
	if err != nil {
		slog.Warn("gateway_provider_cooldown_failed", "account_id", account.ID, "reason", reason, "error", err)
		return
	}
	slog.Debug("gateway_provider_rejection", "account_id", account.ID, "reason", reason,
		"provider_fingerprint", gatewayProviderFingerprint(account))
}

type gatewayCooldownCredentialIdentity struct {
	platform      string
	kind          string
	protocol      string
	baseURL       string
	anthropicBase string
	chatBase      string
	responsesBase string
	apiKey        string
	accessToken   string
}

func gatewayCooldownIdentity(account *Account) gatewayCooldownCredentialIdentity {
	return gatewayCooldownCredentialIdentity{
		platform:      account.Platform,
		kind:          account.Type,
		protocol:      account.GetAPIProtocol(),
		baseURL:       strings.TrimRight(strings.TrimSpace(account.GetCredential("base_url")), "/"),
		anthropicBase: account.GetCNProtocolBaseURL(APIProtocolAnthropic),
		chatBase:      account.GetCNProtocolBaseURL(APIProtocolChatCompletions),
		responsesBase: account.GetCNProtocolBaseURL(APIProtocolResponses),
		apiKey:        account.GetCredential("api_key"),
		accessToken:   account.GetCredential("access_token"),
	}
}

func isGatewayAccountCooldown(rawReason string) bool {
	value, ok := parseTempUnschedReasonPayload(rawReason)
	return ok && (value.Source == string(GatewayFailureReasonUpstreamBalance) || value.Source == string(GatewayFailureReasonUpstreamKey))
}

// gatewayMappedModelCooldownRemaining resolves the model that native Claude
// forwarding would send for this group's alias. A cooldown recorded for this
// target does not affect another group whose alias resolves to a different model.
func (s *GatewayService) gatewayMappedModelCooldownRemaining(ctx context.Context, groupID *int64, account *Account, requestedModel string) time.Duration {
	if account == nil || account.Platform != PlatformAnthropic || requestedModel == "" {
		return 0
	}
	limits, _ := account.Extra[modelRateLimitsKey].(map[string]any)
	if len(limits) == 0 {
		return 0
	}
	mapped := s.resolveAnthropicSchedulingModel(ctx, groupID, account, requestedModel)
	if account.modelRateLimitReason(mapped) != string(GatewayFailureReasonUpstreamModel) {
		return 0
	}
	return account.getRateLimitRemainingForKey(mapped)
}

// Both cooldown admission and adaptive ranking use the model name sent to
// the Anthropic upstream for this group and account.
func (s *GatewayService) resolveAnthropicSchedulingModel(ctx context.Context, groupID *int64, account *Account, requestedModel string) string {
	mapped := requestedModel
	if groupID != nil && s.channelService != nil {
		if GenericCompositePoolActive(ctx) {
			ctx = WithResolvedTargetPlatform(ctx, account.Platform)
		}
		mapped = s.channelService.ResolveChannelMapping(ctx, *groupID, requestedModel).MappedModel
	}
	switch account.Type {
	case AccountTypeAPIKey:
		mapped = account.GetMappedModel(mapped)
	case AccountTypeServiceAccount:
		if target, found := account.ResolveMappedModel(mapped); found {
			mapped = target
		} else {
			mapped = normalizeVertexAnthropicModelID(claude.NormalizeModelID(mapped))
		}
	default:
		mapped = claude.NormalizeModelID(mapped)
	}
	return mapped
}

func gatewayProviderCooldownMessage(reason GatewayFailureReason) string {
	if reason == GatewayFailureReasonUpstreamKey {
		return "The upstream API key was rejected"
	}
	return "The upstream account balance is exhausted"
}

// The fingerprint is advisory. A host can serve many independently funded
// credentials and a single rejection never cools down its other accounts.
func gatewayProviderFingerprint(account *Account) string {
	raw := account.GetCredential("base_url")
	if raw == "" {
		if account.Platform == PlatformAnthropic {
			raw = account.GetBaseURL()
		} else if account.IsOpenAICompatible() {
			raw = account.GetOpenAIBaseURL()
		}
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (parsed.Scheme == "https" && port == "443") || (parsed.Scheme == "http" && port == "80") {
		port = ""
	}
	digest := sha256.Sum256([]byte(parsed.Scheme + "|" + host + "|" + port + "|" + strings.TrimRight(parsed.EscapedPath(), "/")))
	return hex.EncodeToString(digest[:12])
}
