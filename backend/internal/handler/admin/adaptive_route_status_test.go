//go:build unit

package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type routeAccounts struct {
	service.AccountRepository
	calls int
}

func (a *routeAccounts) ListAllWithFilters(context.Context, string, string, string, string, int64, string) ([]service.Account, error) {
	a.calls++
	return []service.Account{{ID: 1, Name: "Standard", Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI, Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "sk-test-only", "base_url": "https://user:private@example.com/v1?key=hidden", "model_mapping": map[string]any{"alias": "upstream-a"}}}}, nil
}

type routeObservations struct {
	service.OpsRepository
	unavailable bool
}

func (r *routeObservations) AdaptiveRouteEvidence(context.Context, time.Time, time.Time, int) ([]service.RouteEvidence, error) {
	if r.unavailable {
		return nil, errors.New("sensitive db error")
	}
	return []service.RouteEvidence{{AccountID: 1, Requested: "alias", Upstream: "upstream-a", Health: "healthy", Endpoint: "/v1/responses"}}, nil
}

func TestAdaptiveRouteStatusResponse(t *testing.T) {
	accounts := &routeAccounts{}
	observations := &routeObservations{unavailable: true}
	ops := service.NewOpsService(observations, nil, nil, accounts, nil, nil, nil, nil, nil, nil, nil)
	h := NewSettingHandler(service.NewSettingService(nil, nil), nil, nil, ops, nil, nil, nil)
	router := gin.New()
	router.GET("/status", h.GetAdaptiveRouteStatus)
	get := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/status", nil))
		return recorder
	}
	failed := get()
	require.Equal(t, 503, failed.Code)
	require.NotContains(t, failed.Body.String(), "sensitive")
	observations.unavailable = false
	for range 2 {
		w := get()
		require.Equal(t, 200, w.Code)
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		for _, value := range []string{"example.com", "Standard", "healthy", "upstream-a", "eligible"} {
			require.Contains(t, w.Body.String(), value)
		}
		for _, value := range []string{"sk-test-only", "private", "hidden", "credentials", "request_id"} {
			require.NotContains(t, w.Body.String(), value)
		}
	}
	require.Equal(t, 2, accounts.calls, "cache successes only")
}
