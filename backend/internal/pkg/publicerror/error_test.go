package publicerror

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestLocalProtocolErrors(t *testing.T) {
	tests := []struct {
		path     string
		status   int
		code     string
		wantType string
	}{
		{"/v1/responses", 401, "API_KEY_REQUIRED", "authentication_error"},
		{"/antigravity/v1/messages/count_tokens", 401, "API_KEY_REQUIRED", "authentication_error"},
		{"/v1/chat/completions", 429, "gateway_queue_full", "rate_limit_error"},
		{"/antigravity/v1beta/models/*modelAction", 429, "", "RESOURCE_EXHAUSTED"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			e := Local(tt.status, "", tt.code, "SECRET_RULE upstream.example API key sk-private")
			body, err := json.Marshal(e.Envelope(ForPath(tt.path)))
			require.NoError(t, err)
			require.NotContains(t, string(body), "SECRET_RULE")
			require.NotContains(t, string(body), "upstream.example")
			value := gjson.GetBytes(body, "error.message").Str
			require.Regexp(t, `\p{Han}`, value)
			switch ForPath(tt.path) {
			case Gemini:
				require.Equal(t, int64(tt.status), gjson.GetBytes(body, "error.code").Int())
				require.Equal(t, tt.wantType, gjson.GetBytes(body, "error.status").Str)
			case Anthropic:
				require.Equal(t, "error", gjson.GetBytes(body, "type").Str)
				fallthrough
			default:
				require.Equal(t, tt.wantType, gjson.GetBytes(body, "error.type").Str)
				require.Equal(t, tt.code, gjson.GetBytes(body, "error.code").Str)
			}
		})
	}
}

func TestUnknownLocalIdentifierCannotReachPublicError(t *testing.T) {
	e := Local(http.StatusBadGateway, "provider_pool_191", "tok_private_key", "insufficient balance")
	require.Equal(t, "api_error", e.Type)
	require.Empty(t, e.Code)
	require.Equal(t, Unavailable, e.Message)
}

func TestUpstreamClientInputsAndProviderFailures(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		payload    string
		wantStatus int
		wantCode   string
		wantParam  string
	}{
		{"context", 400, `{"error":{"type":"provider_pool_18","code":"context_length_exceeded","message":"http://secret.example sk-private","param":"input[8].tools[1].parameters"}}`, 400, "context_length_exceeded", "input[8].tools[1].parameters"},
		{"unknown type and safe-looking token", 400, `{"error":{"type":"provider_pool_18","code":"sk_private_key","param":"input[8].sk_private_key","message":"http://secret.example"}}`, 400, "", ""},
		{"known syntax type, unknown parameter", 400, `{"error":{"type":"invalid_request_error","code":"sk_private_key","param":"input[8].sk_private_key","message":"http://secret.example"}}`, 400, "", ""},
		{"provider quota", 429, `{"error":{"type":"insufficient_quota","code":"insufficient_quota","message":"insufficient balance sk-private"}}`, 503, "server_error", ""},
		{"provider key", 401, `{"error":{"type":"authentication_error","code":"invalid_api_key","message":"http://secret.example"}}`, 503, "server_error", ""},
		{"provider ambiguous", 403, `{"error":{"status":"PERMISSION_DENIED","details":[{"metadata":{"url":"http://secret.example"}}]}}`, 502, "server_error", ""},
		{"content policy", 403, `{"error":{"code":"content_policy_violation","message":"private policy details http://secret.example"}}`, 403, "content_policy_violation", ""},
		{"oversized request", 413, `<html>http://secret.example nginx private-pool</html>`, 413, "request_too_large", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := Upstream(tt.status, []byte(tt.payload))
			require.Equal(t, tt.wantStatus, e.Status)
			require.Equal(t, tt.wantCode, e.Code)
			require.Equal(t, tt.wantParam, e.Param)
			require.Regexp(t, `\p{Han}`, e.Message)
			body, err := json.Marshal(e.Envelope(OpenAI))
			require.NoError(t, err)
			for _, secret := range []string{"secret.example", "sk-private", "sk_private_key", "provider_pool_18", "余额不足", "private-pool", "details"} {
				require.NotContains(t, string(body), secret)
			}
		})
	}
}
