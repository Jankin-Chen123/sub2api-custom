// Package publicerror presents gateway errors without exposing private diagnostics.
package publicerror

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/googleapi"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	Unavailable = "服务暂时不可用，请稍后重试。"
	Internal    = "服务处理请求时发生错误，请稍后重试。"
	Invalid     = "请求参数无效，请检查接口要求后重试。"
	RateLimited = "请求暂时受限，请稍后重试。"
)

// Error contains only client-visible fields. Upstream and Local build it with
// predetermined messages instead of carrying diagnostic text into a response.
type Error struct {
	Status  int
	Type    string
	Code    string
	Param   string
	Message string

	diagnostic string
}

type Protocol uint8

const (
	OpenAI Protocol = iota
	Anthropic
	Gemini
)

func ForPath(path string) Protocol {
	switch {
	case path == "/v1beta" || strings.HasPrefix(path, "/v1beta/"),
		path == "/antigravity/v1beta" || strings.HasPrefix(path, "/antigravity/v1beta/"):
		return Gemini
	case strings.HasSuffix(path, "/messages"), strings.Contains(path, "/messages/"):
		return Anthropic
	default:
		return OpenAI
	}
}

func ForRequest(c *gin.Context) Protocol {
	if path := c.FullPath(); path != "" {
		return ForPath(path)
	}
	if c.Request != nil && c.Request.URL != nil {
		return ForPath(c.Request.URL.Path)
	}
	return OpenAI
}

// Local normalizes an error raised by the gateway. Unknown machine identifiers
// and diagnostic text are excluded from the public representation.
func Local(status int, errType, code, diagnostic string) Error {
	message := localMessage(status, errType, code, diagnostic)
	code = publicCode(code)
	switch errType {
	case "invalid_request_error", "authentication_error", "permission_error", "not_found_error",
		"request_too_large", "rate_limit_error", "api_error", "server_error", "overloaded_error",
		"insufficient_quota", "billing_error":
	default:
		if code == "" {
			code = publicCode(errType)
		}
		errType = DefaultType(status)
	}
	return Error{Status: status, Type: errType, Code: code, Message: message, diagnostic: diagnostic}
}

func publicCode(code string) string {
	switch code {
	case "upstream_error":
		return "server_error"
	case "upstream_http2_stream_error", "upstream_stream_read_error", "upstream_stream_truncated":
		return "stream_read_error"
	case "image_upstream_timeout":
		return "image_generation_timeout"
	case "image_upstream_rejected", "image_endpoint_invalid", "image_adapter_unavailable":
		return "image_generation_failed"
	case "INTERNAL_ERROR", "SUBSCRIPTION_MAINTENANCE_FAILED", "server_error", "api_error",
		"authentication_error", "permission_error", "not_found_error", "invalid_request_error",
		"invalid_request", "rate_limit_error", "invalid_parameter", "invalid_type", "invalid_value",
		"missing_required_parameter", "unsupported_parameter", "unknown_parameter", "unsupported_value",
		"policy_violation", "security_audit_unavailable", "moderation_blocked", "request_blocked",
		"image_prompt_too_long", "image_submission_unknown", "image_generation_timeout",
		"image_reference_download_failed", "image_reference_download_timeout", "image_reference_url_invalid",
		"INVALID_BATCH_PROMPT", "BATCH_IMAGE_INVALID_ITEMS", "BATCH_IMAGE_JOB_NOT_FOUND",
		"image_request_invalid", "image_result_payload_missing", "image_storage_failed",
		"image_idempotency_conflict", "invalid_image_prompt", "invalid_image_size", "invalid_image_model",
		"invalid_content_type", "service_unavailable", "timeout", "server_overloaded",
		"client_disconnected", "malformed_function_call", "response_too_large", "stream_read_error", "stream_timeout":
		return code
	}
	if messagesByCode[code] != "" {
		return code
	}
	return ""
}

// LocalParameterError attaches a canonical request field to a local validation error.
func LocalParameterError(status int, param, diagnostic string) Error {
	e := Local(status, "invalid_request_error", "", diagnostic)
	e.Param = SafeParam(param)
	if e.Param != "" && e.Message == Invalid {
		e.Message = "请检查请求字段 " + e.Param + " 的格式和值。"
	}
	return e
}

func ConflictingField(field string) Error {
	e := Local(http.StatusBadRequest, "invalid_request_error", "duplicate_request_field", "")
	e.Param = SafeParam(field)
	if e.Param != "" {
		e.Message = "请求字段 " + e.Param + " 重复声明，请移除重复字段。"
	}
	return e
}

