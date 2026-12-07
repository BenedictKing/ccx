// Package channeladmin 封装渠道状态和促销管理的 HTTP 契约。
package channeladmin

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// ExpectedChannelUID 读取可选的渠道身份查询参数 expectedChannelUid，供按 :id 下标定位的写接口使用。
// 返回 nil 表示未提供（沿用按下标定位的旧行为）；非 nil 时取首项，空字符串表示提供了无效身份。
// 必须区分省略与传入无效 UID，只有省略时才允许按索引写入。
func ExpectedChannelUID(c *gin.Context) []string {
	const key = "expectedChannelUid"
	if values, ok := c.GetQueryArray(key); ok {
		return values
	}
	// URL.Query 会跳过值无法解码的参数，仍需确认请求是否提供了该键。
	for pair := range strings.SplitSeq(c.Request.URL.RawQuery, "&") {
		name, _, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(name); err == nil && decoded == key {
			return []string{""}
		}
	}
	return nil
}

// NamedChannelStatusHandler 构造渠道状态更新接口。
// setStatus 接受可选的渠道身份（expectedChannelUid 查询参数），返回身份冲突时响应 409。
func NamedChannelStatusHandler(setStatus func(index int, status string, expectedUID ...string) error, successMessage string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		var req struct {
			Status string `json:"status"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := setStatus(id, req.Status, ExpectedChannelUID(c)...); err != nil {
			if RejectChannelUIDConflict(c, err) {
				return
			}
			if strings.Contains(err.Error(), "无效的上游索引") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else {
				c.JSON(400, gin.H{"error": err.Error()})
			}
			return
		}

		c.JSON(200, gin.H{
			"success": true,
			"message": successMessage,
			"status":  req.Status,
		})
	}
}

// NamedChannelPromotionHandler 构造渠道促销期更新接口。
// setPromotion 接受可选的渠道身份（expectedChannelUid 查询参数），返回身份冲突时响应 409。
func NamedChannelPromotionHandler(
	setPromotion func(index int, duration time.Duration, expectedUID ...string) error,
	invalidIDMessage, invalidRequestMessage, clearedMessage, setMessage string,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": invalidIDMessage})
			return
		}

		var req struct {
			Duration int `json:"duration"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": invalidRequestMessage})
			return
		}

		if err := setPromotion(id, time.Duration(req.Duration)*time.Second, ExpectedChannelUID(c)...); err != nil {
			if RejectChannelUIDConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		if req.Duration <= 0 {
			c.JSON(200, gin.H{
				"success": true,
				"message": clearedMessage,
			})
			return
		}

		c.JSON(200, gin.H{
			"success":  true,
			"message":  setMessage,
			"duration": req.Duration,
		})
	}
}
