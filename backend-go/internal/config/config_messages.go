package config

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/utils"
)

// ============== Messages 渠道方法 ==============

// GetCurrentUpstream 获取当前上游配置
// 优先选择第一个 active 状态的渠道，若无则回退到第一个渠道
func (cm *ConfigManager) GetCurrentUpstream() (*UpstreamConfig, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if len(cm.config.Upstream) == 0 {
		return nil, fmt.Errorf("未配置任何上游渠道")
	}

	// 优先选择第一个 active 状态的渠道
	for i := range cm.config.Upstream {
		status := cm.config.Upstream[i].Status
		if status == "" || status == "active" {
			return &cm.config.Upstream[i], nil
		}
	}

	// 没有 active 渠道，回退到第一个渠道
	return &cm.config.Upstream[0], nil
}

// GetCurrentUpstreamWithIndex 获取当前上游配置及其索引
func (cm *ConfigManager) GetCurrentUpstreamWithIndex() (*UpstreamConfig, int, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if len(cm.config.Upstream) == 0 {
		return nil, 0, fmt.Errorf("未配置任何上游渠道")
	}

	for i := range cm.config.Upstream {
		status := cm.config.Upstream[i].Status
		if status == "" || status == "active" {
			return &cm.config.Upstream[i], i, nil
		}
	}

	return &cm.config.Upstream[0], 0, nil
}

// AddUpstream 添加上游
func (cm *ConfigManager) AddUpstream(upstream UpstreamConfig, source ...ChannelSource) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := checkChannelCopySource(cm.config.Upstream, source); err != nil {
		return err
	}

	if err := validateChannelRates(upstream.GroupMultiplier, upstream.RechargeRate); err != nil {
		return err
	}

	// 检查 Name 是否已存在
	for _, existing := range cm.config.Upstream {
		if existing.Name == upstream.Name {
			return fmt.Errorf("渠道名称 '%s' 已存在", upstream.Name)
		}
	}

	// 新建渠道默认设为 active
	if upstream.Status == "" {
		upstream.Status = "active"
	}

	upstream.ServiceType = normalizeUpstreamServiceType(upstream.ServiceType, "claude")
	authHeader, err := applyAuthHeader(upstream.AuthHeader)
	if err != nil {
		return err
	}
	upstream.AuthHeader = authHeader
	if err := validateRequestTimeoutMs(upstream.RequestTimeoutMs); err != nil {
		return err
	}
	if err := validateResponseHeaderTimeoutMs(upstream.ResponseHeaderTimeoutMs); err != nil {
		return err
	}
	if upstream.RateLimitRPM < 0 || upstream.RateLimitBurst < 0 || upstream.RateLimitMaxConcurrent < 0 {
		return fmt.Errorf("限速参数不能为负数")
	}
	if err := validateStreamTimeouts(upstream.StreamFirstContentTimeoutMs, upstream.StreamInactivityTimeoutMs, upstream.StreamToolCallIdleTimeoutMs); err != nil {
		return err
	}

	// 去重 API Keys 和 Base URLs
	upstream.APIKeys = deduplicateStrings(upstream.APIKeys)
	upstream.APIKeyConfigs = normalizeAPIKeyConfigs(upstream.APIKeys, upstream.APIKeyConfigs)
	upstream.BaseURL = utils.CanonicalBaseURL(upstream.BaseURL, upstream.ServiceType)
	upstream.BaseURLs = deduplicateBaseURLs(upstream.BaseURLs, upstream.ServiceType)
	applyDefaultBaseURL(&upstream)

	upstream.ChannelUID = newChannelUID()
	next := cm.config
	next.Upstream = append([]UpstreamConfig{upstream}, next.Upstream...)
	next.cloneOtherChannelLists(&next.Upstream)
	appendSubagentChannelLocked(&next, "messages", upstream.ChannelUID)

	if err := cm.saveConfigLocked(next); err != nil {
		return err
	}

	log.Printf("[Config-Upstream] 已添加上游: %s", upstream.Name)
	return nil
}

