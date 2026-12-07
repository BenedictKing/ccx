// Package responses 提供 Responses API 的处理器
package responses

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/middleware"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/BenedictKing/ccx/internal/utils"
	"github.com/gin-gonic/gin"
)

// compactError 封装 compact 请求错误
type compactError struct {
	status         int
	body           []byte
	shouldFailover bool
	err            error
}

func (e *compactError) errorInfo() string {
	if e == nil {
		return ""
	}
	if len(e.body) > 0 {
		return strings.TrimSpace(string(e.body))
	}
	if e.err != nil {
		return e.err.Error()
	}
	if e.status != 0 {
		return http.StatusText(e.status)
	}
	return ""
}

// CompactHandler Responses API compact 端点处理器
// POST /v1/responses/compact - 压缩对话上下文，用于长期代理工作流
func CompactHandler(
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	sessionManager *session.SessionManager,
	channelScheduler *scheduler.ChannelScheduler,
) gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		// 认证
		middleware.ProxyAuthMiddleware(envCfg)(c)
		if c.IsAborted() {
			return
		}

		defer common.ObserveRoutingRequest(c, "responses")()

		// 读取请求体
		maxBodySize := envCfg.MaxRequestBodySize
		bodyBytes, err := common.ReadRequestBody(c, maxBodySize)
		if err != nil {
			return
		}

		// 与 Responses 主入口使用同一会话标识和角色识别，保证亲和与成功来源可互相读取。
		userID := utils.ExtractUnifiedSessionID(c, common.NormalizeMetadataUserID(bodyBytes))
		agentCtx := utils.ExtractAgentContext(c, bodyBytes)
		c.Set("agentContext", agentCtx)
		var compactReq types.ResponsesRequest
		if len(bodyBytes) > 0 {
			_ = json.Unmarshal(bodyBytes, &compactReq)
		}
		common.SetRequestLogContextWithAgent(c, userID, countResponsesUserMessages(compactReq.Input), agentCtx)

		// 检查是否为多渠道模式
		isMultiChannel := common.ShouldUseMultiChannel(c, channelScheduler, scheduler.ChannelKindResponses)

		if isMultiChannel {
			handleMultiChannelCompact(c, envCfg, cfgManager, channelScheduler, sessionManager, bodyBytes, userID)
		} else {
			handleSingleChannelCompact(c, envCfg, cfgManager, channelScheduler, sessionManager, bodyBytes)
		}
	})
}

// handleSingleChannelCompact 单渠道 compact 请求（带 key 轮转）
func handleSingleChannelCompact(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	sessionManager *session.SessionManager,
	bodyBytes []byte,
) {
	upstream, channelIndex, err := cfgManager.GetCurrentResponsesUpstreamWithIndex()
	if err != nil {
		c.JSON(503, gin.H{"error": "未配置任何 Responses 渠道"})
		return
	}

	if len(upstream.APIKeys) == 0 {
		c.JSON(503, gin.H{"error": "当前渠道未配置 API 密钥"})
		return
	}

	requestModel := extractCompactRequestModel(bodyBytes)
	channelLogStore := channelScheduler.GetChannelLogStore(scheduler.ChannelKindResponses)
	metricsServiceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindResponses, upstream.ServiceType)

	// Key 轮转：尝试所有可用 key
	failedKeys := make(map[string]bool)
	var lastErr *compactError

	for attempt := 0; attempt < len(upstream.APIKeys); attempt++ {
		apiKey, err := cfgManager.GetNextResponsesAPIKey(upstream, failedKeys)
		if err != nil {
			break
		}

		attemptStart := time.Now()
		success, compactErr := tryCompactWithKey(c, upstream, apiKey, bodyBytes, envCfg, cfgManager, sessionManager)
		metricsKey := metrics.GenerateMetricsIdentityKey(upstream.BaseURL, apiKey, metricsServiceType)
		if success {
			common.RecordChannelLog(channelLogStore, metricsKey, channelIndex, requestModel, "", http.StatusOK, time.Since(attemptStart).Milliseconds(), true, apiKey, upstream.BaseURL, "", "Responses", attempt > 0, upstream.Name)
			channelScheduler.RecordSuccessWithUsage(upstream.BaseURL, apiKey, metricsServiceType, nil, scheduler.ChannelKindResponses, config.RedirectModel(requestModel, upstream))
			return
		}

		if compactErr != nil {
			lastErr = compactErr
			if compactErr.shouldFailover {
				failedKeys[apiKey] = true
				cfgManager.MarkKeyAsFailed(apiKey, "Responses")
				channelScheduler.RecordFailure(upstream.BaseURL, apiKey, metricsServiceType, scheduler.ChannelKindResponses, config.RedirectModel(requestModel, upstream))
				common.RecordChannelLog(channelLogStore, metricsKey, channelIndex, requestModel, "", compactErr.status, time.Since(attemptStart).Milliseconds(), false, apiKey, upstream.BaseURL, compactErr.errorInfo(), "Responses", attempt > 0, upstream.Name)
				continue
			}
			// 非故障转移错误，直接返回
			common.RecordChannelLog(channelLogStore, metricsKey, channelIndex, requestModel, "", compactErr.status, time.Since(attemptStart).Milliseconds(), false, apiKey, upstream.BaseURL, compactErr.errorInfo(), "Responses", attempt > 0, upstream.Name)
			c.Data(compactErr.status, "application/json", compactErr.body)
			return
		}
	}

	// 所有 key 都失败
	if cfgManager.GetFuzzyModeEnabled() {
		c.JSON(503, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "service_unavailable",
				"message": "All upstream channels are currently unavailable",
			},
		})
		return
	}

	if lastErr != nil {
		c.Data(lastErr.status, "application/json", lastErr.body)
	} else {
		c.JSON(503, gin.H{"error": "所有 API 密钥都不可用"})
	}
}