// WebSocketCloseReason converts a gateway exit reason without changing the
// standard WebSocket close status.
func WebSocketCloseReason(status coderws.StatusCode, reason string) string {
	switch status {
	case coderws.StatusNormalClosure, coderws.StatusGoingAway:
		return ""
	case coderws.StatusTryAgainLater:
		switch reason {
		case "too many concurrent requests, please retry later":
			return messagesByCode["gateway_concurrency_limit"]
		case "account is no longer eligible for this connection, please reconnect", "websocket ingress capacity lease lost; please reconnect":
			return "当前连接暂不可用，请重新建立 WebSocket 连接。"
		}
		return localMessage(http.StatusServiceUnavailable, "", "", reason)
	case coderws.StatusPolicyViolation, coderws.StatusUnsupportedData, coderws.StatusInvalidFramePayloadData, coderws.StatusCode(4403):
		message := localMessage(http.StatusBadRequest, "invalid_request_error", reason, reason)
		// A control frame has 125 bytes, including the two-byte close status.
		if len(message) > 123 {
			return Invalid
		}
		return message
	case coderws.StatusMessageTooBig:
		return messagesByCode["request_too_large"]
	default:
		return Unavailable
	}
}

func DefaultType(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case 529:
		return "overloaded_error"
	default:
		if status >= 400 && status < 500 {
			return "invalid_request_error"
		}
		return "api_error"
	}
}

// Object is the inner object used by OpenAI-compatible error responses.
func (e Error) Object() gin.H {
	object := gin.H{"type": e.Type, "message": e.Message}
	if e.Code != "" {
		object["code"] = e.Code
	}
	if e.Param != "" {
		object["param"] = e.Param
	}
	return object
}

func (e Error) Envelope(protocol Protocol) gin.H {
	switch protocol {
	case Gemini:
		status := googleapi.HTTPStatusToGoogleStatus(e.Status)
		switch e.Status {
		case http.StatusRequestEntityTooLarge:
			status = "INVALID_ARGUMENT"
		case http.StatusConflict:
			status = "ABORTED"
		case http.StatusBadGateway, http.StatusServiceUnavailable, 529:
			status = "UNAVAILABLE"
		case http.StatusGatewayTimeout:
			status = "DEADLINE_EXCEEDED"
		}
		return gin.H{"error": gin.H{"code": e.Status, "status": status, "message": e.Message}}
	case Anthropic:
		object := e.Object()
		if !isAnthropicType(e.Type) {
			object["type"] = DefaultType(e.Status)
			if e.Code == "" && e.Type != "" && e.Type != "upstream_error" && e.Type != "server_error" {
				object["code"] = e.Type
			}
		}
		delete(object, "param")
		return gin.H{"type": "error", "error": object}
	default:
		return gin.H{"error": e.Object()}
	}
}

func isAnthropicType(errType string) bool {
	switch errType {
	case "invalid_request_error", "authentication_error", "billing_error", "permission_error",
		"not_found_error", "request_too_large", "rate_limit_error", "api_error", "overloaded_error":
		return true
	default:
		return false
	}
}

const diagnosticKey = "public_error_diagnostic"

func Write(c *gin.Context, protocol Protocol, e Error) {
	if requestID := RequestID(c, ""); requestID != "" && !c.Writer.Written() {
		c.Header("X-Request-ID", requestID)
		c.Header("X-Client-Request-ID", requestID)
		c.Writer.Header().Del("WWW-Authenticate")
		c.Writer.Header().Del("Location")
	}
	if e.diagnostic != "" {
		c.Set(diagnosticKey, e.diagnostic)
	}
	c.JSON(e.Status, e.Envelope(protocol))
}

// RequestID prefers the gateway-generated correlation ID over the value
// received from an upstream service.
func RequestID(c *gin.Context, fallback string) string {
	if c != nil && c.Request != nil {
		if id, _ := c.Request.Context().Value(ctxkey.ClientRequestID).(string); id != "" {
			return id
		}
	}
	return fallback
}

// Diagnostic returns the original gateway message for operations attribution.
func Diagnostic(c *gin.Context) string {
	return c.GetString(diagnosticKey)
}

