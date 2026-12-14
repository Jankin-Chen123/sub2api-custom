package publicerror

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestRewriteFailedResponseEvent(t *testing.T) {
	raw := []byte(`{"type":"response.failed","sequence_number":17,"unexpected":"sk-private","response":{"id":"resp_original","object":"response","created_at":8,"model":"private_route_model","status":"failed","output":[{"secret":"sk-private"}],"metadata":{"account":"provider_pool_47"},"error":{"code":"context_length_exceeded","type":"provider_pool_47","param":"input.secret_field","message":"https://private.example/v1 sk-private","misalignment":{"summary":"another session"}}}}`)
	publicID := ObserveResponseID([]byte(`{"type":"response.created","response":{"id":"resp_public"}}`), "", "")
	got, changed := RewriteEventWithResponse(raw, "", OpenAI, "client-facing-model", publicID)
	require.True(t, changed)
	require.Equal(t, "response.failed", gjson.GetBytes(got, "type").String())
	require.Equal(t, int64(17), gjson.GetBytes(got, "sequence_number").Int())
	require.Equal(t, "resp_public", gjson.GetBytes(got, "response.id").Str)
	require.NotContains(t, string(got), "resp_original")
	require.Equal(t, int64(8), gjson.GetBytes(got, "response.created_at").Int())
	require.Equal(t, "client-facing-model", gjson.GetBytes(got, "response.model").Str)
	require.Equal(t, "[]", gjson.GetBytes(got, "response.output").Raw)
	require.Equal(t, "context_length_exceeded", gjson.GetBytes(got, "response.error.code").Str)
	require.Regexp(t, `\p{Han}`, gjson.GetBytes(got, "response.error.message").Str)
	for _, secret := range []string{"provider_pool_47", "secret_field", "private.example", "sk-private", "misalignment", "private_route_model"} {
		require.NotContains(t, string(got), secret)
	}
	require.Contains(t, string(raw), "provider_pool_47")
}

func TestRewriteLeavesSuccessContentByteForByte(t *testing.T) {
	for _, source := range []string{
		`{"type":"response.output_text.delta","delta":"{\"type\":\"error\",\"message\":\"original text\"}"}`,
		`{"type":"response.function_call_arguments.delta","delta":"{\"code\":\"sk-private\"}"}`,
		`{"type":"response.completed","response":{"error":null,"output":[{"content":"original tool output"}]}}`,
		`{"choices":[{"delta":{"content":"unchanged"}}],"error":null}`,
	} {
		got, changed := RewriteEvent([]byte(source), "", OpenAI)
		require.False(t, changed, source)
		require.Equal(t, source, string(got))
	}
}

func TestRewriteWSAndGeminiLegacyErrorFrames(t *testing.T) {
	got, changed := RewriteEvent([]byte(`{"type":"error","event_id":"evt_provider_account_17","status":400,"error":{"code":"previous_response_not_found","message":"https://internal.example/private","provider_account":17}}`), "", OpenAI)
	require.True(t, changed)
	require.Equal(t, "error", gjson.GetBytes(got, "type").Str)
	require.Equal(t, "previous_response_not_found", gjson.GetBytes(got, "error.code").Str)
	require.NotContains(t, string(got), "provider_account")
	require.NotContains(t, string(got), "internal.example")

	got, changed = RewriteEvent([]byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"unknown secret","details":[{"quotaMetric":"vendor-acct-11"}]}}`), "", Gemini)
	require.True(t, changed)
	require.Equal(t, int64(429), gjson.GetBytes(got, "error.code").Int())
	require.Equal(t, "RESOURCE_EXHAUSTED", gjson.GetBytes(got, "error.status").Str)
	require.NotContains(t, string(got), "vendor-acct-11")
	require.NotContains(t, string(got), "unknown secret")
}