// handleMultiChannelCompact 多渠道 compact 请求（带故障转移和亲和性）
func handleMultiChannelCompact(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	sessionManager *session.SessionManager,
	bodyBytes []byte,
	userID string,
) {
	failedChannels := make(map[int]bool)
	var lastErr *compactError
	var selectionErr error
	requestModel := extractCompactRequestModel(bodyBytes)
	channelLogStore := channelScheduler.GetChannelLogStore(scheduler.ChannelKindResponses)

	agentCtx := common.AgentContextFromGin(c)
	agentRole, agentConfidence := "", ""
	if agentCtx != nil {
		agentRole, agentConfidence = agentCtx.RoutingRole(), agentCtx.Confidence
	}
	// compact 与普通 Responses 请求共用子代理策略和加密来源保护，避免越出子代理池或跨上游重放密文。
	cfg := channelScheduler.ConfigSnapshot()
	preserveTraceAffinity := common.RequiresResponsesSourceAffinity(bodyBytes)
	subagentRouting, applySubagentRouting := config.ResolveSubagentRouting(cfg, string(scheduler.ChannelKindResponses), agentRole, agentConfidence)
	phases := []bool{applySubagentRouting}
	if common.SubagentPoolFallbackAllowed(c, subagentRouting, applySubagentRouting, preserveTraceAffinity) {
		phases = append(phases, false)
	}

	for phaseIndex, applyPhase := range phases {
		if phaseIndex > 0 {
			common.RequestLogf(c, "[Compact-SubagentFallback] 子代理渠道池无可用渠道或均已失败，按普通请求改用普通渠道池")
		}
		common.SetSubagentRoutingContext(c, applyPhase, applySubagentRouting && !applyPhase)
		maxAttempts := channelScheduler.GetActiveChannelCount(scheduler.ChannelKindResponses, cfg)
		if applyPhase && subagentRouting != nil {
			maxAttempts = max(len(subagentRouting.Channels), 1)
		}
		for attempt := 0; attempt < maxAttempts; attempt++ {
			selection, err := channelScheduler.SelectChannelWithOptions(c.Request.Context(), scheduler.SelectionOptions{
				UserID:                userID,
				FailedChannels:        failedChannels,
				Kind:                  scheduler.ChannelKindResponses,
				Model:                 requestModel,
				RoutePrefix:           c.Param("routePrefix"),
				ChannelName:           c.GetHeader("X-Channel"),
				PreserveTraceAffinity: preserveTraceAffinity,
				AgentRole:             agentRole,
				AgentConfidence:       agentConfidence,
				SubagentRouting:       subagentRouting,
				ApplySubagentRouting:  applyPhase,
				ConfigSnapshot:        &cfg,
			})
			if err != nil {
				selectionErr = err
				break
			}

			upstream := selection.Upstream
			channelIndex := selection.ChannelIndex

			// 每个渠道尝试所有 key
			success, successKey, compactErr := tryCompactChannelWithAllKeys(c, upstream, channelIndex, requestModel, cfgManager, channelScheduler, channelLogStore, bodyBytes, envCfg, sessionManager)
			if success {
				// 只有真正成功的请求才按路由角色设置 Trace 亲和；compact 不写成功来源。
				if successKey != "" {
					channelScheduler.SetTraceAffinityForRequirement(userID, upstream.ChannelUID, scheduler.ChannelKindResponses, agentRole, nil)
					channelName := ""
					if upstream != nil {
						channelName = upstream.Name
					}
					channelScheduler.TrackConversation(scheduler.ChannelKindResponses, userID, requestModel, channelIndex, channelName, "", "", 0, agentRole, agentCtx)
				}
				return
			}

			failedChannels[channelIndex] = true
			if compactErr != nil {
				lastErr = compactErr
			}
		}
	}

	// 所有渠道都失败
	if cfgManager.GetFuzzyModeEnabled() {
		c.JSON(503, gin.H{
			"type": "error",
			"error": gin.H{
				"type":    "service_unavailable",
				"message": "All upstream channels are currently unavailable",
			},
		})
		return
	}

	if lastErr != nil {
		c.Data(lastErr.status, "application/json", lastErr.body)
	} else if selectionErr != nil {
		c.JSON(503, gin.H{"error": selectionErr.Error()})
	} else {
		c.JSON(503, gin.H{"error": "所有 Responses 渠道都不可用"})
	}
}