// Upstream classifies an untrusted upstream error. Only protocol-defined
// identifiers and canonical request parameter names may reach the client.
func Upstream(status int, body []byte) Error {
	detail := gjson.GetBytes(body, "response.error")
	if !detail.IsObject() {
		detail = gjson.GetBytes(body, "error")
	}
	if !detail.IsObject() {
		detail = gjson.ParseBytes(body)
	}
	if !isProviderState(detail.Get("code").Str) && !isProviderState(detail.Get("type").Str) {
		switch {
		case (status == http.StatusBadRequest || status == 0) && missingJSONObjectHint(detail.Get("message").Str):
			e := fromDetail(http.StatusBadRequest, detail)
			e.Message = jsonObjectHint
			return e
		case contextLengthFailure(status, detail):
			return clientError(clientStatus(status), "context_length_exceeded", SafeParam(detail.Get("param").Str))
		case status == http.StatusBadRequest && strings.EqualFold(strings.TrimSpace(detail.Get("message").Str), "cached content is too small"):
			return Error{Status: status, Type: "invalid_request_error", Message: "缓存内容太短，请增加输入内容后重试。"}
		case status == http.StatusBadRequest && strings.EqualFold(strings.TrimSpace(detail.Get("message").Str), "invalid page token"):
			return Error{Status: status, Type: "invalid_request_error", Message: "pageToken 无效，请使用前一页提供的分页标记。"}
		}
	}
	return fromDetail(status, detail)
}

// ForRule retains a configured error status where it does not present an
// upstream credential or billing failure as the caller's own.
func ForRule(originalStatus, configuredStatus int, body []byte) Error {
	e := Upstream(originalStatus, body)
	if configuredStatus == originalStatus || configuredStatus < 400 || configuredStatus > 599 || (e.Status == http.StatusServiceUnavailable && configuredStatus < 500) {
		return e
	}
	switch configuredStatus {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden:
		return e
	default:
		e.Status = configuredStatus
		return e
	}
}

func contextLengthFailure(status int, detail gjson.Result) bool {
	switch status {
	case 0, http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity,
		http.StatusBadGateway, http.StatusServiceUnavailable:
	default:
		return false
	}
	switch detail.Get("code").Str {
	case "context_length_exceeded", "context_too_large", "input_too_long", "max_tokens_exceeded":
		return true
	}
	message := strings.ToLower(strings.TrimSpace(detail.Get("message").Str))
	switch {
	case message == "prompt is too long", message == "prompt too long",
		strings.HasPrefix(message, "maximum context length exceeded"),
		strings.HasPrefix(message, "your input exceeds the context window"),
		strings.HasPrefix(message, "input exceeds the context window"),
		strings.HasPrefix(message, "context window exceeded"):
		return true
	default:
		return false
	}
}

func isProviderState(value string) bool {
	switch value {
	case "insufficient_quota", "insufficient_balance", "insufficient_account_balance", "billing_hard_limit_reached",
		"credit_balance_too_low", "payment_required", "invalid_api_key", "api_key_invalid", "api_key_revoked",
		"account_deactivated", "account_disabled", "account_suspended", "workspace_suspended", "quota_exceeded":
		return true
	default:
		return false
	}
}

