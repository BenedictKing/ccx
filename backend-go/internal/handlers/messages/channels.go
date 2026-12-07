// Package messages 提供 Claude Messages API 的渠道管理
package messages

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/channeladmin"
	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/copilot"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/httpclient"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/utils"
	"github.com/gin-gonic/gin"
)

// GetUpstreams 获取上游列表 (兼容前端 channels 字段名)
func GetUpstreams(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetConfig()

		upstreams := make([]gin.H, len(cfg.Upstream))
		for i, up := range cfg.Upstream {
			upstreams[i] = common.BuildChannelView(up, i)
		}

		c.JSON(200, gin.H{
			"channels": upstreams,
		})
	}
}

// AddUpstream 添加上游
func AddUpstream(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var upstream config.UpstreamConfig
		if err := c.ShouldBindJSON(&upstream); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.AddUpstream(upstream); err != nil {
			c.JSON(500, gin.H{"error": "Failed to save config"})
			return
		}

		c.JSON(200, gin.H{
			"message":  "上游已添加",
			"upstream": upstream,
		})
	}
}

// UpdateUpstream 更新上游
func UpdateUpstream(cfgManager *config.ConfigManager, sch *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		var updates config.UpstreamUpdate
		if err := c.ShouldBindJSON(&updates); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}
		updates.PreserveKeySiteState = true

		oldName := ""
		if updates.Name != nil {
			cfg := cfgManager.GetConfig()
			if id >= 0 && id < len(cfg.Upstream) {
				oldName = cfg.Upstream[id].Name
			}
		}

		shouldResetMetrics, err := cfgManager.UpdateUpstream(id, updates, channeladmin.ExpectedChannelUID(c)...)
		if channeladmin.RejectChannelUIDConflict(c, err) {
			return
		}
		if err != nil {
			if strings.Contains(err.Error(), "无效的上游索引") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		if updates.Name != nil && oldName != "" && oldName != *updates.Name {
			if logStore := sch.GetChannelLogStore(scheduler.ChannelKindMessages); logStore != nil {
				logStore.RenameChannel(oldName, *updates.Name)
			}
		}

		if shouldResetMetrics {
			sch.ResetChannelMetrics(id, scheduler.ChannelKindMessages)
		}

		cfg := cfgManager.GetConfig()
		c.JSON(200, gin.H{
			"message":  "上游已更新",
			"upstream": cfg.Upstream[id],
		})
	}
}

// DeleteUpstream 删除上游
func DeleteUpstream(cfgManager *config.ConfigManager, channelScheduler *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		removed, err := cfgManager.RemoveUpstream(id, channeladmin.ExpectedChannelUID(c)...)
		if err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			if strings.Contains(err.Error(), "无效的上游索引") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		// 渠道删除后同步清理其 Trace 亲和，避免残留记录在下标复用时被误用。
		channelScheduler.RemoveTraceAffinity(removed.ChannelUID)
		channelScheduler.DeleteChannelLogs(removed, scheduler.ChannelKindMessages)
		channelScheduler.DeleteChannelMetrics(removed, scheduler.ChannelKindMessages)

		c.JSON(200, gin.H{
			"message": "上游已删除",
			"removed": removed,
		})
	}
}

