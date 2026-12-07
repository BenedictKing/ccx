package config

import (
	"fmt"
	"log"
	"time"

	"github.com/BenedictKing/ccx/internal/utils"
)

// ============== Vectors 渠道方法 ==============

// normalizeVectorsServiceType 规范化并校验 Vectors 渠道 serviceType。
func normalizeVectorsServiceType(serviceType string) (string, error) {
	normalized := normalizeUpstreamServiceType(serviceType, "openai")
	if normalized != "openai" {
		return "", &ConfigError{
			Message: fmt.Sprintf("Vectors 渠道仅支持 openai serviceType，当前为 %s", normalized),
			Cause:   ErrUnsupportedServiceType,
		}
	}
	return normalized, nil
}

// NormalizeVectorsServiceTypeForProxy 供代理层复用 Vectors 渠道 serviceType 校验。
func NormalizeVectorsServiceTypeForProxy(serviceType string) (string, error) {
	return normalizeVectorsServiceType(serviceType)
}

// GetCurrentVectorsUpstream 获取当前 Vectors 上游配置
// 优先选择第一个 active 状态的渠道，若无则回退到第一个渠道
func (cm *ConfigManager) GetCurrentVectorsUpstream() (*UpstreamConfig, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if len(cm.config.VectorsUpstream) == 0 {
		return nil, fmt.Errorf("未配置任何 Vectors 渠道")
	}

	// 优先选择第一个 active 状态的渠道
	for i := range cm.config.VectorsUpstream {
		status := cm.config.VectorsUpstream[i].Status
		if status == "" || status == "active" {
			return &cm.config.VectorsUpstream[i], nil
		}
	}

	// 没有 active 渠道，回退到第一个渠道
	return &cm.config.VectorsUpstream[0], nil
}

// GetCurrentVectorsUpstreamWithIndex 获取当前 Vectors 上游配置及其索引
func (cm *ConfigManager) GetCurrentVectorsUpstreamWithIndex() (*UpstreamConfig, int, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if len(cm.config.VectorsUpstream) == 0 {
		return nil, 0, fmt.Errorf("未配置任何 Vectors 渠道")
	}

	for i := range cm.config.VectorsUpstream {
		status := cm.config.VectorsUpstream[i].Status
		if status == "" || status == "active" {
			return &cm.config.VectorsUpstream[i], i, nil
		}
	}

	return &cm.config.VectorsUpstream[0], 0, nil
}

// AddVectorsUpstream 添加 Vectors 上游
func (cm *ConfigManager) AddVectorsUpstream(upstream UpstreamConfig) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := validateChannelRates(upstream.GroupMultiplier, upstream.RechargeRate); err != nil {
		return err
	}

	// 检查 Name 是否已存在
	for _, existing := range cm.config.VectorsUpstream {
		if existing.Name == upstream.Name {
			return &ConfigError{
				Message: fmt.Sprintf("渠道名称 '%s' 已存在", upstream.Name),
				Cause:   ErrDuplicateChannelName,
			}
		}
	}

	// 新建渠道默认设为 active
	if upstream.Status == "" {
		upstream.Status = "active"
	}

	upstream.ServiceType = normalizeUpstreamServiceType(upstream.ServiceType, "openai")

	serviceType, err := normalizeVectorsServiceType(upstream.ServiceType)
	if err != nil {
		return err
	}
	upstream.ServiceType = serviceType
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
	if err := ValidateEmbeddingCapabilities(upstream.EmbeddingCapabilities); err != nil {
		return err
	}

	// 去重 API Keys 和 Base URLs
	upstream.APIKeys = deduplicateStrings(upstream.APIKeys)
	upstream.APIKeyConfigs = normalizeAPIKeyConfigs(upstream.APIKeys, upstream.APIKeyConfigs)
	upstream.BaseURL = utils.CanonicalBaseURL(upstream.BaseURL, upstream.ServiceType)
	upstream.BaseURLs = deduplicateBaseURLs(upstream.BaseURLs, upstream.ServiceType)

	upstream.ChannelUID = newChannelUID()
	next := cm.config
	next.VectorsUpstream = append([]UpstreamConfig{upstream}, next.VectorsUpstream...)
	next.cloneOtherChannelLists(&next.VectorsUpstream)

	if err := cm.saveConfigLocked(next); err != nil {
		return err
	}

	log.Printf("[Config-Upstream] 已添加 Vectors 上游: %s", upstream.Name)
	return nil
}

