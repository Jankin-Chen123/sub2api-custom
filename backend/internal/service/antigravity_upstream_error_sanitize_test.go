//go:build unit

package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/publicerror"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAntigravityPublicGeminiErrorDiscardsPoolIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tt := range []struct {
		name           string
		upstreamStatus int
		upstreamBody   string
		wantStatus     int
		wantBody       string
	}{
		{
			name:           "provider permission denial",
			upstreamStatus: http.StatusForbidden,
			upstreamBody:   `{"error":{"code":403,"message":"Permission denied on resource project projects/123456789; caller pool-sa@my-gcp-proj.iam.gserviceaccount.com","status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","metadata":{"consumer":"projects/123456789","service":"cloudcode-pa.googleapis.com"}}]}}`,
			wantStatus:     http.StatusBadGateway,
			wantBody:       `{"error":{"code":502,"status":"UNAVAILABLE","message":"` + publicerror.Unavailable + `"}}`,
		},
		{
			name:           "plain-text rate limit",
			upstreamStatus: http.StatusTooManyRequests,
			upstreamBody:   "quota exceeded for consumer 987654321 sa@x.iam.gserviceaccount.com",
			wantStatus:     http.StatusTooManyRequests,
			wantBody:       `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"` + publicerror.RateLimited + `"}}`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			publicerror.Write(c, publicerror.Gemini, publicerror.Upstream(tt.upstreamStatus, []byte(tt.upstreamBody)))
			require.Equal(t, tt.wantStatus, rec.Code)
			require.JSONEq(t, tt.wantBody, rec.Body.String())
		})
	}
}
