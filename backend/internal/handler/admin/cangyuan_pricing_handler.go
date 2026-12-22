package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetCangyuanRoutes(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	data, err := h.settingService.CangyuanRoutes(c.Request.Context())
	if err != nil {
		response.Error(c, 503, "cangyuan_read_failed")
		return
	}
	response.Success(c, data)
}

func (h *SettingHandler) SyncCangyuanRoutes(c *gin.Context) {
	var input struct {
		AccountID int64  `json:"account_id" binding:"required,gt=0"`
		UserID    int64  `json:"user_id"`
		Access    string `json:"access_token"`
	}
	c.Header("Cache-Control", "private, no-store")
	if err := c.ShouldBindJSON(&input); err != nil {
		response.BadRequest(c, "cangyuan_invalid_binding")
		return
	}
	if err := h.settingService.SyncCangyuanRoutes(c.Request.Context(), input.AccountID, input.UserID, input.Access); err != nil {
		response.BadRequest(c, service.CyRouteErrorCode(err))
		return
	}
	response.Success(c, gin.H{"synced": true})
}

func (h *SettingHandler) GetCangyuanPricing(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	view, err := h.settingService.CangyuanPricingView(c.Request.Context())
	if err != nil {
		response.Error(c, 503, "Image pricing is temporarily unavailable")
		return
	}
	response.Success(c, view)
}

func (h *SettingHandler) UpdateCangyuanPricing(c *gin.Context) {
	var p service.CangyuanPricing
	if err := c.ShouldBindJSON(&p); err != nil {
		response.BadRequest(c, "Invalid image pricing")
		return
	}
	view, err := h.settingService.UpdateCangyuanPricing(c.Request.Context(), p)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, view)
}