// UpdateVectorsUpstream 更新 Vectors 上游
// 返回值：shouldResetMetrics 表示是否需要重置渠道指标（熔断状态）
func (cm *ConfigManager) UpdateVectorsUpstream(index int, updates UpstreamUpdate, expectedUID ...string) (shouldResetMetrics bool, err error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.VectorsUpstream) {
		return false, fmt.Errorf("无效的 Vectors 上游索引: %d", index)
	}
	// 可选渠道身份：下标位置的渠道与调用方确认的 UID 不一致时拒绝写入。
	if err := checkChannelIdentity(cm.config.VectorsUpstream, index, expectedUID); err != nil {
		return false, err
	}

	if updates.Name != nil {
		for i, existing := range cm.config.VectorsUpstream {
			if i != index && existing.Name == *updates.Name {
				return false, &ConfigError{
					Message: fmt.Sprintf("渠道名称 '%s' 已存在", *updates.Name),
					Cause:   ErrDuplicateChannelName,
				}
			}
		}
	}
	if err := ValidateEmbeddingCapabilities(updates.EmbeddingCapabilities); err != nil {
		return false, err
	}

	if err := validateChannelRates(updates.GroupMultiplier.Value, updates.RechargeRate.Value); err != nil {
		return false, err
	}

	if err := validateSiteChannelIdentity(cm.config.VectorsUpstream[index], updates); err != nil {
		return false, err
	}

	next, upstream := cm.config.forChannelUpdate("vectors", index)
	serviceType, err := normalizeVectorsServiceType(upstream.ServiceType)
	if err != nil {
		return false, err
	}
	upstream.ServiceType = serviceType
	if updates.ServiceType != nil {
		serviceType, err = normalizeVectorsServiceType(*updates.ServiceType)
		if err != nil {
			return false, err
		}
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
	shouldResetMetrics = applyAPIKeysUpdate(upstream, updates.APIKeys, index, "Vectors 渠道", updates.BaseAPIKeys)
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
		upstream.Status = *updates.Status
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
	if updates.ConvertImageURLToB64JSON != nil {
		upstream.ConvertImageURLToB64JSON = *updates.ConvertImageURLToB64JSON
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
		log.Printf("[Config-Upstream] Vectors 渠道 [%d] %s 配置未发生实质性变化，跳过保存", index, upstream.Name)
		return shouldResetMetrics, nil
	}

	if err := cm.saveConfigLocked(next); err != nil {
		return false, err
	}

	log.Printf("[Config-Upstream] 已更新 Vectors 上游: [%d] %s", index, cm.config.VectorsUpstream[index].Name)
	return shouldResetMetrics, nil
}

// RemoveVectorsUpstream 删除 Vectors 上游
func (cm *ConfigManager) RemoveVectorsUpstream(index int, expectedUID ...string) (*UpstreamConfig, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if !matchesChannelDeleteUID(cm.config.VectorsUpstream, index, expectedUID) {
		return nil, ErrChannelUIDConflict
	}

	if index < 0 || index >= len(cm.config.VectorsUpstream) {
		return nil, fmt.Errorf("无效的 Vectors 上游索引: %d", index)
	}

	removed := cm.config.VectorsUpstream[index]
	next := cm.config.withClonedChannelLists()
	next.VectorsUpstream = append(next.VectorsUpstream[:index], next.VectorsUpstream[index+1:]...)

	if err := cm.saveConfigLocked(next); err != nil {
		return nil, err
	}
	cm.clearFailedKeysForUpstream(&removed, "Vectors")

	log.Printf("[Config-Upstream] 已删除 Vectors 上游: %s", removed.Name)
	return &removed, nil
}

// AddVectorsAPIKey 添加 Vectors 上游的 API 密钥
func (cm *ConfigManager) AddVectorsAPIKey(index int, apiKey string, expectedUID ...string) error {
	return cm.addChannelAPIKey("Vectors", index, apiKey, expectedUID...)
}

// RemoveVectorsAPIKey 删除 Vectors 上游的 API 密钥
func (cm *ConfigManager) RemoveVectorsAPIKey(index int, apiKey string, expectedUID ...string) error {
	return cm.removeChannelAPIKey("Vectors", index, apiKey, expectedUID...)
}

// GetNextVectorsAPIKey 获取下一个 Vectors API 密钥（纯 failover 模式）
func (cm *ConfigManager) GetNextVectorsAPIKey(upstream *UpstreamConfig, failedKeys map[string]bool) (string, error) {
	return cm.GetNextAPIKey(upstream, failedKeys, "Vectors")
}

// MoveVectorsAPIKeyToTop 将指定 Vectors 渠道的 API 密钥移到最前面
func (cm *ConfigManager) MoveVectorsAPIKeyToTop(upstreamIndex int, apiKey string, expectedUID ...string) error {
	return cm.moveChannelAPIKey("vectors", upstreamIndex, apiKey, true, expectedUID...)
}

// MoveVectorsAPIKeyToBottom 将指定 Vectors 渠道的 API 密钥移到最后面
func (cm *ConfigManager) MoveVectorsAPIKeyToBottom(upstreamIndex int, apiKey string, expectedUID ...string) error {
	return cm.moveChannelAPIKey("vectors", upstreamIndex, apiKey, false, expectedUID...)
}

// ReorderVectorsUpstreams 重新排序 Vectors 渠道优先级
// order 是渠道索引数组，按新的优先级顺序排列（只更新传入的渠道，支持部分排序）
func (cm *ConfigManager) ReorderVectorsUpstreams(order []int, expectedUIDs ...[]string) error {
	return cm.reorderChannels("Vectors", order, expectedUIDs...)
}

// SetVectorsChannelStatus 设置 Vectors 渠道状态
func (cm *ConfigManager) SetVectorsChannelStatus(index int, status string, expectedUID ...string) error {
	return cm.setChannelStatus("Vectors", index, status, expectedUID...)
}

// SetVectorsChannelPromotion 设置 Vectors 渠道促销期
func (cm *ConfigManager) SetVectorsChannelPromotion(index int, duration time.Duration, expectedUID ...string) error {
	return cm.setChannelPromotion("Vectors", index, duration, expectedUID...)
}

// GetPromotedVectorsChannel 获取当前处于促销期的 Vectors 渠道索引
func (cm *ConfigManager) GetPromotedVectorsChannel() (int, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	for i, upstream := range cm.config.VectorsUpstream {
		if IsChannelInPromotion(&upstream) && GetChannelStatus(&upstream) == "active" {
			return i, true
		}
	}
	return -1, false
}
