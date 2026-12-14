package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIGatewayService_APIKeyPassthrough_InvalidEncryptedContentPreservesStructured400(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const upstreamBody = `{
		"error": {
			"message": "The encrypted content gAAAAA_fake could not be verified. Reason: Encrypted content could not be decrypted or parsed.",
			"type": "invalid_request_error",
			"param": "input",
			"code": "invalid_encrypted_content",
			"internal_token": "sk-upstream-secret"
		},
		"debug": {"upstream": "secret-upstream.example"}
	}`

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))

	svc := &OpenAIGatewayService{
		cfg: &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}},
		httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: http.StatusBadRequest,
			Header: http.Header{
				"Content-Type":  []string{"application/json"},
				"Server":        []string{"secret-upstream-proxy"},
				"Set-Cookie":    []string{"admin_token=secret"},
				"X-Admin-Debug": []string{"internal-route"},
			},
			Body: io.NopCloser(strings.NewReader(upstreamBody)),
		}},
	}
	account := &Account{
		ID:          201,
		Name:        "azure-passthrough",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Concurrency: 1,
		Credentials: map[string]any{
			"api_key":  "sk-test",
			"base_url": "https://secret-upstream.example/openai/v1",
		},
		Extra:       map[string]any{"openai_passthrough": true},
		Status:      StatusActive,
		Schedulable: true,
	}

	_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.4","store":false,"input":[{"type":"reasoning","encrypted_content":"x"}]}`))

	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	body := rec.Body.String()
	require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
	require.Equal(t, "invalid_encrypted_content", gjson.Get(body, "error.code").String())
	require.Equal(t, "input", gjson.Get(body, "error.param").String())
	require.Contains(t, gjson.Get(body, "error.message").String(), "加密的上下文已失效，请移除相应内容或重新发送明文对话历史。")
	require.NotContains(t, body, "sk-upstream-secret")
	require.NotContains(t, body, "secret-upstream.example")
	require.False(t, gjson.Get(body, "debug").Exists())
	require.False(t, gjson.Get(body, "error.internal_token").Exists())
	require.Empty(t, rec.Header().Values("Server"))
	require.Empty(t, rec.Header().Values("Set-Cookie"))
	require.Empty(t, rec.Header().Values("X-Admin-Debug"))
}

func TestOpenAIGatewayService_APIKeyPassthrough_InvalidEncryptedContentRedactsUpstreamHostAndGuardsNon400(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("redacts configured base_url host inside allowlisted 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))

		svc := &OpenAIGatewayService{
			cfg: &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}},
			httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"error":{"message":"https://secret-upstream.example/v1?key=secret123 rejected encrypted content for sk-test-secret-key","type":"invalid_request_error","code":"invalid_encrypted_content","param":"input"}}`,
				)),
			}},
		}
		account := &Account{
			ID: 202, Name: "azure-redact", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test-secret-key", "base_url": "https://secret-upstream.example/openai/v1"},
			Extra:       map[string]any{"openai_passthrough": true}, Status: StatusActive, Schedulable: true,
		}

		_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.4","input":"hi"}`))
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		body := rec.Body.String()
		require.Equal(t, "invalid_encrypted_content", gjson.Get(body, "error.code").String())
		require.NotContains(t, body, "secret-upstream.example")
		require.NotContains(t, body, "secret123")
		require.NotContains(t, body, "sk-test-secret-key")
		require.Contains(t, gjson.Get(body, "error.message").String(), "加密的上下文已失效，请移除相应内容或重新发送明文对话历史。")
		require.Contains(t, gjson.Get(body, "error.message").String(), "加密的上下文已失效，请移除相应内容或重新发送明文对话历史。")
	})

	t.Run("non-400 status with invalid_encrypted_content stays sanitized", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))

		svc := &OpenAIGatewayService{
			cfg: &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}},
			httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusForbidden,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"error":{"message":"secret-upstream.example denied","type":"invalid_request_error","code":"invalid_encrypted_content"}}`,
				)),
			}},
		}
		account := &Account{
			ID: 203, Name: "azure-403", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://secret-upstream.example"},
			Extra:       map[string]any{"openai_passthrough": true}, Status: StatusActive, Schedulable: true,
		}

		_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.4","input":"hi"}`))
		require.Error(t, err)
		require.Equal(t, http.StatusBadGateway, rec.Code)
		body := rec.Body.String()
		require.Equal(t, "api_error", gjson.Get(body, "error.type").String())
		require.Equal(t, "服务暂时不可用，请稍后重试。", gjson.Get(body, "error.message").String())
		require.Equal(t, "server_error", gjson.Get(body, "error.code").String())
		require.NotContains(t, body, "secret-upstream.example")
	})
}

