package common

import (
	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/gin-gonic/gin"
)

// autoReviewMappingKey 标记本次尝试套用了安全检查专用重定向，供路由观测显示真实的映射来源。
const autoReviewMappingKey = "ccxAutoReviewMapping"

// isAutoReviewRequest 判断是否为 Claude Code 自动模式的安全检查请求（仅 Messages 入口、精确识别）。
func isAutoReviewRequest(c *gin.Context, kind scheduler.ChannelKind) bool {
	if kind != scheduler.ChannelKindMessages {
		return false
	}
	agentCtx := AgentContextFromGin(c)
	return agentCtx != nil && agentCtx.AgentRole == "security_monitor" && agentCtx.Confidence == "exact"
}

// ApplyAutoReviewMapping 为安全检查请求套用渠道的专用重定向，返回请求级副本；其余请求原样返回 upstream。
func ApplyAutoReviewMapping(c *gin.Context, kind scheduler.ChannelKind, upstream *config.UpstreamConfig, model string) *config.UpstreamConfig {
	c.Set(autoReviewMappingKey, false)
	if upstream == nil || !isAutoReviewRequest(c, kind) {
		return upstream
	}
	mapped, redirected := upstream.WithAutoReviewMapping(model)
	c.Set(autoReviewMappingKey, redirected)
	if redirected {
		RequestLogf(c, "[Messages-AutoReview] 安全检查使用专用重定向: %s -> %s (渠道 %s)", model, mapped.ModelMapping[model], mapped.Name)
	}
	return mapped
}