func fromDetail(status int, detail gjson.Result) Error {
	code := strings.ToLower(strings.TrimSpace(detail.Get("code").Str))
	if isProviderState(code) || isProviderState(detail.Get("type").Str) {
		return Error{Status: http.StatusServiceUnavailable, Type: "api_error", Code: "server_error", Message: Unavailable}
	}
	param := SafeParam(detail.Get("param").Str)
	errType := detail.Get("type").Str
	if status == http.StatusRequestEntityTooLarge {
		return clientError(status, "request_too_large", "")
	}
	for _, marker := range []string{code, errType, detail.Get("reason").Str, detail.Get("reason_code").Str} {
		switch marker {
		case "cyber_policy", "misalignment_policy_violation", "moderation_blocked":
			return clientError(clientStatus(status), marker, "")
		case "content_policy_violation", "content_filter", "content_policy", "content_moderation", "content_filtered",
			"content_filter_error", "cyber_policy_violation", "prompt_blocked", "safety_violation", "new_sensitive":
			return clientError(clientStatus(status), "content_policy_violation", "")
		}
	}
	if status == 0 || status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
		switch code {
		case "context_length_exceeded", "input_too_long", "max_tokens_exceeded", "context_too_large":
			return clientError(clientStatus(status), "context_length_exceeded", param)
		case "request_too_large", "payload_too_large", "request_body_too_large":
			return clientError(http.StatusRequestEntityTooLarge, "request_too_large", "")
		case "invalid_request_error", "invalid_value", "unknown_parameter", "invalid_type", "invalid_json",
			"invalid_parameter", "missing_required_parameter", "unsupported_parameter", "unsupported_value",
			"invalid_input", "invalid_prompt", "invalid_json_schema", "invalid_request", "invalid_tool_arguments", "invalid_function_parameters",
			"invalid_encrypted_content", "unsupported_image", "image_generation_user_error", "model_specific_rejection",
			"invalid_image", "invalid_image_format", "invalid_image_url", "image_parse_error",
			"image_invalid_size", "invalid_size", "image_too_large", "unsupported_file", "invalid_file",
			"previous_response_not_found", "previous_response_id_not_found", "invalid_previous_response_id",
			"model_not_found":
			return clientError(clientStatus(status), code, param)
		}
		if errType == "invalid_request_error" {
			if param != "" {
				return clientError(clientStatus(status), "invalid_parameter", param)
			}
			return clientError(clientStatus(status), "", "")
		}
	}
	switch code {
	case "response_too_large":
		return Error{Status: http.StatusBadGateway, Type: "api_error", Code: code, Message: Unavailable}
	case "server_overloaded", "server_is_overloaded", "slow_down":
		return Error{Status: http.StatusServiceUnavailable, Type: "api_error", Code: "server_error", Message: Unavailable}
	case "rate_limit_exceeded", "rate_limit_error", "usage_limit_reached":
		if status == 0 || status == http.StatusBadRequest {
			return clientError(http.StatusTooManyRequests, "rate_limit_exceeded", "")
		}
	}
	if status == 0 {
		switch errType {
		case "rate_limit_error":
			return clientError(http.StatusTooManyRequests, "rate_limit_exceeded", "")
		case "overloaded_error":
			return Error{Status: http.StatusServiceUnavailable, Type: "overloaded_error", Code: "server_error", Message: Unavailable}
		}
	}
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return clientError(status, "", "")
	case http.StatusTooManyRequests:
		if code == "image_rate_limit" {
			return clientError(status, code, "")
		}
		return clientError(status, "rate_limit_exceeded", "")
	case http.StatusServiceUnavailable, 529:
		return Error{Status: http.StatusServiceUnavailable, Type: "api_error", Code: "server_error", Message: Unavailable}
	case http.StatusGatewayTimeout:
		return Error{Status: status, Type: "api_error", Message: localMessage(status, "", "", "")}
	default:
		return Error{Status: http.StatusBadGateway, Type: "api_error", Code: "server_error", Message: Unavailable}
	}
}

func clientStatus(status int) int {
	if status == 0 {
		return http.StatusBadRequest
	}
	return status
}

func clientError(status int, code, param string) Error {
	typ := "invalid_request_error"
	if status == http.StatusTooManyRequests {
		typ = "rate_limit_error"
	}
	message := messagesByCode[code]
	if message == "" {
		message = localMessage(status, typ, code, "")
	}
	if message == Invalid && param != "" {
		message = "请检查请求字段 " + param + " 的格式和值。"
	}
	return Error{Status: status, Type: typ, Code: code, Param: param, Message: message}
}

var parameterToken = regexp.MustCompile(`[a-z_]+|\[[0-9]{1,4}\]|\.`)

// Keep only protocol names. Length checks and a character regex alone would
// still expose arbitrary account identifiers encoded as valid field paths.
func SafeParam(param string) string {
	if strings.EqualFold(param, "Content-Type") {
		return "Content-Type"
	}
	param = strings.ToLower(param)
	if len(param) == 0 || len(param) > 100 {
		return ""
	}
	tokens := parameterToken.FindAllStringIndex(param, -1)
	position := 0
	for i, token := range tokens {
		if token[0] != position {
			return ""
		}
		value := param[token[0]:token[1]]
		switch value[0] {
		case '.':
			if position == 0 || i+1 == len(tokens) || param[tokens[i+1][0]] == '[' || param[tokens[i+1][0]] == '.' {
				return ""
			}
		case '[':
			if position == 0 {
				return ""
			}
		default:
			if position != 0 && param[position-1] != '.' {
				return ""
			}
			if !publicParameterName(value) {
				return ""
			}
		}
		position = token[1]
	}
	if position != len(param) {
		return ""
	}
	return param
}

func publicParameterName(name string) bool {
	switch name {
	case "model", "messages", "input", "role", "content", "type", "text", "input_text",
		"tools", "tool_choice", "tool_calls", "function", "functions", "name", "arguments", "parameters",
		"max_tokens", "max_output_tokens", "max_completion_tokens", "temperature", "top_p", "stop",
		"reasoning", "reasoning_effort", "effort", "mode", "stream", "stream_options", "response_format", "format", "thinking", "session",
		"previous_response_id", "call_id", "item_reference", "instructions", "metadata", "service_tier", "encrypted_content",
		"image", "image_url", "size", "quality", "prompt", "file", "file_id", "output_format", "n", "parallel_tool_calls",
		"contents", "parts", "generation_config", "cached_content", "ttl":
		return true
	default:
		return false
	}
}