// UpdateUpstream 更新上游
// 返回值：shouldResetMetrics 表示是否需要重置渠道指标（熔断状态）
func (cm *ConfigManager) UpdateUpstream(index int, updates UpstreamUpdate, expectedUID ...string) (shouldResetMetrics bool, err error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := checkChannelIdentity(cm.config.Upstream, index, expectedUID); err != nil {
		return false, err
	}
	if index < 0 || index >= len(cm.config.Upstream) {
		return false, fmt.Errorf("无效的上游索引: %d", index)
	}

	if err := validateChannelRates(updates.GroupMultiplier.Value, updates.RechargeRate.Value); err != nil {
		return false, err
	}

	if err := validateSiteChannelIdentity(cm.config.Upstream[index], updates); err != nil {
		return false, err
	}

	next, upstream := cm.config.forChannelUpdate("messages", index)
	upstream.ServiceType = normalizeUpstreamServiceType(upstream.ServiceType, "claude")
	serviceType := upstream.ServiceType
	if updates.ServiceType != nil {
		serviceType = normalizeUpstreamServiceType(*updates.ServiceType, "claude")
	}

	if updates.Name != nil {
		upstream.Name = *updates.Name
	}
	if updates.BaseURL != nil {
		upstream.BaseURL = utils.CanonicalBaseURL(*updates.BaseURL, serviceType)
		if updates.BaseURLs == nil {
			upstream.BaseURLs = nil
		}
	}
	if updates.BaseURLs != nil {
		upstream.BaseURLs = deduplicateBaseURLs(updates.BaseURLs, serviceType)
	}
	if updates.ServiceType != nil {
		upstream.ServiceType = serviceType
	}
	applyDefaultBaseURL(upstream)
	if updates.AuthHeader != nil {
		authHeader, err := applyAuthHeader(*updates.AuthHeader)
		if err != nil {
			return false, err
		}
		upstream.AuthHeader = authHeader
	}
	if updates.Description != nil {
		upstream.Description = *updates.Description
	}
	if updates.Website != nil {
		upstream.Website = *updates.Website
	}
	shouldResetMetrics = applyAPIKeysUpdate(upstream, updates.APIKeys, index, "渠道", updates.BaseAPIKeys)
	applyAPIKeyConfigUpdate(upstream, updates)
	if updates.ModelMapping != nil {
		upstream.ModelMapping = updates.ModelMapping
	}
	applyModelCapabilityUpdates(upstream, updates)
	if updates.ReasoningMapping != nil {
		upstream.ReasoningMapping = updates.ReasoningMapping
	}
	if updates.ReasoningParamStyle != nil {
		upstream.ReasoningParamStyle = *updates.ReasoningParamStyle
	}
	if updates.TextVerbosity != nil {
		upstream.TextVerbosity = *updates.TextVerbosity
	}
	if updates.FastMode != nil {
		upstream.FastMode = *updates.FastMode
	}
	if updates.NormalizeNonstandardChatRoles != nil {
		upstream.NormalizeNonstandardChatRoles = *updates.NormalizeNonstandardChatRoles
	}
	if updates.InsecureSkipVerify != nil {
		upstream.InsecureSkipVerify = *updates.InsecureSkipVerify
	}
	if updates.Priority != nil {
		upstream.Priority = *updates.Priority
	}
	if updates.Status != nil {
		setExplicitChannelStatus(upstream, *updates.Status)
	}
	if updates.PromotionUntil != nil {
		upstream.PromotionUntil = updates.PromotionUntil
	}
	if updates.LowQuality != nil {
		upstream.LowQuality = *updates.LowQuality
	}
	if updates.AutoBlacklistBalance != nil {
		v := *updates.AutoBlacklistBalance
		upstream.AutoBlacklistBalance = &v
	}
	if updates.CircuitBreakerDisabled != nil {
		upstream.CircuitBreakerDisabled = *updates.CircuitBreakerDisabled
	}
	if updates.NormalizeMetadataUserID != nil {
		v := *updates.NormalizeMetadataUserID
		upstream.NormalizeMetadataUserID = &v
	}
	if updates.StripBillingHeader != nil {
		v := *updates.StripBillingHeader
		upstream.StripBillingHeader = &v
	}
	if updates.StripEmptyTextBlocks != nil {
		upstream.StripEmptyTextBlocks = *updates.StripEmptyTextBlocks
	}
	if updates.NormalizeSystemRoleToTopLevel != nil {
		upstream.NormalizeSystemRoleToTopLevel = *updates.NormalizeSystemRoleToTopLevel
	}
	if updates.CodexNativeToolPassthrough != nil {
		upstream.CodexNativeToolPassthrough = *updates.CodexNativeToolPassthrough
	}
	if updates.ResponsesReasoningFold != nil {
		upstream.ResponsesReasoningFold = *updates.ResponsesReasoningFold
	}
	if updates.CodexToolCompat != nil {
		v := *updates.CodexToolCompat
		upstream.CodexToolCompat = &v
	}
	if updates.StripImageGenerationTool != nil {
		upstream.StripImageGenerationTool = *updates.StripImageGenerationTool
	}
	if updates.InjectDummyThoughtSignature != nil {
		upstream.InjectDummyThoughtSignature = *updates.InjectDummyThoughtSignature
	}
	if updates.StripThoughtSignature != nil {
		upstream.StripThoughtSignature = *updates.StripThoughtSignature
	}
	if updates.PassbackReasoningContent != nil {
		upstream.PassbackReasoningContent = *updates.PassbackReasoningContent
	}
	if updates.PassbackThinkingBlocks != nil {
		upstream.PassbackThinkingBlocks = *updates.PassbackThinkingBlocks
	}
	if updates.CustomHeaders != nil {
		upstream.CustomHeaders = updates.CustomHeaders
	}
	if updates.ProxyURL != nil {
		upstream.ProxyURL = *updates.ProxyURL
	}
	if err := applyTimeoutUpdates(upstream, updates); err != nil {
		return false, err
	}
	if updates.SupportedModels != nil {
		upstream.SupportedModels = updates.SupportedModels
	}
	if updates.RoutePrefix != nil {
		upstream.RoutePrefix = *updates.RoutePrefix
	}
	if updates.NoVision != nil {
		upstream.NoVision = *updates.NoVision
	}
	if updates.NoVisionModels != nil {
		upstream.NoVisionModels = updates.NoVisionModels
	}
	if updates.VisionFallbackModel != nil {
		upstream.VisionFallbackModel = *updates.VisionFallbackModel
	}
	if err := applyRateLimitUpdates(upstream, updates); err != nil {
		return false, err
	}
	if updates.HistoricalImageTurnLimit != nil {
		upstream.HistoricalImageTurnLimit = NormalizeChannelHistoricalImageTurnLimit(*updates.HistoricalImageTurnLimit)

	}

	// 检测配置是否真的发生了变化
	if !cm.hasConfigChanged(cm.config, next) {
		log.Printf("[Config-Upstream] 渠道 [%d] %s 配置未发生实质性变化，跳过保存", index, upstream.Name)
		return shouldResetMetrics, nil
	}

	if err := cm.saveConfigLocked(next); err != nil {
		return false, err
	}

	log.Printf("[Config-Upstream] 已更新上游: [%d] %s", index, cm.config.Upstream[index].Name)
	return shouldResetMetrics, nil
}

