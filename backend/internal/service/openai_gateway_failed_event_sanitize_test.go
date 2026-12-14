//go:build unit

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/publicerror"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSanitizeOpenAIResponseFailedEventStripsSafetyReviewDetails(t *testing.T) {
	payload := []byte(`{"type":"response.failed","sequence_number":3,"response":{"id":"resp_1","status":"failed","error":{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"This request was blocked by our safety systems.","misalignment":{"detailed_explanation":"another user's private project summary","steer":{"message":"another user's private instruction"}}}}}`)

	out, changed := sanitizeOpenAIResponseFailedEventForClient(payload, "response.failed", false)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "response.error.misalignment").Exists())
	require.Equal(t, "misalignment_policy_violation", gjson.GetBytes(out, "response.error.code").String())
	require.Equal(t, "请求内容触发安全策略，请调整输入后重试。", gjson.GetBytes(out, "response.error.message").String())
	require.NotContains(t, string(out), "another user's private")
}

func TestSanitizeOpenAIErrorEventStripsSafetyReviewDetails(t *testing.T) {
	payload := []byte(`{"type":"error","sequence_number":3,"error":{"type":"invalid_request_error","code":"misalignment_policy_violation","message":"This request was blocked by our safety systems.","misalignment":{"detailed_explanation":"another user's private project summary"}}}`)

	out, changed := sanitizeOpenAIResponseFailedEventForClient(payload, "error", false)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "error.misalignment").Exists())
	require.Equal(t, "misalignment_policy_violation", gjson.GetBytes(out, "error.code").String())
	require.Equal(t, "请求内容触发安全策略，请调整输入后重试。", gjson.GetBytes(out, "error.message").String())
	require.NotContains(t, string(out), "another user's private")
}

func TestSanitizeOpenAIFailedEventWithoutReviewDetailsRemovesProviderText(t *testing.T) {
	payload := []byte(`{"type":"response.failed","response":{"status":"failed","error":{"type":"server_error","code":"upstream_error","message":"Upstream response failed"}}}`)

	out, changed := sanitizeOpenAIResponseFailedEventForClient(payload, "response.failed", false)
	require.True(t, changed)
	require.Equal(t, "server_error", gjson.GetBytes(out, "response.error.code").String())
	require.Equal(t, "服务暂时不可用，请稍后重试。", gjson.GetBytes(out, "response.error.message").String())
	require.NotContains(t, string(out), "Upstream response failed")
}

func TestSanitizeOpenAIFailedEventKeepsSuccessfulOutput(t *testing.T) {
	for _, in := range []string{
		`{"type":"response.output_text.delta","delta":"misalignment"}`,
		`{"type":"response.function_call_arguments.delta","delta":"{\"error\":\"misalignment\"}"}`,
		`not json misalignment`,
	} {
		out, changed := sanitizeOpenAIResponseFailedEventForClient([]byte(in), "", false)
		require.False(t, changed)
		require.Equal(t, in, string(out))
	}
}

func TestRewriteOpenAIFailedResponseStripsSafetyReviewDetails(t *testing.T) {
	failed := []byte(`{"id":"resp_1","status":"failed","error":{"code":"misalignment_policy_violation","message":"private reason","misalignment":{"x":1}}}`)
	out := publicerror.RewriteFailedResponse(failed)
	require.False(t, gjson.GetBytes(out, "error.misalignment").Exists())
	require.Equal(t, "misalignment_policy_violation", gjson.GetBytes(out, "error.code").String())
	require.Equal(t, "请求内容触发安全策略，请调整输入后重试。", gjson.GetBytes(out, "error.message").String())
	require.NotContains(t, string(out), "private reason")

	completed := `{"id":"resp_1","status":"completed","output":[{"text":"misalignment"}]}`
	require.Equal(t, completed, string(publicerror.RewriteFailedResponse([]byte(completed))))
}

// SSE data lines may omit "type"; the event: line names the event and the
// HTTP SSE path passes that resolved type in.
func TestSanitizeOpenAIFailedEventWithoutTypeFieldStripsSafetyReviewDetails(t *testing.T) {
	failed := []byte(`{"response":{"status":"failed","error":{"code":"misalignment_policy_violation","message":"blocked","misalignment":{"detailed_explanation":"another user's private project summary"}}}}`)
	out, changed := sanitizeOpenAIResponseFailedEventForClient(failed, "response.failed", false)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "response.error.misalignment").Exists())
	require.Equal(t, "请求内容触发安全策略，请调整输入后重试。", gjson.GetBytes(out, "response.error.message").String())

	errEvent := []byte(`{"error":{"code":"misalignment_policy_violation","message":"blocked","misalignment":{"detailed_explanation":"another user's private project summary"}}}`)
	out, changed = sanitizeOpenAIResponseFailedEventForClient(errEvent, "error", false)
	require.True(t, changed)
	require.False(t, gjson.GetBytes(out, "error.misalignment").Exists())
	require.NotContains(t, string(out), "another user's private")
}
