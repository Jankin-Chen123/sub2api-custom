package handler

import (
	"encoding/base64"
	"errors"
	"net/http"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// CodexPreviewContent is a read-only, JWT-authenticated result viewer. A job
// ID in a conversation is not a credential and grants no access by itself.
func (h *DedicatedImageHandler) CodexPreviewContent(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		h.writeError(c, http.StatusUnauthorized, "authentication_error", "User not authenticated")
		return
	}
	ctx := c.Request.Context()
	job, err := h.repo.GetImageGenerationJobForUser(ctx, subject.UserID, c.Param("id"))
	if err != nil || job == nil || job.Source != service.ImageGenerationJobSourceCodex || job.Status != service.ImageGenerationJobStatusCompleted {
		h.writeError(c, http.StatusNotFound, "image_task_not_found", "image task not found")
		return
	}
	payload, err := h.payloads.Get(ctx, service.CodexPreviewRef(job.JobID))
	if errors.Is(err, service.ErrImageGenerationPayloadNotFound) {
		h.writeError(c, http.StatusGone, "image_preview_expired", "image preview expired")
		return
	}
	if err != nil || payload == nil || payload.CodexResult == nil {
		h.writeError(c, http.StatusServiceUnavailable, "image_storage_failed", "image preview unavailable")
		return
	}
	raw, err := base64.StdEncoding.DecodeString(payload.CodexResult.Base64)
	mimeType := http.DetectContentType(raw)
	if err != nil || (mimeType != "image/png" && mimeType != "image/jpeg" && mimeType != "image/webp") {
		h.writeError(c, http.StatusBadGateway, "image_storage_failed", "invalid image preview")
		return
	}
	c.Data(http.StatusOK, mimeType, raw)
}