// RemoveUpstream 删除上游
func (cm *ConfigManager) RemoveUpstream(index int, expectedUID ...string) (*UpstreamConfig, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if !matchesChannelDeleteUID(cm.config.Upstream, index, expectedUID) {
		return nil, ErrChannelUIDConflict
	}

	if index < 0 || index >= len(cm.config.Upstream) {
		return nil, fmt.Errorf("无效的上游索引: %d", index)
	}

	removed := cm.config.Upstream[index]
	next := cm.config.withClonedChannelLists()
	next.Upstream = append(next.Upstream[:index], next.Upstream[index+1:]...)
	removeSubagentChannelLocked(&next, "messages", removed.ChannelUID)

	if err := cm.saveConfigLocked(next); err != nil {
		return nil, err
	}
	cm.clearFailedKeysForUpstream(&removed, "Messages")

	log.Printf("[Config-Upstream] 已删除上游: %s", removed.Name)
	return &removed, nil
}

// AddAPIKey 添加API密钥
func (cm *ConfigManager) AddAPIKey(index int, apiKey string, expectedUID ...string) error {
	return cm.addChannelAPIKey("Messages", index, apiKey, expectedUID...)
}

// RemoveAPIKey 删除API密钥
func (cm *ConfigManager) RemoveAPIKey(index int, apiKey string, expectedUID ...string) error {
	return cm.removeChannelAPIKey("Messages", index, apiKey, expectedUID...)
}