func TestOpenAIGatewayService_APIKeyPassthrough_AppliesErrorPassthroughRules(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("passthrough_body=true preserves structured type/code/param and honors skip_monitoring", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))

		ruleSvc := &ErrorPassthroughService{}
		ruleSvc.setLocalCache([]*model.ErrorPassthroughRule{
			{
				ID:              1,
				Name:            "openai-400-passthrough",
				Enabled:         true,
				Priority:        1,
				ErrorCodes:      []int{http.StatusBadRequest},
				Keywords:        []string{"previous_response_not_found"},
				MatchMode:       model.MatchModeAny,
				Platforms:       []string{PlatformOpenAI},
				PassthroughCode: true,
				PassthroughBody: true,
				SkipMonitoring:  true,
			},
		})
		BindErrorPassthroughService(c, ruleSvc)

		svc := &OpenAIGatewayService{
			cfg: &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}},
			httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusBadRequest,
				Header: http.Header{
					"Content-Type": []string{"application/json"},
					"Server":       []string{"internal-upstream"},
				},
				Body: io.NopCloser(strings.NewReader(
					`{"error":{"message":"Previous response not found.","type":"invalid_request_error","code":"previous_response_not_found","param":"previous_response_id","internal_secret":"drop-me"},"debug":{"x":1}}`,
				)),
			}},
		}
		account := &Account{
			ID: 204, Name: "openai-pt-rule", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://api.example.test"},
			Extra:       map[string]any{"openai_passthrough": true}, Status: StatusActive, Schedulable: true,
		}

		_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.4","input":"hi"}`))
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, rec.Code)

		body := rec.Body.String()
		require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
		require.Equal(t, "previous_response_not_found", gjson.Get(body, "error.code").String())
		require.Equal(t, "previous_response_id", gjson.Get(body, "error.param").String())
		require.Equal(t, "无法继续此对话，请重新连接并发送完整的对话历史。", gjson.Get(body, "error.message").String())
		require.False(t, gjson.Get(body, "error.internal_secret").Exists())
		require.False(t, gjson.Get(body, "debug").Exists())
		require.Empty(t, rec.Header().Values("Server"))
		skipVal, ok := c.Get(OpsSkipPassthroughKey)
		require.True(t, ok)
		require.Equal(t, true, skipVal)
	})

	t.Run("custom message rule overrides invalid_encrypted_content default", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))

		customStatus := http.StatusUnprocessableEntity
		customMsg := "Custom encrypted content error"
		ruleSvc := &ErrorPassthroughService{}
		ruleSvc.setLocalCache([]*model.ErrorPassthroughRule{
			{
				ID:              2,
				Name:            "override-encrypted",
				Enabled:         true,
				Priority:        1,
				ErrorCodes:      []int{http.StatusBadRequest},
				Keywords:        []string{"invalid_encrypted_content"},
				MatchMode:       model.MatchModeAny,
				Platforms:       []string{PlatformOpenAI},
				PassthroughCode: false,
				ResponseCode:    &customStatus,
				PassthroughBody: false,
				CustomMessage:   &customMsg,
			},
		})
		BindErrorPassthroughService(c, ruleSvc)

		svc := &OpenAIGatewayService{
			cfg: &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}},
			httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"error":{"message":"Encrypted content could not be decrypted","type":"invalid_request_error","code":"invalid_encrypted_content"}}`,
				)),
			}},
		}
		account := &Account{
			ID: 205, Name: "openai-pt-custom", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"openai_passthrough": true}, Status: StatusActive, Schedulable: true,
		}

		_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.4","input":"hi"}`))
		require.Error(t, err)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		body := rec.Body.String()
		require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
		require.Contains(t, gjson.Get(body, "error.message").String(), "加密的上下文已失效")
		require.Equal(t, "invalid_encrypted_content", gjson.Get(body, "error.code").String())
		require.NotContains(t, body, customMsg)
	})
}

