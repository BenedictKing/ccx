// Package common 提供 handlers 模块的公共功能
package common

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/keypool"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/providers"
	"github.com/BenedictKing/ccx/internal/ratelimit"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/siteaccess"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/BenedictKing/ccx/internal/utils"
	"github.com/BenedictKing/ccx/internal/warmup"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/sjson"
)

const (
	upstreamAccountPoolCooldown     = time.Minute
	upstreamOverloadedCooldown      = 15 * time.Second
	upstreamLocalModerationCooldown = 5 * time.Minute
	halfOpenProbeWaitTimeout        = 5 * time.Second
	halfOpenProbePollInterval       = 100 * time.Millisecond
	shortEmptyResponseRetryWindow   = 10 * time.Second
)

// isClientSideError 判断错误是否由客户端明确取消（不应计入渠道失败）
// 发送上游请求阶段只识别明确取消；连接错误仍由 failover 处理。
func isClientSideError(err error) bool {
	if err == nil {
		return false
	}
	// 只有 context.Canceled 才是明确的客户端取消意图
	return errors.Is(err, context.Canceled)
}

// 响应处理阶段的写断连来自下游客户端；读上游的连接重置仍是渠道故障。
func isClientWriteDisconnect(err error) bool {
	if err == nil {
		return false
	}
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "write" {
		return false
	}
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

// NextAPIKeyFunc 返回下一个可用 API key（按 failover 策略）
type NextAPIKeyFunc func(upstream *config.UpstreamConfig, failedKeys map[string]bool) (string, error)

// BuildRequestFunc 构建上游请求（upstreamCopy.BaseURL 已写入当前尝试的 BaseURL）
type BuildRequestFunc func(c *gin.Context, upstreamCopy *config.UpstreamConfig, apiKey string) (*http.Request, error)

// DeprioritizeKeyFunc 对 quota 相关失败的 key 做降级（实现可选择是否记录日志）
type DeprioritizeKeyFunc func(apiKey string)

// HandleSuccessFunc 处理成功响应（负责写回客户端），并返回 usage（可为 nil）
// 注意：实现方需要自行关闭 resp.Body（与现有 handlers 保持一致）。
// actualRequestBody 为本次实际转发给上游的请求体，可用于 usage 估算等后处理。
type HandleSuccessFunc func(c *gin.Context, resp *http.Response, upstreamCopy *config.UpstreamConfig, apiKey string, actualRequestBody []byte) (*types.Usage, error)

// TryUpstreamOption 为渠道内 BaseURL/Key 轮转补充可选行为。
type TryUpstreamOption func(*tryUpstreamOptions)

type tryUpstreamOptions struct {
	channelLogOptions []ChannelLogOption
}

// WithSelectionTrace 将调度器的选择摘要写入后续渠道请求日志。
func WithSelectionTrace(selection *scheduler.SelectionResult) TryUpstreamOption {
	return func(opts *tryUpstreamOptions) {
		if opts == nil || selection == nil {
			return
		}
		opts.channelLogOptions = append(opts.channelLogOptions, WithChannelSelectionTrace(
			selection.Reason,
			scheduler.FormatSelectionTraceSummary(selection.Trace, 4),
		))
	}
}

func shouldNormalizeMetadataUserID(kind scheduler.ChannelKind, upstream *config.UpstreamConfig) bool {
	if upstream == nil {
		return false
	}
	if kind != scheduler.ChannelKindMessages {
		return false
	}
	return upstream.IsNormalizeMetadataUserIDEnabled()
}

func shouldStripBillingHeader(kind scheduler.ChannelKind, upstream *config.UpstreamConfig) bool {
	if upstream == nil {
		return false
	}
	if kind != scheduler.ChannelKindMessages {
		return false
	}
	return upstream.IsStripBillingHeaderEnabled()
}

// TryUpstreamWithAllKeys 尝试一个 upstream 的所有 BaseURL + Key（纯 failover）
// 返回:
//   - handled: 是否已向客户端写回响应（成功或非 failover 错误）
//   - successKey: 成功的 key（仅 handled=true 且成功时有值）
//   - successBaseURLIdx: 成功 BaseURL 的原始索引（用于指标记录）
//   - failoverErr: 最后一次可故障转移的上游错误（用于多渠道聚合错误）
//   - usage: usage 统计（可能为 nil）
func TryUpstreamWithAllKeys(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	kind scheduler.ChannelKind,
	apiType string,
	metricsManager *metrics.MetricsManager,
	upstream *config.UpstreamConfig,
	urlResults []warmup.URLLatencyResult,
	requestBody []byte,
	contextRequirement *scheduler.ContextRequirement,
	isStream bool,
	nextAPIKey NextAPIKeyFunc,
	buildRequest BuildRequestFunc,
	deprioritizeKey DeprioritizeKeyFunc,
	markURLFailure func(url string),
	markURLSuccess func(url string),
	handleSuccess HandleSuccessFunc,
	model string,
	operation string,
	channelIndex int,
	channelLogStore *metrics.ChannelLogStore,
	opts ...TryUpstreamOption,
) (handled bool, successKey string, successBaseURLIdx int, failoverErr *FailoverError, usage *types.Usage, lastError error) {
	if upstream == nil || len(upstream.APIKeys) == 0 {
		return false, "", 0, nil, nil, nil
	}
	if metricsManager == nil {
		return false, "", 0, nil, nil, nil
	}
	if nextAPIKey == nil || buildRequest == nil || handleSuccess == nil {
		return false, "", 0, nil, nil, nil
	}
	if len(urlResults) == 0 {
		return false, "", 0, nil, nil, nil
	}

	tryOpts := tryUpstreamOptions{}
	if contextRequirement != nil {
		tryOpts.channelLogOptions = append(tryOpts.channelLogOptions, WithEstimatedContextTokens(contextRequirement.InputTokens))
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&tryOpts)
		}
	}
	tryOpts.channelLogOptions = append(tryOpts.channelLogOptions, WithSubagentRoutingPolicy(c.GetBool("ccxSubagentRoutingApplied")))
	tryOpts.channelLogOptions = append(tryOpts.channelLogOptions, WithGatewayRequestID(routingRequestID(c)))

	sessionID, _, agentRole, _ := RequestConversationContextFromGin(c)
	if !types.UsesSubagentPool(agentRole) {
		agentRole = "main"
	}
	affinityScope := session.CredentialAffinityScope{Protocol: string(kind), ChannelUID: upstream.ChannelUID, Role: agentRole, SessionID: sessionID}
	traceAffinity := channelScheduler.GetTraceAffinityManager()
	preferredCredential := traceAffinity.PreferredCredential(affinityScope)

	metricsServiceType := scheduler.NormalizedMetricsServiceType(kind, upstream.ServiceType)

	var lastFailoverError *FailoverError
	deprioritizeCandidates := make(map[string]bool)
	failedQuotaGroups := make(map[string]bool)
	excludedAcrossURLs := make(map[string]bool)
	probeAcquired := make(map[string]bool)
	// 固定本次选择的 UID。配置重排后，迟到的上游响应仍归属原渠道。
	rateLimitMgr := channelScheduler.GetRateLimitManager()
	var channelLimiter *ratelimit.ChannelLimiter
	if rateLimitMgr != nil {
		channelLimiter = rateLimitMgr.ForRequest(apiType, upstream.ChannelUID, "", ratelimit.Config{MaxConcurrent: upstream.RateLimitMaxConcurrent})
	}
	// 当前持有的限速并发信号量释放函数（兜底：函数任意路径返回时释放，避免泄漏）
	var activeRateLimitRelease func()
	defer func() {
		if activeRateLimitRelease != nil {
			activeRateLimitRelease()
		}
		for key := range probeAcquired {
			parts := strings.SplitN(key, "|", 2)
			if len(parts) == 2 {
				metricsManager.ReleaseProbe(parts[0], parts[1], metricsServiceType)
			}
		}
	}()

	// 计算重定向后的模型（用于日志记录）
	redirectedModel, mappingSource, mappingMatch := config.RedirectModelWithRule(model, upstream)
	if c.GetBool(autoReviewMappingKey) {
		mappingSource = config.AutoReviewSourceModel
	}
	mappingDecision := RoutingMappingDecision{Model: redirectedModel, Source: mappingSource, Match: mappingMatch}
	capabilityRequestModel := model
	var originalModel string
	if redirectedModel != model {
		originalModel = model // 仅当发生重定向时记录原始模型
	}

	// 历史图片轮次限制：替换历史图片为占位符，避免不必要的 vision 回退
	if kind != scheduler.ChannelKindImages {
		effectiveLimit := resolveHistoricalImageTurnLimit(upstream)
		if effectiveLimit > 0 {
			if replaced, modified := StripHistoricalImagesWithContext(c, requestBody, effectiveLimit, envCfg.EnableRequestLogs, apiType); modified {
				requestBody = replaced
			}
		}
	}

	// Vision 能力检查：含图请求跳过不支持 vision 的渠道/模型
	if kind != scheduler.ChannelKindImages && HasImageContent(c, requestBody) {
		if upstream.NoVision {
			RequestLogf(c, "[%s-Vision] 跳过不支持视觉的渠道 [%d] %s", apiType, channelIndex, upstream.Name)
			return false, "", 0, nil, nil, fmt.Errorf("channel %s does not support vision", upstream.Name)
		}
		if isNoVisionModel(upstream, redirectedModel) {
			if upstream.VisionFallbackModel != "" {
				fallback := upstream.VisionFallbackModel
				RequestLogf(c, "[%s-Vision] 模型 %s 不支持视觉，使用 fallback: %s (渠道 [%d] %s)", apiType, redirectedModel, fallback, channelIndex, upstream.Name)
				if replaced, err := sjson.SetBytes(requestBody, "model", fallback); err == nil {
					requestBody = replaced
				}
				originalModel = model
				redirectedModel = fallback
				capabilityRequestModel = fallback
				if err := channelScheduler.ValidateUpstreamContext(kind, redirectedModel, upstream, contextRequirement); err != nil {
					RequestLogf(c, "[%s-Vision] fallback 模型 %s 不满足上下文需求，跳过渠道 [%d] %s: %v", apiType, redirectedModel, channelIndex, upstream.Name, err)
					return false, "", 0, nil, nil, err
				}
			} else {
				RequestLogf(c, "[%s-Vision] 模型 %s 不支持视觉且无 fallback，跳过渠道 [%d] %s", apiType, redirectedModel, channelIndex, upstream.Name)
				return false, "", 0, nil, nil, fmt.Errorf("model %s does not support vision", redirectedModel)
			}
		}
	}

	for urlIdx, urlResult := range urlResults {
		currentBaseURL := urlResult.URL
		originalIdx := urlResult.OriginalIdx         // 原始索引用于指标记录
		failedKeys := maps.Clone(excludedAcrossURLs) // 地址故障可重试，已禁用的凭证跨地址排除。
		maxRetries := len(upstream.APIKeys)
		shortEmptyRetried := make(map[string]bool)
		var retrySelection keypool.Selection
		var retryAPIKey string

		for keyAttempts, attemptOrdinal := 0, 0; keyAttempts < maxRetries || retryAPIKey != ""; attemptOrdinal++ {
			isRetryAttempt := attemptOrdinal > 0 || urlIdx > 0
			// 释放上一轮 attempt 的并发信号量（首次为空操作）
			if activeRateLimitRelease != nil {
				activeRateLimitRelease()
				activeRateLimitRelease = nil
			}
			attemptBody := requestBody
			if shouldStripBillingHeader(kind, upstream) {
				attemptBody, _ = RemoveBillingHeadersWithContext(c, attemptBody, envCfg.EnableRequestLogs, apiType)
			}
			if shouldNormalizeMetadataUserID(kind, upstream) {
				attemptBody = NormalizeMetadataUserID(attemptBody)
			}
			// 宽松校验修复只在显式空文本兼容模式下执行，不改写默认 Messages 请求。
			if kind == scheduler.ChannelKindMessages && upstream.StripEmptyTextBlocks {
				attemptBody, _ = RemoveEmptySignaturesWithContext(c, attemptBody, envCfg.EnableRequestLogs, "Messages")
				attemptBody, _ = SanitizeMalformedThinkingBlocksWithContext(c, attemptBody, envCfg.EnableRequestLogs, "Messages")
			}
			// Claude Messages 入口：将 messages 中的 system 角色抽回顶层 system 字段。
			// 在 provider 分发前统一处理，使所有上游类型（claude/openai/gemini/responses）均生效，
			// 兼容 Opus 4.8 / Fable 5 等将 system 作为消息 role 发送、而旧上游仅支持 user/assistant 的情况。
			if kind == scheduler.ChannelKindMessages && upstream.NormalizeSystemRoleToTopLevel {
				attemptBody = providers.NormalizeSystemRoleToTopLevel(attemptBody)
			}
			// 发往上游前按实际模型能力 clamp 最大输出 token：
			// 客户端/上游 subagent 可能发送超过模型上限的 max_tokens（如 Claude Code 默认 64000），
			// 而部分平台（火山方舟 kimi 系列硬限 32768）会直接 400。此处静默下调到模型上限，
			// 使请求成功而非被调度过滤为"无可用渠道"。
			if cap := config.ResolveUpstreamCapability(capabilityRequestModel, upstream, cfgManager.GetConfig().UpstreamModelCapabilities); cap.Capability.MaxOutputTokens > 0 {
				if clamped, changed := clampMaxTokensInBody(attemptBody, kind, cap.Capability.MaxOutputTokens); changed {
					attemptBody = clamped
					RequestLogf(c, "[%s-Clamp] max_tokens 超过模型 %q 上限 %d，已下调", apiType, cap.ActualModel, cap.Capability.MaxOutputTokens)
				}
			}
			RestoreRequestBody(c, attemptBody)
			c.Set("requestBodyBytes", attemptBody)

			var selection keypool.Selection
			var apiKey string
			internalRetry := retryAPIKey != ""
			if retryAPIKey != "" {
				selection = retrySelection
				apiKey = retryAPIKey
				retrySelection = keypool.Selection{}
				retryAPIKey = ""
			} else {
				keyAttempts++
				var err error
				selection, apiKey, err = selectAttemptAPIKey(channelScheduler, kind, upstream, failedKeys, failedQuotaGroups, redirectedModel, preferredCredential, nextAPIKey)
				if err != nil {
					lastError = err
					break // 当前 BaseURL 没有可用 Key，尝试下一个 BaseURL
				}
			}

			// 检查熔断状态
			circuitState := metrics.CircuitStateClosed
			if !upstream.CircuitBreakerDisabled {
				circuitState = metricsManager.GetKeyCircuitState(currentBaseURL, apiKey, metricsServiceType)
			}
			if circuitState == metrics.CircuitStateOpen {
				failedKeys[apiKey] = true
				RequestLogf(c, "[%s-Circuit] 跳过 open 状态中的 Key: %s", apiType, utils.MaskAPIKey(apiKey))
				continue
			}
			if circuitState == metrics.CircuitStateHalfOpen {
				probeKey := currentBaseURL + "|" + apiKey
				if !metricsManager.TryAcquireProbe(currentBaseURL, apiKey, metricsServiceType) {
					RequestLogf(c, "[%s-Circuit] half-open 探针已占用，等待 Key 恢复: %s", apiType, utils.MaskAPIKey(apiKey))
					acquired, state := waitForHalfOpenProbe(c.Request.Context(), metricsManager, currentBaseURL, apiKey, metricsServiceType)
					if acquired {
						probeAcquired[probeKey] = true
						RequestLogf(c, "[%s-Circuit] 等待后取得 half-open 探针 Key: %s", apiType, utils.MaskAPIKey(apiKey))
					} else if state == metrics.CircuitStateClosed {
						RequestLogf(c, "[%s-Circuit] half-open 探针已由其他请求恢复，继续使用 Key: %s", apiType, utils.MaskAPIKey(apiKey))
					} else {
						failedKeys[apiKey] = true
						RequestLogf(c, "[%s-Circuit] half-open 探针等待超时或已熔断，暂时跳过 Key: %s", apiType, utils.MaskAPIKey(apiKey))
						continue
					}
				} else {
					probeAcquired[probeKey] = true
					RequestLogf(c, "[%s-Circuit] 使用 half-open 探针 Key: %s", apiType, utils.MaskAPIKey(apiKey))
				}
			}

			if envCfg.ShouldLog("info") {
				displayMax := maxRetries
				if internalRetry || len(shortEmptyRetried) > 0 {
					displayMax++
				}
				RequestLogf(c, "[%s-Key] 使用API密钥: %s (BaseURL %d/%d, 尝试 %d/%d)",
					apiType, utils.MaskAPIKey(apiKey), urlIdx+1, len(urlResults), attemptOrdinal+1, displayMax)
			}

			// 使用深拷贝避免并发修改问题
			upstreamCopy := upstream.Clone()
			upstreamCopy.BaseURL = currentBaseURL
			// 同一次尝试只解析一次映射；固定已选结果，避免等长包含规则在多次遍历 map 时漂移。
			if mappingMatch != "" {
				upstreamCopy.ModelMapping[model] = mappingDecision.Model
			}

			// 渠道只限制总并发与服务冷却；Key 全局限速跨协议、跨渠道共用计数；渠道默认 RPM 按渠道×Key 计数。
			keyRateLimit, _ := cfgManager.GetKeyRateLimit(apiKey)
			if rateLimitMgr != nil {
				const maxRateLimitWait = 10 * time.Second
				now := time.Now()
				credentialLimiter := rateLimitMgr.ForCredential(keypool.CredentialScope(apiKey), keypool.CredentialLimits(keyRateLimit))
				keyLimiter := rateLimitMgr.ForRequest(apiType, upstream.ChannelUID, selection.CredentialID, keypool.ChannelDefaultLimits(*upstream, keyRateLimit))
				if selection.QuotaGroup != "" {
					if quotaLimiter := rateLimitMgr.GetScoped(apiType, upstream.ChannelUID, selection.LimiterScope); quotaLimiter != nil {
						if cooling, _ := quotaLimiter.InCooldown(now); cooling {
							lastError = ratelimit.ErrInCooldown
							failedQuotaGroups[selection.QuotaGroup] = true
							failedKeys[apiKey] = true
							continue
						}
					}
				}
				releaseChannel, rlErr := channelLimiter.Acquire(c.Request.Context(), maxRateLimitWait, now)
				if rlErr != nil {
					lastError = rlErr
					RequestLogf(c, "[%s-RateLimit] 渠道限速器拦截: %v，尝试下一个 Key/渠道", apiType, rlErr)
					failedKeys[apiKey] = true
					continue
				}
				releaseCredential, rlErr := credentialLimiter.Acquire(c.Request.Context(), maxRateLimitWait, time.Now())
				if rlErr != nil {
					releaseChannel()
					lastError = rlErr
					RequestLogf(c, "[%s-RateLimit] Key 全局限速器拦截: key=%s, err=%v，尝试下一个 Key/渠道", apiType, utils.MaskAPIKey(apiKey), rlErr)
					failedKeys[apiKey] = true
					continue
				}
				releaseKey, rlErr := keyLimiter.Acquire(c.Request.Context(), maxRateLimitWait, time.Now())
				if rlErr != nil {
					releaseCredential()
					releaseChannel()
					lastError = rlErr
					RequestLogf(c, "[%s-RateLimit] 渠道默认 RPM 拦截: scope=%s, err=%v，尝试下一个 Key/渠道", apiType, selection.CredentialID, rlErr)
					failedKeys[apiKey] = true
					continue
				}
				activeRateLimitRelease = func() {
					releaseKey()
					releaseCredential()
					releaseChannel()
				}
			}

			copilotRoute, requestAPIKey, err := providers.PrepareCopilotRoute(c, upstreamCopy, apiKey, model, string(kind), false)
			if err != nil {
				lastError = fmt.Errorf("copilot route resolution failed: %w", err)
				failedKeys[apiKey] = true
				RequestLogf(c, "[%s-CopilotRoute] %v，尝试其它合格 Key/渠道", apiType, err)
				continue
			}
			if copilotRoute != nil {
				RequestLogf(c, "[%s-CopilotRoute] 实际模型=%s protocol=%s source=%s", apiType, config.RedirectModel(model, upstreamCopy), copilotRoute.ServiceType, copilotRoute.Source)
			}
			req, err := buildRequest(c, upstreamCopy, requestAPIKey)
			if err == nil && req == nil {
				err = errors.New("request builder returned nil")
			}
			if err == nil {
				err = providers.ApplyCopilotRoute(req, copilotRoute, upstream.CustomHeaders)
			}
			if err != nil {
				// buildRequest 失败通常是客户端参数问题或本地构建错误
				// 不应污染熔断统计，直接返回错误
				RequestLogf(c, "[%s-BuildRequest] 请求构建失败: %v", apiType, err)
				return false, "", 0, nil, nil, fmt.Errorf("request build failed: %w", err)
			}
			req = WithRequestLogContext(req, c)
			budget := requestRetryBudget(c)
			if err := budget.Consume(); err != nil {
				return false, "", 0, lastFailoverError, nil, err
			}
			originalReasoningEffort := extractReasoningEffortForLog(requestBody)
			actualReasoningEffort := extractActualReasoningEffortForLog(req)

			// 记录请求开始
			channelScheduler.RecordRequestStart(currentBaseURL, apiKey, metricsServiceType, kind)

			// 计算本次尝试的 metricsKey（与统计同源的身份指纹）
			metricsKey := metrics.GenerateMetricsIdentityKey(currentBaseURL, apiKey, metricsServiceType)

			// 创建 pending 状态日志（附带代理上下文与会话标识，用于 subagent 观测）
			logRequestID := CreatePendingLog(channelLogStore, metricsKey, channelIndex, upstream.Name, redirectedModel, originalModel, originalReasoningEffort, actualReasoningEffort, apiKey, currentBaseURL, apiType, operation, metrics.RequestSourceProxy, AgentContextFromGin(c), SessionIDFromGin(c), append([]ChannelLogOption{WithStreamMode(isStream)}, tryOpts.channelLogOptions...)...)

			if logRequestID == "" {
				logRequestID = GenerateRequestID()
			}
			selectionReason := ""
			for _, option := range tryOpts.channelLogOptions {
				log := &metrics.ChannelLog{}
				option(log)
				selectionReason = log.SelectionReason
				c.Set("ccxRoutingSelectionSummary", log.SelectionTraceSummary)
			}
			StartRoutingAttempt(c, req, upstream, model, logRequestID, selectionReason, mappingDecision)
			tracker := routingTracker(c)
			bindRoutingAttemptKey(tracker, logRequestID, apiKey, req)

			// TCP 建连开始即计数：将活跃度统计提前到发起上游请求之前
			requestID := metricsManager.RecordRequestConnectedWithRole(currentBaseURL, apiKey, metricsServiceType, redirectedModel, c.GetBool("ccxSubagentRoutingApplied"))
			attemptStartedAt := time.Now()

			lifecycleTrace := &RequestLifecycleTrace{
				OnConnected: func() {
					UpdateLogStatus(channelLogStore, metricsKey, logRequestID, metrics.StatusConnecting)
				},
				OnFirstResponseByte: func() {
					recordRoutingFirstByte(tracker, logRequestID, time.Since(attemptStartedAt))
					metricsManager.RecordRequestFirstByte(currentBaseURL, apiKey, metricsServiceType, requestID, time.Since(attemptStartedAt))
					UpdateLogStatus(channelLogStore, metricsKey, logRequestID, metrics.StatusFirstByte)
				},
			}
			var budgetTimer *time.Timer
			if budget != nil {
				budgetCtx, cancel := context.WithCancelCause(req.Context())
				defer cancel(nil)
				budgetTimer = time.AfterFunc(time.Until(budget.deadline), func() { cancel(context.DeadlineExceeded) })
				defer budgetTimer.Stop()
				req = req.WithContext(budgetCtx)
			}
			send := sendWithStreamUsageFallback
			if kind == scheduler.ChannelKindChat {
				send = SendRequestWithLifecycleTrace // Chat 原生入口保持客户端正文不变
			}
			resp, err := send(req, upstream, envCfg, isStream, apiType, lifecycleTrace)
			if resp != nil {
				// 站点用量校准按上游请求标识精确匹配，失败与取消的尝试同样需要记录。
				metricsManager.RecordRequestUpstreamID(currentBaseURL, apiKey, metricsServiceType, requestID, resp.Header.Get(metrics.UpstreamRequestIDHeader))
			}
			if budgetTimer != nil {
				if isStream {
					budgetTimer.Stop()
					remainingMs := int(time.Until(budget.deadline).Milliseconds())
					if remainingMs < 1 {
						remainingMs = 1
					}
					if upstreamCopy.StreamFirstContentTimeoutMs <= 0 || upstreamCopy.StreamFirstContentTimeoutMs > remainingMs {
						upstreamCopy.StreamFirstContentTimeoutMs = remainingMs
					}
				}
				if errors.Is(context.Cause(req.Context()), context.DeadlineExceeded) {
					err = context.DeadlineExceeded
					if resp != nil {
						_ = resp.Body.Close()
					}
				}
			}
			if err != nil {
				lastError = err
				// 区分客户端取消和真实渠道故障（统一口径）
				if isClientSideError(err) {
					// 客户端取消：不计入失败，不触发 failover
					metricsManager.RecordRequestFinalizeClientCancel(currentBaseURL, apiKey, metricsServiceType, requestID)
					channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
					// 完成日志记录（客户端取消）
					completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, 0, false, "client canceled", isRetryAttempt)
					RequestLogf(c, "[%s-Cancel] 请求已取消（SendRequest 阶段）", apiType)
					return true, "", 0, nil, nil, err
				}
				// 真实渠道故障：计入失败，继续 failover
				failedKeys[apiKey] = true
				if !upstream.CircuitBreakerDisabled {
					cfgManager.MarkKeyAsFailed(apiKey, apiType)
				}
				metricsManager.RecordRequestFinalizeFailureWithClass(currentBaseURL, apiKey, metricsServiceType, requestID, metrics.FailureClassRetryable)
				channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
				if markURLFailure != nil {
					markURLFailure(currentBaseURL)
				}
				// 记录渠道日志
				// 完成日志记录
				completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, 0, false, err.Error(), isRetryAttempt)
				RequestLogf(c, "[%s-Key] 警告: API密钥失败: %v", apiType, err)
				continue
			}

			// 配额响应只影响本次出站使用的凭证；5xx 服务退避仍可冷却渠道。
			// 未分组 Key 的冷却记在 Key 全局限速器上，所有协议、所有渠道一同避开；配额组冷却仍在本渠道内共享。
			if rateLimitMgr != nil {
				now := time.Now()
				if resp.StatusCode >= 500 && upstream.IsRateLimitAutoFromHeadersEnabled() {
					channelLimiter.ApplyUpstreamHints(resp.Header, resp.StatusCode, now)
				} else if keypool.AutoFromHeaders(*upstream, keyRateLimit) {
					limiter := rateLimitMgr.ForCredential(keypool.CredentialScope(apiKey), keypool.CredentialLimits(keyRateLimit))
					if selection.QuotaGroup != "" {
						limiter = rateLimitMgr.GetScoped(apiType, upstream.ChannelUID, selection.LimiterScope)
						if limiter == nil {
							limiter = rateLimitMgr.GetOrCreateScoped(apiType, upstream.ChannelUID, selection.LimiterScope, ratelimit.Config{})
						}
					}
					limiter.ApplyUpstreamHints(resp.Header, resp.StatusCode, now)
				}
			}

			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				respBodyBytes, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				respBodyBytes = utils.DecompressGzipIfNeeded(resp, respBodyBytes)

				// 记录错误响应头（用于诊断限流 header）
				LogUpstreamResponseHeaders(c, resp, envCfg, apiType)

				shouldFailover, isQuotaRelated := ShouldRetryWithNextKeyWithLogTag(resp.StatusCode, respBodyBytes, cfgManager.GetFuzzyModeEnabled(), apiType, RequestLogTag(c))
				availability := parseUpstreamAvailability(respBodyBytes)
				isTemporarilyOverloaded := availability.temporarilyOverloaded()
				isAccountPoolUnavailable := availability.accountPoolUnavailable()
				// 中转网关本地内容审核（new-api/one-api 自建敏感词过滤）：请求内容相关，
				// 与渠道/Key 健康度无关，换渠道可能通过
				isLocalModeration := IsLocalGatewayModerationError(respBodyBytes)

				// 检查是否应永久拉黑该 Key（认证/权限/余额错误）
				blResult := ShouldBlacklistKey(resp.StatusCode, respBodyBytes)
				modelRestriction := !blResult.ShouldBlacklist && redirectedModel != "" && isKeyModelRestrictionError(respBodyBytes)
				if blResult.ShouldBlacklist {
					if !IsBalanceBlacklistReason(blResult.Reason) || upstream.IsAutoBlacklistBalanceEnabled() {
						blacklistMessage := blResult.Message
						if strings.EqualFold(apiType, "Vectors") {
							blacklistMessage = errorBodySummaryForLog(apiType, resp.StatusCode, respBodyBytes)
						}
						if err := cfgManager.BlacklistKeyUntil(apiType, channelIndex, apiKey, blResult.Reason, blacklistMessage, blResult.RecoverAt); err != nil {
							RequestLogf(c, "[%s-Blacklist] 拉黑 Key 失败: %v", apiType, err)
						} else {
							excludedAcrossURLs[apiKey] = true
						}
					}
				} else if modelRestriction {
					// 只限制原渠道的 Key 与实际模型，避免在途请求写回到已替换的渠道。
					summary := errorBodySummaryForLog(apiType, resp.StatusCode, respBodyBytes)
					snapshot := config.RequestChannelSnapshot(channelIndex, upstream)
					if err := cfgManager.DisableKeyModel(apiType, channelIndex, apiKey, redirectedModel, "model_not_found", summary, "", snapshot); err != nil {
						RequestLogf(c, "[%s-KeyModel] 限制 (Key,模型) 组合失败: %v", apiType, err)
					} else {
						excludedAcrossURLs[apiKey] = true
					}
				}

				if shouldFailover {
					lastError = fmt.Errorf("上游错误: %d", resp.StatusCode)
					failedKeys[apiKey] = true
					if !modelRestriction && !upstream.CircuitBreakerDisabled {
						cfgManager.MarkKeyAsFailed(apiKey, apiType)
					}
					failureClass := metrics.FailureClassRetryable
					if isQuotaRelated {
						failureClass = metrics.FailureClassQuota
					}
					if isTemporarilyOverloaded || isAccountPoolUnavailable {
						failureClass = metrics.FailureClassOverloaded
					}
					if isLocalModeration || modelRestriction {
						// 本地审核或模型不匹配仍可换候选，但不代表当前 Key 故障。
						failureClass = metrics.FailureClassNonRetryable
					}
					metricsManager.RecordRequestFinalizeFailureWithClass(currentBaseURL, apiKey, metricsServiceType, requestID, failureClass)
					channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
					if !modelRestriction && markURLFailure != nil {
						markURLFailure(currentBaseURL)
					}
					errorSummary := errorBodySummaryForLog(apiType, resp.StatusCode, respBodyBytes)
					if errorSummary != "" {
						RequestLogf(c, "[%s-Key] 上游错误详情摘要: channel=[%d] %s, key=%s, summary=%s", apiType, channelIndex, upstream.Name, utils.MaskAPIKey(apiKey), errorSummary)
					}
					RequestLogf(c, "[%s-Key] 警告: API密钥失败 (状态: %d)，尝试下一个密钥", apiType, resp.StatusCode)

					lastFailoverError = &FailoverError{
						Status:      resp.StatusCode,
						Body:        respBodyBytes,
						Kind:        kind,
						ServiceType: upstream.ServiceType,
					}

					// 记录渠道日志
					channelErrorInfo := string(respBodyBytes)
					if strings.EqualFold(apiType, "Vectors") {
						channelErrorInfo = errorBodySummaryForLog(apiType, resp.StatusCode, respBodyBytes)
					}
					completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, resp.StatusCode, false, channelErrorInfo, isRetryAttempt)

					if modelRestriction {
						// 不把模型限制扩大到同额度组的其他 Key 或整个渠道。
						continue
					}
					if isQuotaRelated {
						deprioritizeCandidates[apiKey] = true
						if selection.QuotaGroup != "" {
							failedQuotaGroups[selection.QuotaGroup] = true
						}
					}
					// 中转网关本地审核：过滤在网关侧前置执行且与 Key 无关，同渠道换 Key
					// 必然同样被拦，无意义；冷却渠道后直接切下一个渠道（词库各站独立，
					// 换渠道可能通过）。冷却同时阻断客户端重试时再次选中本渠道。
					if isLocalModeration {
						channelLimiter.SetCooldown(time.Now().Add(upstreamLocalModerationCooldown))
						RequestLogf(c, "[%s-Channel] 渠道 [%d] %s 命中网关本地内容审核，冷却 %s 并尝试下一个渠道", apiType, channelIndex, upstream.Name, upstreamLocalModerationCooldown)
						return false, "", 0, lastFailoverError, nil, lastError
					}
					if isAccountPoolUnavailable {
						channelLimiter.SetCooldown(time.Now().Add(upstreamAccountPoolCooldown))
						RequestLogf(c, "[%s-Channel] 渠道 [%d] %s 上游账号池不可用，冷却 %s 并尝试下一个渠道", apiType, channelIndex, upstream.Name, upstreamAccountPoolCooldown)
						return false, "", 0, lastFailoverError, nil, lastError
					}
					if isTemporarilyOverloaded {
						channelLimiter.SetCooldown(time.Now().Add(upstreamOverloadedCooldown))
						RequestLogf(c, "[%s-Channel] 渠道 [%d] %s 上游临时过载，冷却 %s 并尝试下一个渠道", apiType, channelIndex, upstream.Name, upstreamOverloadedCooldown)
						return false, "", 0, lastFailoverError, nil, lastError
					}
					continue
				}

				// 非 failover 错误，记录失败指标后返回（请求已处理）
				clientStatusCode := normalizeUpstreamErrorStatus(resp.StatusCode, respBodyBytes)
				channelErrorInfo := string(respBodyBytes)
				if strings.EqualFold(apiType, "Vectors") {
					errorSummary := errorBodySummaryForLog(apiType, resp.StatusCode, respBodyBytes)
					channelErrorInfo = errorSummary
					if errorSummary != "" {
						RequestLogf(c, "[Vectors-UpstreamError] channel=[%d] %s status=%d original_model=%q mapped_model=%q summary=%s",
							channelIndex, upstream.Name, resp.StatusCode, model, redirectedModel, errorSummary)
					}
				}
				metricsManager.RecordRequestFinalizeFailureWithClass(currentBaseURL, apiKey, metricsServiceType, requestID, metrics.FailureClassNonRetryable)
				channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
				// 记录渠道日志
				completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, clientStatusCode, false, channelErrorInfo, isRetryAttempt)
				// 跨协议上游：按入口协议包装错误体；原生路径原样透传上游正文
				c.Data(clientStatusCode, "application/json", UpstreamErrorBodyForClient(kind, upstream.ServiceType, clientStatusCode, respBodyBytes))
				return true, "", 0, nil, nil, nil
			}

			// 成功响应：处理 quota key 降级
			if deprioritizeKey != nil && len(deprioritizeCandidates) > 0 {
				for key := range deprioritizeCandidates {
					deprioritizeKey(key)
				}
			}

			streamingUserID := ""
			if isStream {
				streamingUserID = trackStreamingConversation(c, channelScheduler, kind, model, channelIndex, upstream.Name)
				StartStreamTimeoutObservation(c, channelLogStore, metricsKey, logRequestID, time.Now())
			}
			usage, err = handleSuccess(c, resp, upstreamCopy, requestAPIKey, attemptBody)
			// 真实业务流量是托管渠道可用性的最强证据（探针可能被风控拦截，不能单独定论）
			trafficDiagnostic := ""
			if err != nil {
				trafficDiagnostic = err.Error()
			}
			if !isClientSideError(err) && !isClientWriteDisconnect(err) {
				siteaccess.RecordRealTraffic(*upstreamCopy, string(kind), err == nil, trafficDiagnostic)
			}
			if isStream {
				FinishStreamTimeoutObservation(c)
				if observer := GetStreamTimeoutObserver(c); observer != nil {
					if latency, observed := observer.firstContentLatency(logRequestID); observed {
						metricsManager.RecordRequestFirstContent(currentBaseURL, apiKey, metricsServiceType, requestID, latency)
					}
				}
			}
			if err != nil {
				if isStream && streamingUserID != "" {
					channelScheduler.UpdateConversationStatus(kind, streamingUserID, "active")
				}
				lastError = err
				// 区分客户端错误和渠道故障；errors.As 匹配 rejected，防止未来
				// provider 闭包包装后静默落入「真实渠道故障」分支被逐 Key 重放。
				var rejected *UpstreamRequestRejectedError
				if isClientSideError(err) || isClientWriteDisconnect(err) {
					// 客户端取消/断开：计入总请求数但不计入失败
					metricsManager.RecordRequestFinalizeClientCancel(currentBaseURL, apiKey, metricsServiceType, requestID)
					channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
					RequestLogf(c, "[%s-Cancel] 请求已取消，停止渠道 failover", apiType)
					// 完成日志记录（客户端取消）
					completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, http.StatusOK, false, "client canceled", isRetryAttempt, usage)
				} else if errors.As(err, &rejected) {
					// 上游以流内错误对象明确拒绝本次请求（invalid_request / 上下文超长等
					// 请求侧确定性错误）：与 HTTP 4xx 的「非 failover 错误」分支同一语义，
					// 问题出在请求本身而非渠道-模型健康度。不逐 Key/渠道重放，也不做渠道级
					// 惩罚（不标记 Key/URL 失败、不计模型级熔断），直接返回真实错误。
					metricsManager.RecordRequestFinalizeFailureWithClass(currentBaseURL, apiKey, metricsServiceType, requestID, metrics.FailureClassNonRetryable)
					channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
					completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, http.StatusBadRequest, false, rejected.Error(), isRetryAttempt, usage)
					RequestLogf(c, "[%s-RequestRejected] 上游以流内错误拒绝请求 (Key: %s): %s", apiType, utils.MaskAPIKey(apiKey), rejected.Error())
					// 预检阶段 SSE 头未写：先按客户端协议写出错误体再返回，兑现
					// handled=true 的「已向客户端写回响应」契约，避免终态错误空 200。
					RespondUpstreamRequestRejected(c, apiType, rejected)
					return true, "", 0, nil, usage, err
				} else if errors.Is(err, ErrEmptyStreamResponse) || errors.Is(err, ErrInvalidResponseBody) || errors.Is(err, ErrEmptyNonStreamResponse) || errors.Is(err, ErrStreamFirstContentTimeout) || errors.Is(err, ErrStreamStalled) {
					// 空响应（流式 / 非流式）或无效响应体（如 HTML）或流式首字超时/断流：Header 未发送，可安全 failover
					retryKey := currentBaseURL + "|" + apiKey
					elapsed := time.Since(attemptStartedAt)
					if shouldRetryShortEmptyResponse(kind, err) && !shortEmptyRetried[retryKey] && elapsed <= shortEmptyResponseRetryWindow && !c.Writer.Written() {
						shortEmptyRetried[retryKey] = true
						retrySelection = selection
						retryAPIKey = apiKey
						metricsManager.RecordRequestFinalizeIgnored(currentBaseURL, apiKey, metricsServiceType, requestID)
						channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
						if probeAcquired[retryKey] {
							metricsManager.ReleaseProbe(currentBaseURL, apiKey, metricsServiceType)
							delete(probeAcquired, retryKey)
						}
						completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, http.StatusOK, false, err.Error(), isRetryAttempt, usage)
						RequestLogf(c, "[%s-EmptyResponse-Retry] 上游短空响应 (Key: %s, 耗时: %dms)，同渠道同 Key 重试一次",
							apiType, utils.MaskAPIKey(apiKey), elapsed.Milliseconds())
						continue
					}
					failedKeys[apiKey] = true
					if !upstream.CircuitBreakerDisabled {
						cfgManager.MarkKeyAsFailed(apiKey, apiType)
					}
					metricsManager.RecordRequestFinalizeFailureWithClass(currentBaseURL, apiKey, metricsServiceType, requestID, metrics.FailureClassRetryable)
					channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
					if markURLFailure != nil {
						markURLFailure(currentBaseURL)
					}
					// 记录渠道日志
					completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, http.StatusOK, false, err.Error(), isRetryAttempt, usage)
					RequestLogf(c, "[%s-InvalidResponse] 上游返回无效响应 (Key: %s): %v，尝试下一个密钥", apiType, utils.MaskAPIKey(apiKey), err)
					continue
				} else if blErr, ok := err.(*ErrBlacklistKey); ok {
					// SSE 流内检测到拉黑条件：Header 未发送，可安全 failover + 拉黑 Key
					failedKeys[apiKey] = true
					if !IsBalanceBlacklistReason(blErr.Reason) || upstream.IsAutoBlacklistBalanceEnabled() {
						if blacklistErr := cfgManager.BlacklistKeyUntil(apiType, channelIndex, apiKey, blErr.Reason, blErr.Message, blErr.RecoverAt, config.RequestChannelSnapshot(channelIndex, upstream)); blacklistErr != nil {
							RequestLogf(c, "[%s-Blacklist] 拉黑 Key 失败: %v", apiType, blacklistErr)
						} else {
							excludedAcrossURLs[apiKey] = true
						}
					}
					if !upstream.CircuitBreakerDisabled {
						cfgManager.MarkKeyAsFailed(apiKey, apiType)
					}
					metricsManager.RecordRequestFinalizeFailureWithClass(currentBaseURL, apiKey, metricsServiceType, requestID, metrics.FailureClassRetryable)
					channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
					if markURLFailure != nil {
						markURLFailure(currentBaseURL)
					}
					completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, http.StatusOK, false, fmt.Sprintf("key blacklisted: %s - %s", blErr.Reason, blErr.Message), isRetryAttempt, usage)
					RequestLogf(c, "[%s-Blacklist] SSE 流内错误触发拉黑 (Key: %s, 原因: %s)，尝试下一个密钥", apiType, utils.MaskAPIKey(apiKey), blErr.Reason)
					continue
				} else {
					// 真实渠道故障：计入失败指标
					if !upstream.CircuitBreakerDisabled {
						cfgManager.MarkKeyAsFailed(apiKey, apiType)
					}
					metricsManager.RecordRequestFinalizeFailureWithClass(currentBaseURL, apiKey, metricsServiceType, requestID, metrics.FailureClassRetryable)
					channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
					// 记录渠道日志
					completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, http.StatusOK, false, err.Error(), isRetryAttempt, usage)
					RequestLogf(c, "[%s-Key] 警告: 响应处理失败: %v", apiType, err)
				}
				return true, "", 0, nil, usage, err
			}

			if markURLSuccess != nil {
				markURLSuccess(currentBaseURL)
			}
			c.Set("ccxSuccessfulRequestModel", c.GetString("ccxCurrentSentModel"))
			c.Set("ccxSuccessfulBaseURL", currentBaseURL)
			metricsManager.RecordRequestFinalizeSuccess(currentBaseURL, apiKey, metricsServiceType, requestID, usage)
			channelScheduler.RecordRequestEnd(currentBaseURL, apiKey, metricsServiceType, kind)
			if probeKey := currentBaseURL + "|" + apiKey; probeAcquired[probeKey] {
				metricsManager.ReleaseProbe(currentBaseURL, apiKey, metricsServiceType)
				delete(probeAcquired, probeKey)
			}
			// 记录渠道日志
			completeRoutingLog(c, channelLogStore, metricsKey, logRequestID, http.StatusOK, true, "", isRetryAttempt, usage)
			traceAffinity.RecordSuccessfulCredential(affinityScope, preferredCredential, selection.CredentialID)
			return true, apiKey, originalIdx, nil, usage, nil
		}

		// 当前 BaseURL 的所有 Key 都失败，记录并尝试下一个 BaseURL
		if envCfg.ShouldLog("info") && urlIdx < len(urlResults)-1 {
			RequestLogf(c, "[%s-BaseURL] BaseURL %d/%d 所有 Key 失败，切换到下一个 BaseURL", apiType, urlIdx+1, len(urlResults))
		}
	}

	return false, "", 0, lastFailoverError, nil, lastError
}

