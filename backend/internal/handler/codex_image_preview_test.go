package handler

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCodexPreviewContent(t *testing.T) {
	id := "imgjob_1234567890abcdef1234567890abcdef"
	owner := int64(11)
	const sample = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII="
	for _, tc := range []struct {
		name                    string
		user                    int64
		source, status, encoded string
		want                    int
	}{
		{"owner", 11, "codex", "completed", sample, http.StatusOK},
		{"anonymous", 0, "codex", "completed", sample, http.StatusUnauthorized},
		{"different user", 12, "codex", "completed", sample, http.StatusNotFound},
		{"other source", 11, "workbench", "completed", sample, http.StatusNotFound},
		{"pending", 11, "codex", "pending", sample, http.StatusNotFound},
		{"expired", 11, "codex", "completed", "", http.StatusGone},
		{"invalid MIME", 11, "codex", "completed", "PGh0bWw+", http.StatusBadGateway},
		{"invalid base64", 11, "codex", "completed", "!", http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := &service.ImageGenerationJob{JobID: id, UserID: &owner, Source: tc.source, Status: tc.status}
			store := &imageWorkbenchPayloadStore{}
			if tc.encoded != "" {
				store.saved = map[string]*service.ImageGenerationPayload{
					service.CodexPreviewRef(id): {CodexResult: &service.CodexImageResult{Base64: tc.encoded, OutputFormat: "png"}},
				}
			}
			h := &DedicatedImageHandler{repo: &imageWorkbenchRepo{jobs: []*service.ImageGenerationJob{job}}, payloads: store}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/user/image-workbench/codex/"+id+"/content", nil)
			c.Params = gin.Params{{Key: "id", Value: id}}
			if tc.user != 0 {
				setWorkbenchSubject(c, tc.user)
			}
			h.CodexPreviewContent(c)
			require.Equal(t, tc.want, rec.Code)
			require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
			require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			if tc.want == http.StatusOK {
				require.Equal(t, "image/png", rec.Header().Get("Content-Type"))
				require.Equal(t, sample, base64.StdEncoding.EncodeToString(rec.Body.Bytes()))
			} else {
				require.NotContains(t, rec.Body.String(), sample)
			}
		})
	}
}
