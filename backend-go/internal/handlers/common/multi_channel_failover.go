package common

import (
	"fmt"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/gin-gonic/gin"
)

// MultiChannelAttemptResult 描述一次"选中渠道"的尝试结果（用于多渠道 failover 外壳复用）。
type MultiChannelAttemptResult struct {
	Handled           bool
	Attempted         bool
	SuccessKey        string
	SuccessBaseURLIdx int
	FailoverError     *FailoverError
	Usage             *types.Usage
	LastError         error
	ResponseText      string
}

// TrySelectedChannelFunc 尝试一次选中的渠道，返回该渠道的尝试结果。
type TrySelectedChannelFunc func(selection *scheduler.SelectionResult) MultiChannelAttemptResult

// OnMultiChannelHandledFunc 在请求被"处理完成"时回调（成功或非 failover 错误都会触发）。
type OnMultiChannelHandledFunc func(selection *scheduler.SelectionResult, result MultiChannelAttemptResult)

// HandleAllFailedFunc 处理"所有渠道都失败"的返回逻辑（不同入口可能有不同错误格式）。
type HandleAllFailedFunc func(c *gin.Context, failoverErr *FailoverError, lastError error)

func ShouldUseMultiChannel(c *gin.Context, channelScheduler *scheduler.ChannelScheduler, kind scheduler.ChannelKind) bool {
	if channelScheduler.IsMultiChannelMode(kind) {
		return true
	}
	agentCtx := AgentContextFromGin(c)
	if agentCtx == nil {
		return false
	}
	return channelScheduler.HasSubagentRouting(kind, agentCtx.AgentRole, agentCtx.Confidence)
}

// HandleMultiChannelFailover 处理多渠道 failover 外壳逻辑（选渠道 + 聚合错误 + Trace 亲和）。
// 具体"渠道内 Key/BaseURL 轮转"由 trySelectedChannel 实现（通常调用 TryUpstreamWithAllKeys）。
func HandleMultiChannelFailover(
	c *gin.Context,
	envCfg *config.EnvConfig,
	channelScheduler *scheduler.ChannelScheduler,
	kind scheduler.ChannelKind,
	apiType string,
	userID string,
	model string,
	agentRole string,
	trySelectedChannel TrySelectedChannelFunc,
	onHandled OnMultiChannelHandledFunc,
	handleAllFailed HandleAllFailedFunc,
) {
	HandleMultiChannelFailoverWithContextRequirement(c, envCfg, channelScheduler, kind, apiType, userID, model, nil, agentRole, trySelectedChannel, onHandled, handleAllFailed)
}

// HandleMultiChannelFailoverWithContextRequirement 处理带上下文需求的多渠道 failover。
// agentRole 用于角色感知 override 查找与 trace affinity 隔离（"" | "main" | "subagent" | "security_monitor" | "session_naming"）。
func HandleMultiChannelFailoverWithContextRequirement(
	c *gin.Context,
	envCfg *config.EnvConfig,
	channelScheduler *scheduler.ChannelScheduler,
	kind scheduler.ChannelKind,
	apiType string,
	userID string,
	model string,
	contextRequirement *scheduler.ContextRequirement,
	agentRole string,
	trySelectedChannel TrySelectedChannelFunc,
	onHandled OnMultiChannelHandledFunc,
	handleAllFailed HandleAllFailedFunc,
) {
	HandleMultiChannelFailoverWithSelectionFilter(
		c,
		envCfg,
		channelScheduler,
		kind,
		apiType,
		userID,
		model,
		contextRequirement,
		agentRole,
		nil,
		trySelectedChannel,
		onHandled,
		handleAllFailed,
	)
}