// AddApiKey 添加 API 密钥
func AddApiKey(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		var req struct {
			APIKey string `json:"apiKey"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.AddAPIKey(id, req.APIKey, channeladmin.ExpectedChannelUID(c)...); err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			if strings.Contains(err.Error(), "无效的上游索引") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else if strings.Contains(err.Error(), "API密钥已存在") {
				c.JSON(400, gin.H{"error": "API密钥已存在"})
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message": "API密钥已添加",
			"success": true,
		})
	}
}

// DeleteApiKey 删除 API 密钥
func DeleteApiKey(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		apiKey := c.Param("apiKey")
		if apiKey == "" {
			c.JSON(400, gin.H{"error": "API key is required"})
			return
		}

		if err := cfgManager.RemoveAPIKey(id, apiKey, channeladmin.ExpectedChannelUID(c)...); err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			if strings.Contains(err.Error(), "无效的上游索引") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else if strings.Contains(err.Error(), "API密钥不存在") {
				c.JSON(404, gin.H{"error": "API key not found"})
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message": "API密钥已删除",
		})
	}
}

// MoveApiKeyToTop 将 API 密钥移到顶部
func MoveApiKeyToTop(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		apiKey := c.Param("apiKey")
		if apiKey == "" {
			c.JSON(400, gin.H{"error": "API key is required"})
			return
		}

		if err := cfgManager.MoveAPIKeyToTop(id, apiKey, channeladmin.ExpectedChannelUID(c)...); err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{"message": "API密钥已移到顶部"})
	}
}

// MoveApiKeyToBottom 将 API 密钥移到底部
func MoveApiKeyToBottom(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		apiKey := c.Param("apiKey")
		if apiKey == "" {
			c.JSON(400, gin.H{"error": "API key is required"})
			return
		}

		if err := cfgManager.MoveAPIKeyToBottom(id, apiKey, channeladmin.ExpectedChannelUID(c)...); err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{"message": "API密钥已移到底部"})
	}
}

// ReorderChannels 重新排序渠道
func ReorderChannels(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Order []int `json:"order"`
			// 可选的渠道身份列表，与 order 逐项对应；提供时逐项核对下标位置的渠道 UID。
			ChannelUIDs []string `json:"channelUids"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.ReorderUpstreams(req.Order, req.ChannelUIDs); err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{"message": "渠道顺序已更新"})
	}
}

// SetChannelStatus 设置渠道状态
func SetChannelStatus(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return channeladmin.NamedChannelStatusHandler(cfgManager.SetChannelStatus, "渠道状态已更新")
}

// SetChannelPromotion 设置渠道促销期
// 促销期内的渠道会被优先选择，忽略 trace 亲和性
func SetChannelPromotion(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return channeladmin.NamedChannelPromotionHandler(
		cfgManager.SetChannelPromotion,
		"无效的渠道 ID",
		"无效的请求参数",
		"渠道促销期已清除",
		"渠道促销期已设置",
	)
}

// PingChannel Ping单个渠道
func PingChannel(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
			return
		}

		cfg := cfgManager.GetConfig()
		if id < 0 || id >= len(cfg.Upstream) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
			return
		}

		c.JSON(http.StatusOK, common.PingMultiBaseURLUpstream(cfg.Upstream[id], buildPingRequest))
	}
}

// PingAllChannels Ping所有渠道
func PingAllChannels(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetConfig()
		c.JSON(http.StatusOK, common.PingAllMultiBaseURLUpstreams(cfg.Upstream, buildPingRequest))
	}
}

func buildPingRequest(_ config.UpstreamConfig, baseURL string) (*http.Request, error) {
	return http.NewRequest(http.MethodHead, baseURL, nil)
}

// GetModelsRequest 获取模型列表的请求体
type GetModelsRequest struct {
	Key                string            `json:"key"`
	BaseURL            string            `json:"baseUrl"`
	BaseURLs           []string          `json:"baseUrls"`
	ServiceType        string            `json:"serviceType"`
	ProxyURL           string            `json:"proxyUrl"`
	InsecureSkipVerify *bool             `json:"insecureSkipVerify"`
	CustomHeaders      map[string]string `json:"customHeaders"`
	AuthHeader         string            `json:"authHeader"`
}