func TestOpenAIGatewayService_APIKeyPassthrough_ContextWindowPreservesCodeAndCompactSSEBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("context_length_exceeded preserves error.code", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))

		svc := &OpenAIGatewayService{
			cfg: &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}},
			httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"error":{"message":"Your input exceeds the context window of this model.","type":"invalid_request_error","code":"context_length_exceeded","param":"input"}}`,
				)),
			}},
		}
		account := &Account{
			ID: 206, Name: "openai-pt-ctx", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"openai_passthrough": true}, Status: StatusActive, Schedulable: true,
		}

		_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.4","input":"hi"}`))
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		body := rec.Body.String()
		require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
		require.Equal(t, "context_length_exceeded", gjson.Get(body, "error.code").String())
		require.Equal(t, "input", gjson.Get(body, "error.param").String())
		require.Contains(t, gjson.Get(body, "error.message").String(), "输入超过模型的上下文长度限制，请缩短输入或压缩对话历史。")
	})

	t.Run("invalid_encrypted_content after compact keepalive emits response.failed SSE", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", bytes.NewReader(nil))
		MarkOpenAICompactClientStream(c)
		stop := StartOpenAICompactSSEKeepalive(c, keepaliveTestInterval)
		defer stop()
		waitForKeepaliveBeats()

		svc := &OpenAIGatewayService{
			cfg: &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}},
			httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"error":{"message":"The encrypted content could not be verified.","type":"invalid_request_error","code":"invalid_encrypted_content"}}`,
				)),
			}},
		}
		account := &Account{
			ID: 207, Name: "openai-pt-compact", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test"},
			Extra:       map[string]any{"openai_passthrough": true}, Status: StatusActive, Schedulable: true,
		}

		_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.4","input":"hi"}`))
		require.Error(t, err)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Contains(t, rec.Result().Header.Get("Content-Type"), "text/event-stream")
		events := parseCompactBridgeSSE(t, stripKeepaliveComments(rec.Body.String()))
		require.Len(t, events, 1)
		require.Equal(t, "response.failed", events[0][0])
		require.Contains(t, gjson.Get(events[0][1], "response.error.message").String(), "加密的上下文已失效，请移除相应内容或重新发送明文对话历史。")
		// 心跳已提交时 error.code 也必须保留，否则 compact 流上客户端仍无法识别该错误。
		require.Equal(t, "invalid_encrypted_content", gjson.Get(events[0][1], "response.error.code").String())
	})
}

// forwardOpenAIPassthroughErrorForTest 让透传账号收到给定的上游错误响应，返回写给客户端的结果。
func forwardOpenAIPassthroughErrorForTest(t *testing.T, c *gin.Context, upstreamStatus int, upstreamBody string, credentials map[string]any) {
	t.Helper()
	svc := &OpenAIGatewayService{
		cfg: &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}},
		httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: upstreamStatus,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(upstreamBody)),
		}},
	}
	account := &Account{
		ID: 301, Name: "openai-pt-hardening", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
		Credentials: credentials,
		Extra:       map[string]any{"openai_passthrough": true}, Status: StatusActive, Schedulable: true,
	}
	_, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-5.4","input":"hi"}`))
	require.Error(t, err)
}

func newOpenAIPassthroughErrorTestContext() (*httptest.ResponseRecorder, *gin.Context) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))
	return rec, c
}

