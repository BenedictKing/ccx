package config

import (
	"log"
	"slices"
	"strings"

	"github.com/BenedictKing/ccx/internal/utils"
)

// MarkRemoteTokenDeletedKey 在配置锁内按渠道 UID 定位并按 Key 的当前状态处理远端删除。
func (cm *ConfigManager) MarkRemoteTokenDeletedKey(apiType, channelUID, apiKey string, stillOwned func(UpstreamConfig) bool) (found bool, operationErr error) {
	const reason = "remote_token_deleted"
	const message = "远端站点已删除该 Key，对账自动停用"

	cm.mu.Lock()
	defer cm.mu.Unlock()

	channels := cm.getUpstreamSliceLocked(apiType)
	if channels == nil || channelUID == "" {
		return false, nil
	}
	channelIndex := slices.IndexFunc(*channels, func(channel UpstreamConfig) bool {
		return channel.ChannelUID == channelUID
	})
	if channelIndex < 0 {
		return false, nil
	}
	upstream := &(*channels)[channelIndex]
	if !stillOwned(*upstream) {
		return false, nil
	}
	if slices.Contains(upstream.APIKeys, apiKey) {
		return true, cm.blacklistKeyLocked(apiType, channelIndex, apiKey, reason, message, "")
	}

	disabledIndex := slices.IndexFunc(upstream.DisabledAPIKeys, func(disabled DisabledKeyInfo) bool {
		return disabled.Key == apiKey
	})
	if disabledIndex < 0 {
		return false, nil
	}
	current := upstream.DisabledAPIKeys[disabledIndex]
	if current.Reason == reason && current.RecoverAt == "" {
		return true, nil
	}
	defer cm.observeKeyOperationLocked(apiType, channelIndex, apiKey, "blacklist", "automatic", reason)(&operationErr)

	candidate, channel := cm.config.forChannelUpdate(strings.ToLower(apiType), channelIndex)
	disabled := &channel.DisabledAPIKeys[disabledIndex]
	disabled.Reason = reason
	disabled.Message = message
	disabled.RecoverAt = ""
	if err := cm.saveConfigLocked(candidate); err != nil {
		return true, err
	}
	log.Printf("[%s-Blacklist] 禁用 Key %s 已确认被远端删除，不再自动恢复", apiType, utils.MaskAPIKey(apiKey))
	return true, nil
}
