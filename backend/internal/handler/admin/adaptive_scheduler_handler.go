package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetAdaptiveScheduler(c *gin.Context) {
	response.Success(c, h.settingService.GetAdaptiveSchedulerStatus(c.Request.Context()))
}

func (h *SettingHandler) GetAdaptiveRouteStatus(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	status, err := h.opsService.AdaptiveRouteStatus(c.Request.Context(), h.settingService)
	if err != nil {
		response.Error(c, 503, "Route status unavailable")
		return
	}
	response.Success(c, status)
}

func (h *SettingHandler) UpdateAdaptiveScheduler(c *gin.Context) {
	var patch service.AdaptiveSchedulerPolicyUpdate
	if err := c.ShouldBindJSON(&patch); err != nil {
		response.BadRequest(c, "Invalid adaptive scheduler settings")
		return
	}
	status, err := h.settingService.UpdateAdaptiveSchedulerPolicy(c.Request.Context(), patch)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, status)
}
