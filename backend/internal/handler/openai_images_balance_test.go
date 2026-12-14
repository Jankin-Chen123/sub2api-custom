//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIImagesProviderBalanceExhaustionIsServiceUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, streamStarted := range []bool{false, true} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
		(&OpenAIGatewayHandler{}).handleFailoverExhausted(c, &service.UpstreamFailoverError{
			StatusCode:       http.StatusBadGateway,
			Reason:           service.OpenAIImagesInsufficientBalanceReason,
			ClientStatusCode: http.StatusPaymentRequired,
			ClientMessage:    service.OpenAIImagesInsufficientBalanceMessage,
			ResponseHeaders:  http.Header{"Retry-After": []string{"23"}, "X-Request-Id": []string{"req-images-balance"}},
		}, streamStarted)
		// A provider balance failure does not carry a downstream rate-limit cooldown.
		require.Empty(t, recorder.Header().Get("Retry-After"))

		if streamStarted {
			require.Contains(t, recorder.Body.String(), "服务暂时不可用，请稍后重试。")
			require.NotContains(t, recorder.Body.String(), "insufficient_balance")
		} else {
			require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
			require.Equal(t, "api_error", gjson.GetBytes(recorder.Body.Bytes(), "error.type").String())
			require.NotContains(t, recorder.Body.String(), "insufficient_balance")
		}
	}
}