func TestOpenAIGatewayService_APIKeyPassthrough_StructuredErrorHardening(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("case-folding characters next to the upstream host neither panic nor leak it", func(t *testing.T) {
		for name, prefix := range map[string]string{
			"grows":        "\u023a",
			"shrinks":      strings.Repeat("\u212a", 5),
			"invalid utf8": "\xff",
		} {
			t.Run(name, func(t *testing.T) {
				rec, c := newOpenAIPassthroughErrorTestContext()
				upstreamBody := `{"error":{"message":"` + prefix + ` h.example","type":"invalid_request_error","code":"context_length_exceeded","param":"input"}}`
				require.NotPanics(t, func() {
					forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest, upstreamBody,
						map[string]any{"api_key": "sk-test", "base_url": "https://h.example/v1"})
				})
				require.Equal(t, http.StatusBadRequest, rec.Code)
				body := rec.Body.String()
				require.NotContains(t, strings.ToLower(body), "h.example")
				require.Contains(t, gjson.Get(body, "error.message").String(), "输入超过模型的上下文长度限制，请缩短输入或压缩对话历史。")
				require.Equal(t, "context_length_exceeded", gjson.Get(body, "error.code").String())
			})
		}
	})

	t.Run("non-scalar type and param are dropped instead of forwarded as raw JSON", func(t *testing.T) {
		rec, c := newOpenAIPassthroughErrorTestContext()
		forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest,
			`{"error":{"message":"The encrypted content could not be verified.","type":{"internal_url":"http://10.0.0.1/admin"},"code":"invalid_encrypted_content","param":["internal_token","tok-abcdef"]}}`,
			map[string]any{"api_key": "sk-test"})
		require.Equal(t, http.StatusBadRequest, rec.Code)
		body := rec.Body.String()
		require.Equal(t, openAIUpstreamClientErrorFallbackType, gjson.Get(body, "error.type").String())
		require.Equal(t, "invalid_encrypted_content", gjson.Get(body, "error.code").String())
		require.False(t, gjson.Get(body, "error.param").Exists())
		require.NotContains(t, body, "10.0.0.1")
		require.NotContains(t, body, "internal_token")
		require.NotContains(t, body, "tok-abcdef")
	})

	t.Run("non-scalar code is not forwarded", func(t *testing.T) {
		rec, c := newOpenAIPassthroughErrorTestContext()
		forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest,
			`{"error":{"message":"Your input exceeds the context window of this model.","type":"invalid_request_error","code":{"internal_token":"tok-abcdef"}}}`,
			map[string]any{"api_key": "sk-test"})
		require.Equal(t, http.StatusBadRequest, rec.Code)
		body := rec.Body.String()
		require.Equal(t, "context_length_exceeded", gjson.Get(body, "error.code").String())
		require.NotContains(t, body, "tok-abcdef")
		require.NotContains(t, body, "internal_token")
		require.Contains(t, gjson.Get(body, "error.message").String(), "输入超过模型的上下文长度限制")
	})

	t.Run("oversized fields are dropped", func(t *testing.T) {
		rec, c := newOpenAIPassthroughErrorTestContext()
		oversized := strings.Repeat("p", 257)
		forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest,
			`{"error":{"message":"The encrypted content could not be verified.","type":"`+oversized+`","code":"invalid_encrypted_content","param":"`+oversized+`"}}`,
			map[string]any{"api_key": "sk-test"})
		require.Equal(t, http.StatusBadRequest, rec.Code)
		body := rec.Body.String()
		require.Equal(t, openAIUpstreamClientErrorFallbackType, gjson.Get(body, "error.type").String())
		require.False(t, gjson.Get(body, "error.param").Exists())
		require.NotContains(t, body, oversized)
	})

	t.Run("regex-safe account metadata is dropped", func(t *testing.T) {
		rec, c := newOpenAIPassthroughErrorTestContext()
		forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest,
			`{"error":{"message":"SECRET_TRACE","type":"private_pool_2","code":"account_pool_1234","param":"input[4].secret_token"}}`,
			map[string]any{"api_key": "sk-test"})
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.NotContains(t, rec.Body.String(), "SECRET_TRACE")
		require.NotContains(t, rec.Body.String(), "private_pool_2")
		require.NotContains(t, rec.Body.String(), "account_pool_1234")
		require.NotContains(t, rec.Body.String(), "secret_token")
	})

	t.Run("ordinary 400 that merely mentions invalid_encrypted_content stays sanitized", func(t *testing.T) {
		rec, c := newOpenAIPassthroughErrorTestContext()
		forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest,
			`{"error":{"message":"echoed user text: invalid_encrypted_content at secret-upstream.example","type":"invalid_request_error","code":"invalid_value","param":"input"}}`,
			map[string]any{"api_key": "sk-test", "base_url": "https://secret-upstream.example/v1"})
		require.Equal(t, http.StatusBadRequest, rec.Code)
		body := rec.Body.String()
		require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
		require.Equal(t, "请检查请求字段 input 的格式和值。", gjson.Get(body, "error.message").String())
		require.Equal(t, "invalid_value", gjson.Get(body, "error.code").String())
		require.Equal(t, "input", gjson.Get(body, "error.param").String())
		require.NotContains(t, body, "secret-upstream.example")
	})
}