// MoveAPIKeyToTop 将指定渠道的 API 密钥移到最前面
func (cm *ConfigManager) MoveAPIKeyToTop(upstreamIndex int, apiKey string, expectedUID ...string) error {
	return cm.moveChannelAPIKey("messages", upstreamIndex, apiKey, true, expectedUID...)
}

// MoveAPIKeyToBottom 将指定渠道的 API 密钥移到最后面
func (cm *ConfigManager) MoveAPIKeyToBottom(upstreamIndex int, apiKey string, expectedUID ...string) error {
	return cm.moveChannelAPIKey("messages", upstreamIndex, apiKey, false, expectedUID...)
}

// ReorderUpstreams 重新排序 Messages 渠道优先级
// order 是渠道索引数组，按新的优先级顺序排列（只更新传入的渠道，支持部分排序）
func (cm *ConfigManager) ReorderUpstreams(order []int, expectedUIDs ...[]string) error {
	return cm.reorderChannels("Messages", order, expectedUIDs...)
}

// SetChannelStatus 设置 Messages 渠道状态
func (cm *ConfigManager) SetChannelStatus(index int, status string, expectedUID ...string) error {
	return cm.setChannelStatus("Messages", index, status, expectedUID...)
}

// SetChannelPromotion 设置渠道促销期
// duration 为促销持续时间，传入 0 表示清除促销期
func (cm *ConfigManager) SetChannelPromotion(index int, duration time.Duration, expectedUID ...string) error {
	return cm.setChannelPromotion("Messages", index, duration, expectedUID...)
}

// GetPromotedChannel 获取当前处于促销期的渠道索引（返回优先级最高的）
func (cm *ConfigManager) GetPromotedChannel() (int, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	for i, upstream := range cm.config.Upstream {
		if IsChannelInPromotion(&upstream) && GetChannelStatus(&upstream) == "active" {
			return i, true
		}
	}
	return -1, false
}

// DeprioritizeAPIKey 按既有协议和渠道顺序，将首个可降级的匹配 Key 移到末尾。
func (cm *ConfigManager) DeprioritizeAPIKey(apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	for _, scope := range [...]struct{ apiType, channelLabel string }{
		{"Messages", "渠道"}, {"Responses", "Responses渠道"}, {"Chat", "Chat渠道"}, {"Images", "Images渠道"},
	} {
		protocol := strings.ToLower(scope.apiType)
		channels := UpstreamsForProtocol(cm.config, protocol)
		for i := range channels {
			channel := &channels[i]
			from := slices.Index(channel.APIKeys, apiKey)
			last := len(channel.APIKeys) - 1
			if from < 0 || from == last {
				continue
			}
			if err := cm.moveChannelAPIKeyLocked(protocol, i, from, last); err != nil {
				return err
			}
			log.Printf("[%s-Key] 已将API密钥移动到末尾以降低优先级: %s (%s: %s)",
				scope.apiType, utils.MaskAPIKey(apiKey), scope.channelLabel, channel.Name)
			return nil
		}
	}
	return nil
}