func HandleMultiChannelFailoverWithSelectionFilter(
	c *gin.Context,
	envCfg *config.EnvConfig,
	channelScheduler *scheduler.ChannelScheduler,
	kind scheduler.ChannelKind,
	apiType string,
	userID string,
	model string,
	contextRequirement *scheduler.ContextRequirement,
	agentRole string,
	candidateFilter scheduler.CandidateFilterFunc,
	trySelectedChannel TrySelectedChannelFunc,
	onHandled OnMultiChannelHandledFunc,
	handleAllFailed HandleAllFailedFunc,
) {
	if c == nil || envCfg == nil || channelScheduler == nil || trySelectedChannel == nil {
		return
	}
	if handleAllFailed == nil {
		handleAllFailed = func(c *gin.Context, failoverErr *FailoverError, lastError error) {
			HandleAllChannelsFailed(c, false, failoverErr, lastError, apiType)
		}
	}

	var lastError error
	var lastFailoverError *FailoverError
	hasImageContent := false
	preserveTraceAffinity := false
	if body := GetEffectiveRequestBody(c, nil); len(body) > 0 {
		hasImageContent = HasImageContent(c, body)
		preserveTraceAffinity = kind == scheduler.ChannelKindResponses && RequiresResponsesSourceAffinity(body)
	}

	agentConfidence := ""
	if agentCtx := AgentContextFromGin(c); agentCtx != nil {
		agentConfidence = agentCtx.Confidence
	}
	cfg := channelScheduler.ConfigSnapshot()
	subagentRouting, applySubagentRouting := config.ResolveSubagentRouting(cfg, string(kind), agentRole, agentConfidence)
	// 子代理池耗尽后按普通请求退回普通池：原请求模型、普通候选链，本次已失败渠道不再重试
	subagentPolicyActive := applySubagentRouting
	phases := []bool{applySubagentRouting}
	if SubagentPoolFallbackAllowed(c, subagentRouting, applySubagentRouting, preserveTraceAffinity) {
		phases = append(phases, false)
	} else if applySubagentRouting && preserveTraceAffinity && kind == scheduler.ChannelKindResponses && channelScheduler.SubagentContinuationFellBack(userID, agentRole) {
		// 上一轮已退回普通池成功，加密续轮跟随该来源按普通请求处理
		phases = []bool{false}
	}
	var baseRequirement scheduler.ContextRequirement
	if contextRequirement != nil {
		baseRequirement = *contextRequirement
	}
	subagentFailedChannels := make(map[int]bool)
	for phaseIndex, applySubagentRouting := range phases {
		if phaseIndex > 0 {
			if contextRequirement != nil {
				*contextRequirement = baseRequirement
			}
			RequestLogf(c, "[%s-SubagentFallback] 子代理渠道池无可用渠道或均已失败，按普通请求改用普通渠道池", apiType)
		}
		channelScheduler.ApplySubagentRoutingProfile(contextRequirement, subagentRouting, applySubagentRouting, cfg)
		SetSubagentRoutingContext(c, subagentRouting, applySubagentRouting, subagentPolicyActive && !applySubagentRouting)
		maxChannelAttempts := channelScheduler.GetActiveChannelCount(kind, cfg)
		if applySubagentRouting && subagentRouting != nil {
			maxChannelAttempts = len(subagentRouting.Channels)
			if maxChannelAttempts < 1 {
				maxChannelAttempts = 1
			}
		}
		targets := []string{model}
		policy := channelScheduler.ModelFallbackPolicy(kind, model, c.Param("routePrefix"), cfg)
		if applySubagentRouting && subagentRouting != nil && (strings.TrimSpace(subagentRouting.Model) != "" || preserveTraceAffinity) {
			policy = nil
		}
		if c.GetHeader("X-Channel") != "" {
			policy = nil
		}
		if policy != nil {
			targets = policy.Models
			attempts, seconds := policy.MaxAttempts, policy.MaxWaitSeconds
			if attempts <= 0 || attempts > 30 {
				attempts = 6
			}
			if seconds <= 0 || seconds > 300 {
				seconds = 90
			}
			c.Set(retryBudgetContextKey, &retryBudget{remaining: attempts, deadline: time.Now().Add(time.Duration(seconds) * time.Second)})
		}
		for targetIndex, target := range targets {
			c.Set("ccxRoutingEffectiveModel", target)
			c.Set("ccxRoutingPolicy", policy != nil)
			failedChannels := make(map[int]bool)
			if phaseIndex > 0 {
				for index := range subagentFailedChannels {
					failedChannels[index] = true
				}
			}
			filter := candidateFilter
			if policy != nil {
				filter = exactTargetFilter(target, targetIndex == 0 && agentRole == "subagent", candidateFilter)
			}

			for channelAttempt := 0; channelAttempt < maxChannelAttempts; channelAttempt++ {
				// 检查客户端是否已断开连接
				select {
				case <-c.Request.Context().Done():
					if envCfg.ShouldLog("info") {
						RequestLogf(c, "[%s-Cancel] 请求已取消，停止渠道 failover", apiType)
					}
					return
				default:
					// 继续正常流程
				}

				selection, err := channelScheduler.SelectChannelWithOptions(c.Request.Context(), scheduler.SelectionOptions{
					UserID:                userID,
					FailedChannels:        failedChannels,
					Kind:                  kind,
					Model:                 target,
					RoutePrefix:           c.Param("routePrefix"),
					ChannelName:           c.GetHeader("X-Channel"),
					ContextRequirement:    contextRequirement,
					HasImageContent:       hasImageContent,
					PreserveTraceAffinity: preserveTraceAffinity,
					AgentRole:             agentRole,
					AgentConfidence:       agentConfidence,
					SubagentRouting:       subagentRouting,
					ApplySubagentRouting:  applySubagentRouting,
					ConfigSnapshot:        &cfg,
					CandidateFilter:       filter,
				})
				if err != nil {
					lastError = err
					break
				}

				hasSubagentModel := agentRole == "subagent" && selection.Upstream != nil && strings.TrimSpace(selection.Upstream.SubagentModel) != ""
				c.Set("ccxRoutingPolicy", policy != nil && !hasSubagentModel)
				if policy != nil && selection.Upstream != nil && !hasSubagentModel {
					selection.Upstream = selection.Upstream.Clone()
					if selection.Upstream.ModelMapping == nil {
						selection.Upstream.ModelMapping = map[string]string{}
					}
					selection.Upstream.ModelMapping[model] = target
					RequestLogf(c, "[%s-ModelFallback] 请求模型 %s -> 用户指定目标 %s", apiType, model, target)
				}
				upstream := selection.Upstream
				channelIndex := selection.ChannelIndex

				if envCfg.ShouldLog("info") && upstream != nil {
					RequestLogf(c, "[%s-Select] 选择渠道: [%d] %s (原因: %s, 尝试 %d/%d)",
						apiType, channelIndex, upstream.Name, selection.Reason, channelAttempt+1, maxChannelAttempts)
				}
				if envCfg.ShouldLog("debug") {
					if summary := scheduler.FormatSelectionTraceSummary(selection.Trace, 4); summary != "" {
						RequestLogf(c, "[%s-Select-Trace] %s", apiType, summary)
					}
				}

				result := trySelectedChannel(selection)
				if result.Handled {
					lastUserMsg, _ := c.Get("lastUserMessage")
					lastUserMsgStr, _ := lastUserMsg.(string)
					lastUserMsgs, _ := c.Get("lastUserMessages")
					lastUserMessages, _ := lastUserMsgs.([]string)
					userMsgCount, _ := c.Get("userMessageCount")
					userMsgCountInt, _ := userMsgCount.(int)

					// 只有真正成功的普通请求才设置 Trace 亲和并追踪对话；title 请求没有用户消息，不污染卡片状态。
					if result.SuccessKey != "" && (lastUserMsgStr != "" || userMsgCountInt > 0) {
						// 含图请求成功不写普通 Trace 亲和，避免一次视觉请求覆盖文本亲和
						if kind == scheduler.ChannelKindImages || !HasImageContentCached(c) {
							// 角色已纳入 key 生成，支持多角色隔离亲和
							channelScheduler.SetTraceAffinityForRequirement(userID, channelIndex, kind, agentRole, contextRequirement)
						}
						channelName := ""
						if upstream != nil {
							channelName = upstream.Name
						}
						channelScheduler.TrackConversationWithMessages(kind, userID, model, channelIndex, channelName, "", lastUserMsgStr, lastUserMessages, userMsgCountInt, agentRole, AgentContextFromGin(c))
						if kind == scheduler.ChannelKindResponses {
							channelScheduler.RecordSuccessfulResponse(userID, model, agentRole, channelIndex, upstream, c.GetString("ccxSuccessfulRequestModel"), c.GetString("ccxSuccessfulBaseURL"), c.GetBool(SubagentPoolFallbackKey))
						}
						if envCfg.ShouldLog("debug") {
							RequestLogf(c, "[%s-Conversation-Debug] 已追踪对话: kind=%s, user=%s, model=%s, channel=%d, userMessages=%d, hasFallbackTitle=%t",
								apiType, kind, scheduler.MaskUserIDForLog(userID), model, channelIndex, userMsgCountInt, lastUserMsgStr != "")
						}
					}
					if onHandled != nil {
						onHandled(selection, result)
					}
					return
				}

				failedChannels[channelIndex] = true
				if phaseIndex == 0 && applySubagentRouting {
					subagentFailedChannels[channelIndex] = true
				}

				if result.FailoverError != nil {
					lastFailoverError = result.FailoverError
					if upstream != nil {
						lastError = fmt.Errorf("渠道 [%d] %s 失败", channelIndex, upstream.Name)
					} else {
						lastError = fmt.Errorf("渠道 [%d] 失败", channelIndex)
					}
				} else if result.LastError != nil {
					lastError = result.LastError
				}

				if result.Attempted && upstream != nil {
					RequestLogf(c, "[%s-Failover] 警告: 渠道 [%d] %s 所有密钥都失败，尝试下一个渠道", apiType, channelIndex, upstream.Name)
				}
			}

		}
	}

	RequestLogf(c, "[%s-Error] 所有渠道都失败了", apiType)
	handleAllFailed(c, lastFailoverError, lastError)
}

// SubagentPoolFallbackAllowed 判断子代理池耗尽后能否按普通请求退回普通池。
// Responses 加密续轮必须回到成功来源，显式 X-Channel 不自动换渠道，两者均不退回。
func SubagentPoolFallbackAllowed(c *gin.Context, policy *config.SubagentRoutingPolicy, apply, preserveTraceAffinity bool) bool {
	return apply && policy != nil && !preserveTraceAffinity && c.GetHeader("X-Channel") == ""
}

// SubagentPoolFallbackKey 标记子代理请求已退回普通池，成功来源据此让续轮按普通请求处理。
const SubagentPoolFallbackKey = "ccxSubagentPoolFallback"

// SetSubagentRoutingContext 记录本次尝试是否应用子代理策略及是否为普通池退回，供渠道日志与成功来源使用。
func SetSubagentRoutingContext(c *gin.Context, policy *config.SubagentRoutingPolicy, apply, regularPoolFallback bool) {
	c.Set("ccxSubagentRoutingApplied", apply)
	c.Set(SubagentPoolFallbackKey, regularPoolFallback)
	model := ""
	if apply && policy != nil {
		model = policy.Model
	}
	c.Set("ccxSubagentRoutingModel", model)
}