func shouldRetryShortEmptyResponse(kind scheduler.ChannelKind, err error) bool {
	if kind != scheduler.ChannelKindMessages {
		return false
	}
	// 上游明确返回了错误对象：同一 Key 立即重试只会得到同样的错误，直接换 Key/渠道
	var streamDataErr *UpstreamStreamDataError
	if errors.As(err, &streamDataErr) {
		return false
	}
	return errors.Is(err, ErrEmptyStreamResponse) || errors.Is(err, ErrEmptyNonStreamResponse)
}

// BuildDefaultURLResults 将 URLs 转为按原始顺序的结果列表（无动态排序）
func BuildDefaultURLResults(urls []string) []warmup.URLLatencyResult {
	results := make([]warmup.URLLatencyResult, len(urls))
	for i, url := range urls {
		results[i] = warmup.URLLatencyResult{
			URL:         url,
			OriginalIdx: i,
			Success:     true,
		}
	}
	return results
}

func waitForHalfOpenProbe(ctx context.Context, metricsManager *metrics.MetricsManager, baseURL, apiKey, serviceType string) (bool, metrics.CircuitState) {
	if metricsManager == nil {
		return false, metrics.CircuitStateOpen
	}

	timer := time.NewTimer(halfOpenProbeWaitTimeout)
	defer timer.Stop()
	ticker := time.NewTicker(halfOpenProbePollInterval)
	defer ticker.Stop()

	lastState := metrics.CircuitStateHalfOpen
	for {
		select {
		case <-ctx.Done():
			return false, lastState
		case <-timer.C:
			return false, lastState
		case <-ticker.C:
			lastState = metricsManager.GetKeyCircuitState(baseURL, apiKey, serviceType)
			if lastState != metrics.CircuitStateHalfOpen {
				return false, lastState
			}
			if metricsManager.TryAcquireProbe(baseURL, apiKey, serviceType) {
				return true, metrics.CircuitStateHalfOpen
			}
		}
	}
}

