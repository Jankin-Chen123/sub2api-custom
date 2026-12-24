package service

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/publicerror"
	"github.com/gin-gonic/gin"
)

const errorPassthroughServiceContextKey = "error_passthrough_service"

// BindErrorPassthroughService 将错误透传服务绑定到请求上下文，供 service 层在非 failover 场景下复用规则。
func BindErrorPassthroughService(c *gin.Context, svc *ErrorPassthroughService) {
	if c == nil || svc == nil {
		return
	}
	c.Set(errorPassthroughServiceContextKey, svc)
}

func getBoundErrorPassthroughService(c *gin.Context) *ErrorPassthroughService {
	if c == nil {
		return nil
	}
	v, ok := c.Get(errorPassthroughServiceContextKey)
	if !ok {
		return nil
	}
	svc, ok := v.(*ErrorPassthroughService)
	if !ok {
		return nil
	}
	return svc
}

// ApplyCompositeAccountSelectionErrorRule uses the resolved platform or candidate pool.
func ApplyCompositeAccountSelectionErrorRule(c *gin.Context, status int, message string) (int, string) {
	svc := getBoundErrorPassthroughService(c)
	if svc == nil || c.Request == nil {
		return status, message
	}

	ctx := c.Request.Context()
	platforms := CompositeCandidatePlatformsFromContext(ctx)
	if platform, ok := ResolvedTargetPlatformFromContext(ctx); ok {
		platforms = []string{platform}
	}
	rule := svc.matchRule(platforms, status, []byte(compositeNoAvailableAccountsKeyword), true)
	if rule == nil {
		return status, message
	}
	if !rule.PassthroughCode && rule.ResponseCode != nil {
		status = *rule.ResponseCode
	}
	if !rule.PassthroughBody && rule.CustomMessage != nil {
		message = *rule.CustomMessage
	}
	if rule.SkipMonitoring {
		c.Set(OpsSkipPassthroughKey, true)
	}
	return status, message
}

// applyErrorPassthroughRule 按规则改写错误响应；未命中时返回默认响应参数。
func applyErrorPassthroughRule(
	c *gin.Context,
	platform string,
	upstreamStatus int,
	responseBody []byte,
	defaultStatus int,
	defaultErrType string,
	defaultErrMsg string,
) (status int, errType string, errMsg string, matched bool) {
	svc := getBoundErrorPassthroughService(c)
	if svc == nil {
		return defaultStatus, defaultErrType, defaultErrMsg, false
	}

	rule := svc.MatchRule(platform, upstreamStatus, responseBody)
	if rule == nil {
		return defaultStatus, defaultErrType, defaultErrMsg, false
	}

	status = upstreamStatus
	if !rule.PassthroughCode && rule.ResponseCode != nil {
		status = *rule.ResponseCode
	}

	public := publicerror.ForRule(upstreamStatus, status, responseBody)

	// 命中 skip_monitoring 时在 context 中标记，供 ops_error_logger 跳过记录。
	if rule.SkipMonitoring {
		c.Set(OpsSkipPassthroughKey, true)
	}

	return public.Status, public.Type, public.Message, true
}
