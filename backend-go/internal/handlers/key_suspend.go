package handlers

import (
	"strconv"

	"github.com/BenedictKing/ccx/internal/channeladmin"
	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

// SuspendAPIKey 手动暂停指定 API Key（设置 Enabled=false）
// POST /api/{type}/channels/:id/keys/suspend?expectedChannelUid=<uid>
// Body: {"apiKey": "sk-xxx"}
// 可选的 expectedChannelUid 与下标渠道不一致时返回 409，下同。
func SuspendAPIKey(cfgManager *config.ConfigManager, apiType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		var req struct {
			APIKey string `json:"apiKey"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || req.APIKey == "" {
			c.JSON(400, gin.H{"error": "apiKey is required"})
			return
		}

		if err := cfgManager.SuspendKey(apiType, id, req.APIKey, channeladmin.ExpectedChannelUID(c)...); err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"message": "Key 已暂停",
			"success": true,
		})
	}
}

// ResumeAPIKey 手动恢复指定 API Key（移除 Enabled 限制）
// POST /api/{type}/channels/:id/keys/resume
// Body: {"apiKey": "sk-xxx"}
func ResumeAPIKey(cfgManager *config.ConfigManager, apiType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		var req struct {
			APIKey string `json:"apiKey"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || req.APIKey == "" {
			c.JSON(400, gin.H{"error": "apiKey is required"})
			return
		}

		if err := cfgManager.ResumeKey(apiType, id, req.APIKey, channeladmin.ExpectedChannelUID(c)...); err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"message": "Key 已恢复",
			"success": true,
		})
	}
}