func TestOpenAIGatewayService_APIKeyPassthrough_RuleWithoutCustomMessageSanitizesUpstreamMessage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	bindRule := func(c *gin.Context, customMessage *string) {
		ruleSvc := &ErrorPassthroughService{}
		ruleSvc.setLocalCache([]*model.ErrorPassthroughRule{{
			ID:              1,
			Name:            "openai-400-rule",
			Enabled:         true,
			Priority:        1,
			ErrorCodes:      []int{http.StatusBadRequest},
			MatchMode:       model.MatchModeAny,
			Platforms:       []string{PlatformOpenAI},
			PassthroughCode: true,
			PassthroughBody: false,
			CustomMessage:   customMessage,
		}})
		BindErrorPassthroughService(c, ruleSvc)
	}
	const upstreamBody = `{"error":{"message":"https://secret-upstream.example/v1?key=secret123 rejected request for sk-test-secret-key","type":"invalid_request_error","code":"invalid_value"}}`
	credentials := map[string]any{"api_key": "sk-test-secret-key", "base_url": "https://secret-upstream.example/v1"}

	t.Run("upstream message is redacted when the rule has no custom message", func(t *testing.T) {
		rec, c := newOpenAIPassthroughErrorTestContext()
		bindRule(c, nil)
		forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest, upstreamBody, credentials)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		body := rec.Body.String()
		require.Equal(t, "invalid_request_error", gjson.Get(body, "error.type").String())
		require.Equal(t, "invalid_value", gjson.Get(body, "error.code").String())
		require.NotContains(t, body, "secret-upstream.example")
		require.NotContains(t, body, "secret123")
		require.NotContains(t, body, "sk-test-secret-key")
		require.Equal(t, "请求参数无效，请检查接口要求后重试。", gjson.Get(body, "error.message").String())
	})

	t.Run("administrator custom message remains private", func(t *testing.T) {
		rec, c := newOpenAIPassthroughErrorTestContext()
		custom := "Contact support at secret-upstream.example"
		bindRule(c, &custom)
		forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest, upstreamBody, credentials)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "请求参数无效，请检查接口要求后重试。", gjson.Get(rec.Body.String(), "error.message").String())
		require.NotContains(t, rec.Body.String(), custom)
		require.NotContains(t, rec.Body.String(), "secret-upstream.example")
	})
}

// Codex 把 server_is_overloaded / slow_down 判为致命错误并终止会话，写进
// response.failed 前必须改写为可重试的错误码；其它上游 code 原样保留。
func TestOpenAIGatewayService_APIKeyPassthrough_CompactFailedRewritesCapacityShedCode(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for upstreamCode, wantCode := range map[string]string{
		"server_is_overloaded": openAICapacityShedRetryableClientCode,
		"slow_down":            openAICapacityShedRetryableClientCode,
		"SERVER_IS_OVERLOADED": openAICapacityShedRetryableClientCode,
		"rate_limit_exceeded":  "rate_limit_exceeded",
	} {
		t.Run(upstreamCode, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses/compact", bytes.NewReader(nil))
			MarkOpenAICompactClientStream(c)
			stop := StartOpenAICompactSSEKeepalive(c, keepaliveTestInterval)
			defer stop()
			waitForKeepaliveBeats()

			ruleSvc := &ErrorPassthroughService{}
			ruleSvc.setLocalCache([]*model.ErrorPassthroughRule{{
				ID: 1, Name: "openai-400-body", Enabled: true, Priority: 1,
				ErrorCodes: []int{http.StatusBadRequest}, MatchMode: model.MatchModeAny,
				Platforms: []string{PlatformOpenAI}, PassthroughCode: true, PassthroughBody: true,
			}})
			BindErrorPassthroughService(c, ruleSvc)

			forwardOpenAIPassthroughErrorForTest(t, c, http.StatusBadRequest,
				`{"error":{"message":"Selected model is at capacity.","type":"server_error","code":"`+upstreamCode+`"}}`,
				map[string]any{"api_key": "sk-test"})

			require.Equal(t, http.StatusOK, rec.Code)
			events := parseCompactBridgeSSE(t, stripKeepaliveComments(rec.Body.String()))
			require.Len(t, events, 1)
			require.Equal(t, "response.failed", events[0][0])
			require.Equal(t, wantCode, gjson.Get(events[0][1], "response.error.code").String())
			expectedMessage := "服务暂时不可用，请稍后重试。"
			if wantCode == "rate_limit_exceeded" {
				expectedMessage = "请求暂时受限，请稍后重试。"
			}
			require.Equal(t, expectedMessage, gjson.Get(events[0][1], "response.error.message").String())
		})
	}
}