func selectAttemptAPIKey(channelScheduler *scheduler.ChannelScheduler, kind scheduler.ChannelKind, upstream *config.UpstreamConfig, failedKeys map[string]bool, failedQuotaGroups map[string]bool, model, preferredCredential string, fallback NextAPIKeyFunc) (keypool.Selection, string, error) {
	var ready, high, full []keypool.Selection
	now := time.Now()
	for _, candidate := range keypool.CandidatesForModel(upstream, failedKeys, model) {
		if failedQuotaGroups[candidate.QuotaGroup] {
			continue
		}
		selection := keypool.Selection{
			APIKey:         candidate.APIKey,
			CredentialID:   keypool.LimiterScope(candidate.APIKey, ""),
			CredentialName: candidate.Config.Name,
			QuotaGroup:     candidate.QuotaGroup,
			LimiterScope:   candidate.Scope,
			Config:         candidate.Config,
		}
		deferred, ratio, cooling := channelScheduler.CredentialRateLimitLoad(kind, upstream, candidate, now)
		if cooling {
			continue
		}
		if selection.CredentialID == preferredCredential && ratio < 1 {
			return selection, selection.APIKey, nil
		}
		switch {
		case ratio >= 1:
			full = append(full, selection)
		case deferred:
			high = append(high, selection)
		default:
			ready = append(ready, selection)
		}
	}

	for _, tier := range [][]keypool.Selection{ready, high, full} {
		if len(tier) == 0 {
			continue
		}
		if keypool.HasEffectiveConfig(upstream) {
			return tier[0], tier[0].APIKey, nil
		}
		// 无 Key 级配置时仍沿用原有顺序与临时失败恢复，但只在当前水位层选择。
		filtered := *upstream
		filtered.APIKeys = make([]string, 0, len(tier))
		for _, candidate := range tier {
			filtered.APIKeys = append(filtered.APIKeys, candidate.APIKey)
		}
		key, err := fallback(&filtered, failedKeys)
		if err != nil {
			return keypool.Selection{}, "", err
		}
		for _, candidate := range tier {
			if candidate.APIKey == key {
				return candidate, key, nil
			}
		}
	}

	return keypool.Selection{}, "", fmt.Errorf("上游 %s 没有可用的API密钥", upstream.Name)
}

func trackStreamingConversation(c *gin.Context, channelScheduler *scheduler.ChannelScheduler, kind scheduler.ChannelKind, model string, channelIndex int, channelName string) string {
	if c == nil || channelScheduler == nil {
		return ""
	}

	lastUserMsg, _ := c.Get("lastUserMessage")
	lastUserMsgStr, _ := lastUserMsg.(string)
	lastUserMsgs, _ := c.Get("lastUserMessages")
	lastUserMessages, _ := lastUserMsgs.([]string)
	userMsgCount, _ := c.Get("userMessageCount")
	userMsgCountInt, _ := userMsgCount.(int)
	if lastUserMsgStr == "" && userMsgCountInt == 0 {
		return ""
	}

	userID, _, agentRole, ok := RequestConversationContextFromGin(c)
	if !ok || userID == "" {
		return ""
	}
	if agentCtx := AgentContextFromGin(c); agentCtx != nil && agentRole == "" {
		agentRole = agentCtx.RoutingRole()
	}

	channelScheduler.TrackConversationWithStatusAndMessages(kind, userID, model, channelIndex, channelName, "", lastUserMsgStr, lastUserMessages, userMsgCountInt, agentRole, "streaming", AgentContextFromGin(c))
	return userID
}