// tryCompactChannelWithAllKeys 尝试渠道的所有 key
func tryCompactChannelWithAllKeys(
	c *gin.Context,
	upstream *config.UpstreamConfig,
	channelIndex int,
	requestModel string,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	channelLogStore *metrics.ChannelLogStore,
	bodyBytes []byte,
	envCfg *config.EnvConfig,
	sessionManager *session.SessionManager,
) (bool, string, *compactError) {
	if len(upstream.APIKeys) == 0 {
		return false, "", nil
	}

	metricsServiceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindResponses, upstream.ServiceType)
	metricsManager := channelScheduler.GetResponsesMetricsManager()

	failedKeys := make(map[string]bool)
	probeAcquired := make(map[string]bool)
	var lastErr *compactError

	for attempt := 0; attempt < len(upstream.APIKeys); attempt++ {
		apiKey, err := cfgManager.GetNextResponsesAPIKey(upstream, failedKeys)
		if err != nil {
			break
		}

		// 检查熔断状态
		circuitState := metricsManager.GetKeyCircuitState(upstream.BaseURL, apiKey, metricsServiceType)
		if circuitState == metrics.CircuitStateOpen {
			failedKeys[apiKey] = true
			common.RequestLogf(c, "[Compact-Circuit] 跳过 open 状态中的 Key: %s", utils.MaskAPIKey(apiKey))
			continue
		}
		if circuitState == metrics.CircuitStateHalfOpen {
			probeKey := upstream.BaseURL + "|" + apiKey
			if !metricsManager.TryAcquireProbe(upstream.BaseURL, apiKey, metricsServiceType) {
				failedKeys[apiKey] = true
				common.RequestLogf(c, "[Compact-Circuit] 跳过 half-open 探针已占用的 Key: %s", utils.MaskAPIKey(apiKey))
				continue
			}
			probeAcquired[probeKey] = true
			common.RequestLogf(c, "[Compact-Circuit] 使用 half-open 探针 Key: %s", utils.MaskAPIKey(apiKey))
		}

		attemptStart := time.Now()
		success, compactErr := tryCompactWithKey(c, upstream, apiKey, bodyBytes, envCfg, cfgManager, sessionManager)
		metricsKey := metrics.GenerateMetricsIdentityKey(upstream.BaseURL, apiKey, metricsServiceType)

		if success {
			common.RecordChannelLog(channelLogStore, metricsKey, channelIndex, requestModel, "", http.StatusOK, time.Since(attemptStart).Milliseconds(), true, apiKey, upstream.BaseURL, "", "Responses", attempt > 0, upstream.Name)
			channelScheduler.RecordSuccessWithUsage(upstream.BaseURL, apiKey, metricsServiceType, nil, scheduler.ChannelKindResponses, config.RedirectModel(requestModel, upstream))
			// 释放探针
			probeKey := upstream.BaseURL + "|" + apiKey
			if probeAcquired[probeKey] {
				metricsManager.ReleaseProbe(upstream.BaseURL, apiKey, metricsServiceType)
				delete(probeAcquired, probeKey)
			}
			return true, apiKey, nil
		}

		if compactErr != nil {
			lastErr = compactErr
			if compactErr.shouldFailover {
				failedKeys[apiKey] = true
				cfgManager.MarkKeyAsFailed(apiKey, "Responses")
				channelScheduler.RecordFailure(upstream.BaseURL, apiKey, metricsServiceType, scheduler.ChannelKindResponses, config.RedirectModel(requestModel, upstream))
				common.RecordChannelLog(channelLogStore, metricsKey, channelIndex, requestModel, "", compactErr.status, time.Since(attemptStart).Milliseconds(), false, apiKey, upstream.BaseURL, compactErr.errorInfo(), "Responses", attempt > 0, upstream.Name)
				// 释放探针
				probeKey := upstream.BaseURL + "|" + apiKey
				if probeAcquired[probeKey] {
					metricsManager.ReleaseProbe(upstream.BaseURL, apiKey, metricsServiceType)
					delete(probeAcquired, probeKey)
				}
				continue
			}
			// 非故障转移错误，返回但标记渠道成功（请求已处理）
			common.RecordChannelLog(channelLogStore, metricsKey, channelIndex, requestModel, "", compactErr.status, time.Since(attemptStart).Milliseconds(), false, apiKey, upstream.BaseURL, compactErr.errorInfo(), "Responses", attempt > 0, upstream.Name)
			// 释放探针
			probeKey := upstream.BaseURL + "|" + apiKey
			if probeAcquired[probeKey] {
				metricsManager.ReleaseProbe(upstream.BaseURL, apiKey, metricsServiceType)
				delete(probeAcquired, probeKey)
			}
			c.Data(compactErr.status, "application/json", compactErr.body)
			return true, "", nil
		}
	}

	return false, "", lastErr
}

