package repository

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGatewayUpstreamDispatchBudgetCoversHTTPRedirectsAndNewRequests(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/model", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	ctx := service.WithGatewayUpstreamAttemptBudget(context.Background(), &config.Config{Gateway: config.GatewayConfig{MaxUpstreamAttempts: 3}})
	send := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/redirect", strings.NewReader("{}"))
		require.NoError(t, err)
		return doUpstreamRequest(server.Client(), req)
	}
	resp, err := send()
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.EqualValues(t, 2, calls.Load())

	_, err = send()
	var failover *service.UpstreamFailoverError
	require.ErrorAs(t, err, &failover)
	require.Equal(t, service.GatewayFailureReasonRetryBudget, failover.Reason)
	require.EqualValues(t, 3, calls.Load())
}