// GetChannelModels 获取指定渠道的模型列表（支持临时 Key）
func GetChannelModels(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 1. 解析渠道 ID
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
			return
		}

		// 2. 从请求体读取参数
		var req GetModelsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
			return
		}

		// 3. 获取 baseUrl（优先使用请求体中的临时 baseUrl，用于新增渠道场景）
		var baseURL string
		var channelName string
		var serviceType string
		var insecureSkipVerify bool
		var proxyURL string
		var authHeader string

		if req.BaseURL != "" {
			// 新增模式：使用临时 baseUrl
			// SSRF 防护：验证用户提供的 baseURL
			if err := utils.ValidateBaseURL(req.BaseURL); err != nil {
				log.Printf("[Messages-Models] SSRF 防护拦截: %v", err)
				c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("无效的 baseUrl: %v", err)})
				return
			}
			baseURL = req.BaseURL
			channelName = "临时渠道"
			serviceType = req.ServiceType
			insecureSkipVerify = false
			proxyURL = ""
			if req.InsecureSkipVerify != nil {
				insecureSkipVerify = *req.InsecureSkipVerify
			}
			if req.ProxyURL != "" {
				proxyURL = req.ProxyURL
			}
			authHeader = req.AuthHeader
			log.Printf("[Messages-Models] 使用临时 baseUrl: %s", baseURL)
		} else {
			// 编辑模式：从配置中读取渠道信息
			cfg := cfgManager.GetConfig()
			if id < 0 || id >= len(cfg.Upstream) {
				c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
				return
			}

			channel := cfg.Upstream[id]
			baseURL = channel.BaseURL
			channelName = channel.Name
			serviceType = channel.ServiceType
			insecureSkipVerify = channel.InsecureSkipVerify
			proxyURL = channel.ProxyURL
			authHeader = channel.AuthHeader
			if req.BaseURL != "" {
				if err := utils.ValidateBaseURL(req.BaseURL); err != nil {
					log.Printf("[Messages-Models] SSRF 防护拦截: %v", err)
					c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("无效的 baseUrl: %v", err)})
					return
				}
				baseURL = req.BaseURL
			}
			if req.InsecureSkipVerify != nil {
				insecureSkipVerify = *req.InsecureSkipVerify
			}
			if req.ProxyURL != "" {
				proxyURL = req.ProxyURL
			}
			if req.AuthHeader != "" {
				authHeader = req.AuthHeader
			}
			if req.ServiceType != "" {
				serviceType = req.ServiceType
			}
		}

		// 4. 验证 API Key
		apiKey := req.Key
		if apiKey == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "No API key provided"})
			return
		}

		log.Printf("[Messages-Models] 请求模型列表: channel=%s, key=%s", channelName, utils.MaskAPIKey(apiKey))

		// 5. 使用候选 URL 列表发起请求（messages 渠道自动尝试兼容路径）
		candidateURLs := buildClaudeCompatibleModelsURLs(baseURL)
		var copilotRuntimeToken string
		if serviceType == "copilot" {
			var copilotBaseURL string
			copilotRuntimeToken, copilotBaseURL, err = copilot.ResolveTokenWithProxy(c.Request.Context(), apiKey, proxyURL)
			if err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("Failed to exchange Copilot token: %v", err)})
				return
			}
			targetBaseURL := strings.TrimSuffix(strings.TrimSuffix(baseURL, "#"), "/")
			if copilotBaseURL != "" {
				targetBaseURL = strings.TrimRight(copilotBaseURL, "/")
			}
			candidateURLs = []string{targetBaseURL + "/models"}
		}

		client := httpclient.GetManager().GetStandardClient(10*time.Second, insecureSkipVerify, proxyURL)
		if req.BaseURL != "" && req.ProxyURL != "" {
			client = httpclient.GetManager().NewStandardClient(10*time.Second, insecureSkipVerify, proxyURL)
		}

		var lastStatusCode int
		var lastBody []byte
		for _, candidateURL := range candidateURLs {
			httpReq, err := http.NewRequestWithContext(c.Request.Context(), "GET", candidateURL, nil)
			if err != nil {
				log.Printf("[Messages-Models] 创建请求失败: channel=%s, url=%s, error=%v", channelName, candidateURL, err)
				continue
			}
			if serviceType == "copilot" {
				copilot.ApplyRuntimeHeaders(httpReq.Header, copilotRuntimeToken)
			} else {
				utils.SetAuthenticationHeaderWithOverride(httpReq.Header, apiKey, authHeader)
			}
			httpReq.Header.Set("Content-Type", "application/json")
			if serviceType == "copilot" {
				utils.ApplyCustomHeadersProtected(httpReq.Header, req.CustomHeaders, utils.CopilotProtectedHeaders)
			} else {
				utils.ApplyCustomHeaders(httpReq.Header, req.CustomHeaders)
			}

			resp, err := client.Do(httpReq)
			if err != nil {
				log.Printf("[Messages-Models] 请求失败: channel=%s, key=%s, url=%s, error=%v",
					channelName, utils.MaskAPIKey(apiKey), candidateURL, err)
				continue
			}

			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				log.Printf("[Messages-Models] 读取响应失败: channel=%s, error=%v", channelName, err)
				continue
			}

			lastStatusCode = resp.StatusCode
			lastBody = body

			if resp.StatusCode == http.StatusOK {
				log.Printf("[Messages-Models] 上游响应: channel=%s, key=%s, status=%d, url=%s",
					channelName, utils.MaskAPIKey(apiKey), resp.StatusCode, candidateURL)
				normalized, err := common.NormalizeModelsListBody(body)
				if err == nil {
					c.Data(http.StatusOK, "application/json", normalized)
					return
				}
				// 部分上游以 200 返回错误体，继续尝试其他候选 URL
				log.Printf("[Messages-Models] 上游响应不是模型列表: channel=%s, key=%s, url=%s, error=%v",
					channelName, utils.MaskAPIKey(apiKey), candidateURL, err)
				lastStatusCode = http.StatusBadGateway
				lastBody, _ = json.Marshal(common.ModelsListErrorPayload(err, body))
				continue
			}

			// 401/403 认证失败不继续尝试其他候选 URL
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				log.Printf("[Messages-Models] 上游认证失败: channel=%s, key=%s, status=%d, url=%s",
					channelName, utils.MaskAPIKey(apiKey), resp.StatusCode, candidateURL)
				break
			}

			log.Printf("[Messages-Models] 上游返回非 200: channel=%s, key=%s, status=%d, url=%s",
				channelName, utils.MaskAPIKey(apiKey), resp.StatusCode, candidateURL)
		}

		// 所有候选 URL 均失败，返回最后一次上游响应
		if lastStatusCode == http.StatusUnauthorized {
			c.JSON(http.StatusBadRequest, gin.H{
				"error":      "上游 API Key 无效",
				"statusCode": 401,
				"details":    string(lastBody),
			})
			return
		}
		if lastBody != nil {
			c.Data(lastStatusCode, "application/json", lastBody)
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to fetch models from all candidate URLs"})
	}
}

// UpdateModelMapping 更新渠道的单个模型映射
func UpdateModelMapping(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		var req struct {
			SourcePattern string `json:"source_pattern"`
			TargetModel   string `json:"target_model"`
			Reasoning     string `json:"reasoning"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if req.SourcePattern == "" {
			c.JSON(400, gin.H{"error": "source_pattern is required"})
			return
		}
		if req.TargetModel == "" {
			c.JSON(400, gin.H{"error": "target_model is required"})
			return
		}

		if err := cfgManager.UpdateChannelModelMapping("messages", id, req.SourcePattern, req.TargetModel, req.Reasoning, channeladmin.ExpectedChannelUID(c)...); err != nil {
			if channeladmin.RejectChannelUIDConflict(c, err) {
				return
			}
			if strings.Contains(err.Error(), "无效的上游索引") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if strings.Contains(err.Error(), "不存在") {
				c.JSON(404, gin.H{"error": err.Error()})
			} else {
				c.JSON(400, gin.H{"error": err.Error()})
			}
			return
		}

		cfg := cfgManager.GetConfig()
		c.JSON(200, gin.H{
			"message":  "模型映射已更新",
			"upstream": cfg.Upstream[id],
		})
	}
}