// tryCompactWithKey 使用单个 key 尝试 compact 请求
func tryCompactWithKey(
	c *gin.Context,
	upstream *config.UpstreamConfig,
	apiKey string,
	bodyBytes []byte,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	sessionManager *session.SessionManager,
) (success bool, result *compactError) {
	// 非 responses 类型上游走本地 compact
	if needsLocalCompact(upstream) {
		return tryLocalCompactWithKey(c, upstream, apiKey, bodyBytes, envCfg, cfgManager, sessionManager)
	}

	targetURL := buildCompactURL(upstream)
	req, err := http.NewRequestWithContext(c.Request.Context(), "POST", targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return false, &compactError{status: 500, body: []byte(`{"error":"创建请求失败"}`), shouldFailover: true, err: err}
	}

	req.Header = utils.PrepareUpstreamHeaders(c, req.URL.Host)
	req.Header.Del("authorization")
	req.Header.Del("x-api-key")
	utils.SetAuthenticationHeaderWithOverride(req.Header, apiKey, upstream.AuthHeader)
	req.Header.Set("Content-Type", "application/json")
	utils.ApplyCustomHeaders(req.Header, upstream.CustomHeaders)
	req = common.WithRequestLogContext(req, c)

	// 原生 compact 发送原始 body，不执行渠道 ModelMapping。
	nativeCompactUpstream := upstream.Clone()
	nativeCompactUpstream.ModelMapping = nil
	doneRouting := common.ObserveAuxiliaryAttempt(c, req, nativeCompactUpstream, extractCompactRequestModel(bodyBytes))
	resp, err := common.SendRequest(req, upstream, envCfg, false, "Responses")
	defer func() {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		doneRouting(success, code)
	}()
	if err != nil {
		common.RequestLogf(c, "[Compact-Local] 原生 compact 请求失败，回退本地 compact: %v", err)
		return tryLocalCompactWithKey(c, upstream, apiKey, bodyBytes, envCfg, cfgManager, sessionManager)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	respBody = utils.DecompressGzipIfNeeded(resp, respBody)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		common.RequestLogf(c, "[Compact-Local] 原生 compact 失败，回退本地 compact: status=%d", resp.StatusCode)
		localSuccess, localErr := tryLocalCompactWithKey(c, upstream, apiKey, bodyBytes, envCfg, cfgManager, sessionManager)
		if localSuccess || localErr != nil {
			return localSuccess, localErr
		}

		shouldFailover, _ := common.ShouldRetryWithNextKeyWithLogTag(resp.StatusCode, respBody, cfgManager.GetFuzzyModeEnabled(), "Responses", common.RequestLogTag(c))
		return false, &compactError{status: resp.StatusCode, body: respBody, shouldFailover: shouldFailover}
	}

	// 成功。原生 compact 返回也规范化为单个 message item，避免 reasoning item 破坏 Codex compaction v2 解析。
	respBody = normalizeCompactResponseBody(respBody)
	utils.ForwardResponseHeaders(resp.Header, c.Writer)
	c.Data(resp.StatusCode, "application/json", respBody)
	return true, nil
}

func extractCompactRequestModel(bodyBytes []byte) string {
	if len(bodyBytes) == 0 {
		return ""
	}

	var req types.ResponsesRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		return ""
	}
	return req.Model
}

// buildCompactURL 构建 compact 端点 URL
func buildCompactURL(upstream *config.UpstreamConfig) string {
	baseURL := strings.TrimSuffix(upstream.BaseURL, "/")
	versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)
	if versionPattern.MatchString(baseURL) {
		return baseURL + "/responses/compact"
	}
	return baseURL + "/v1/responses/compact"
}
