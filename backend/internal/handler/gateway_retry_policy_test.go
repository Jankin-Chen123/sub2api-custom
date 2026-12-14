//go:build unit

package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func gatewayRetryPoolAccounts() []*service.Account {
	accounts := []*service.Account{
		poolAnthropicAccount(88, 41011, 0),
		poolAnthropicAccount(117, 41011, 1),
		poolAnthropicAccount(116, 41011, 2),
	}
	for _, account := range accounts {
		account.Credentials["pool_mode"] = true
		account.Credentials["pool_mode_retry_count"] = 3
		account.Credentials["api_key"] = fmt.Sprintf("mock-provider-key-%d", account.ID)
	}
	return accounts
}

func gatewayRetryResponse(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestGatewayProviderBalanceRejectionCallsThreeIndependentCredentialsOnce(t *testing.T) {
	h := newCompositePoolMessagesHarness(t, gatewayRetryPoolAccounts())
	// With this higher cap, a status-only handler would hit the same
	// credential four times per account before switching (12 dispatches).
	h.handler.cfg.Gateway.MaxUpstreamAttempts = 12
	h.gwUpstream.countGatewayAttempts = true
	h.gwUpstream.respond = func(call compositePoolUpstreamCall, _ int) *http.Response {
		message := "insufficient balance"
		if call.AccountID == 117 {
			message = "insufficient account balance"
		}
		return gatewayRetryResponse(http.StatusForbidden, "application/json",
			fmt.Sprintf(`{"type":"error","error":{"type":"permission_error","message":%q}}`, message))
	}
	c, rec := h.newRequest(t, "/v1/messages", poolMessagesBody(), service.PlatformAnthropic)
	h.handler.Messages(c)

	calls := h.gwUpstream.snapshot()
	require.Len(t, calls, 3)
	seen := make(map[int64]string)
	for _, call := range calls {
		require.NotContains(t, seen, call.AccountID)
		seen[call.AccountID] = call.APIKeyHeader
	}
	require.Equal(t, map[int64]string{
		88: "mock-provider-key-88", 117: "mock-provider-key-117", 116: "mock-provider-key-116",
	}, seen)
	require.GreaterOrEqual(t, rec.Code, http.StatusInternalServerError)
	require.Empty(t, h.usageRepo.snapshot())
}

func TestGatewayRetryBudgetSpansForwardRetriesAndAccountSwitches(t *testing.T) {
	accounts := gatewayRetryPoolAccounts()
	accounts[0].Credentials["custom_error_codes_enabled"] = true
	accounts[0].Credentials["custom_error_codes"] = []any{float64(http.StatusForbidden)}
	accounts[0].Credentials["pool_mode_retry_status_codes"] = []any{float64(http.StatusTooManyRequests)}
	h := newCompositePoolMessagesHarness(t, accounts)
	h.handler.cfg.Gateway.MaxUpstreamAttempts = 4
	h.gwUpstream.countGatewayAttempts = true
	h.gwUpstream.respond = func(call compositePoolUpstreamCall, index int) *http.Response {
		switch {
		case call.AccountID == 88 && index == 0:
			return gatewayRetryResponse(http.StatusTooManyRequests, "application/json", `{"error":{"type":"rate_limit_error","message":"temporary limit"}}`)
		case call.AccountID == 88:
			return gatewayRetryResponse(http.StatusForbidden, "application/json", `{"error":{"type":"permission_error","message":"insufficient balance"}}`)
		default:
			// Generic 403 cannot be classified from an unrelated echo, so the
			// second account is retried until the shared cap is exhausted.
			return gatewayRetryResponse(http.StatusForbidden, "application/json", `{"error":{"type":"permission_error","message":"Forbidden"},"echo":{"message":"insufficient balance"}}`)
		}
	}
	c, rec := h.newRequest(t, "/v1/messages", poolMessagesBody(), service.PlatformAnthropic)
	h.handler.Messages(c)
	calls := h.gwUpstream.snapshot()
	require.Len(t, calls, 4)
	require.Equal(t, []int64{88, 88, 117, 117}, []int64{calls[0].AccountID, calls[1].AccountID, calls[2].AccountID, calls[3].AccountID})
	require.GreaterOrEqual(t, rec.Code, http.StatusInternalServerError)
	require.Empty(t, h.usageRepo.snapshot())
}

func TestGatewayProviderRejectionPreservesStreamAndCancellationGuards(t *testing.T) {
	const errorFrame = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"permission_error\",\"message\":\"insufficient account balance\"}}\n\n"
	for _, tc := range []struct {
		name        string
		firstBody   string
		cancel      bool
		passthrough bool
		wantCalls   int
	}{
		{name: "before model output", firstBody: errorFrame, wantCalls: 2},
		{name: "passthrough before model output", firstBody: errorFrame, passthrough: true, wantCalls: 2},
		{name: "after model output", firstBody: partialMessageStartSSE + errorFrame, wantCalls: 1},
		{name: "passthrough after model output", firstBody: partialMessageStartSSE + errorFrame, passthrough: true, wantCalls: 1},
		{name: "cancelled while the detached attempt fails", firstBody: errorFrame, cancel: true, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accounts := gatewayRetryPoolAccounts()
			if tc.passthrough {
				accounts[0].Extra = map[string]any{"anthropic_passthrough": true}
			}
			h := newCompositePoolMessagesHarness(t, accounts)
			h.gwUpstream.countGatewayAttempts = true
			body := strings.Replace(poolMessagesBody(), "\"stream\":false", "\"stream\":true", 1)
			c, rec := h.newRequest(t, "/v1/messages", body, service.PlatformAnthropic)
			ctx, cancel := context.WithCancel(c.Request.Context())
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
			h.gwUpstream.respond = func(_ compositePoolUpstreamCall, index int) *http.Response {
				if index == 0 {
					if tc.cancel {
						cancel()
					}
					return gatewayRetryResponse(http.StatusOK, "text/event-stream", tc.firstBody)
				}
				return gatewayRetryResponse(http.StatusOK, "text/event-stream",
					partialMessageStartSSE+"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			}

			h.handler.Messages(c)

			require.Len(t, h.gwUpstream.snapshot(), tc.wantCalls)
			if tc.cancel {
				require.Empty(t, rec.Body.String())
				return
			}
			require.Equal(t, 1, strings.Count(rec.Body.String(), "event: message_start"))
			require.NotContains(t, rec.Body.String(), "insufficient account balance")
			if tc.passthrough && tc.wantCalls == 1 {
				logs := h.usageRepo.snapshot()
				require.Len(t, logs, 1)
				require.EqualValues(t, 88, logs[0].AccountID)
				require.Equal(t, 10, logs[0].InputTokens)
			}
		})
	}
}

func TestGatewayProviderContentPolicyDoesNotRotateToHealthyPeer(t *testing.T) {
	h := newCompositePoolMessagesHarness(t, gatewayRetryPoolAccounts())
	h.gwUpstream.countGatewayAttempts = true
	h.gwUpstream.respond = func(_ compositePoolUpstreamCall, index int) *http.Response {
		if index > 0 {
			return anthropicMessagesOKResponse()
		}
		return gatewayRetryResponse(http.StatusForbidden, "application/json",
			`{"error":{"type":"permission_error","code":"content_policy_violation","message":"private provider review"}}`)
	}
	c, rec := h.newRequest(t, "/v1/messages", poolMessagesBody(), service.PlatformAnthropic)
	h.handler.Messages(c)

	require.Len(t, h.gwUpstream.snapshot(), 1)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "content_policy_violation")
	require.NotContains(t, rec.Body.String(), "private provider review")
	require.Empty(t, h.usageRepo.snapshot())
}
