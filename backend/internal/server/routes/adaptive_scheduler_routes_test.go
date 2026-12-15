//go:build unit

package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAdaptiveSchedulerRouteRequiresAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	settings := service.NewSettingService(nil, nil)
	auth := middleware.NewAdminAuthMiddleware(nil, nil, settings, nil)
	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{
		Setting: adminhandler.NewSettingHandler(settings, nil, nil, nil, nil, nil, nil),
	}}
	next := func(c *gin.Context) { c.Next() }
	RegisterAdminRoutes(router.Group("/api/v1"), handlers, auth, middleware.AuditLogMiddleware(next), middleware.StepUpAuthMiddleware(next), nil, nil)

	for _, tc := range []struct{ method, suffix string }{{"GET", ""}, {"PUT", ""}, {"GET", "/status"}} {
		request := httptest.NewRequest(tc.method, "/api/v1/admin/settings/adaptive-scheduler"+tc.suffix, strings.NewReader("{}"))
		writer := httptest.NewRecorder()
		router.ServeHTTP(writer, request)
		require.Equal(t, http.StatusUnauthorized, writer.Code)
		require.NotContains(t, writer.Body.String(), "recent_decisions")
	}
}
