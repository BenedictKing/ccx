package config

import (
	"fmt"
	"log"
	"strings"
	"time"
)

// ScheduledKeyRecovery 记录同一次配置提交的变更及其指标归属。
type ScheduledKeyRecovery struct {
	ChannelName       string
	BaseURLs          []string
	ServiceType       string
	RestoredKeys      []string
	RestoredKeyModels []string
	ActivatedChannel  bool
}

// RestoreScheduledChannelKeys 在写锁下按扫描槽位重新校验渠道、恢复原因和到期时间。
func (cm *ConfigManager) RestoreScheduledChannelKeys(apiType string, index int, observed UpstreamConfig, now time.Time) (_ ScheduledKeyRecovery, operationErr error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	channels := cm.getUpstreamSliceLocked(apiType)
	if channels == nil || index < 0 || index >= len(*channels) {
		return ScheduledKeyRecovery{}, fmt.Errorf("无效的渠道索引: %s[%d]", apiType, index)
	}
	current := &(*channels)[index]
	if current.ChannelUID != observed.ChannelUID {
		return ScheduledKeyRecovery{}, ErrChannelUIDConflict
	}
	if current.Status == "disabled" {
		return ScheduledKeyRecovery{}, nil
	}
	eligible := make(map[string]struct{})
	for _, dk := range current.DisabledAPIKeys {
		if dk.Key != "" && dk.dueForScheduledRecovery(now) {
			eligible[dk.Key] = struct{}{}
		}
	}
	remaining, restoredModels := splitExpiredKeyModels(current.DisabledKeyModels, now)
	if len(eligible) == 0 && len(restoredModels) == 0 {
		return ScheduledKeyRecovery{}, nil
	}

	candidate, channel := cm.config.forChannelUpdate(strings.ToLower(apiType), index)
	for key := range eligible {
		defer cm.observeKeyOperationLocked(apiType, index, key, "restore", "automatic", "")(&operationErr)
	}
	restoredKeys := restoreDisabledKeys(channel, eligible)
	if len(restoredModels) > 0 {
		channel.DisabledKeyModels = remaining
	}
	// 旧配置没有挂起来源。扫描和提交时均须是无 Key 挂起，避免覆盖期间发生的人工暂停。
	activate := keylessSuspension(&observed) && keylessSuspension(current) && len(restoredKeys) > 0
	if activate {
		channel.Status = "active"
	}
	if err := cm.saveKeyRecoveryLocked(apiType, index, candidate, channel, restoredKeys); err != nil {
		return ScheduledKeyRecovery{}, err
	}
	return ScheduledKeyRecovery{
		ChannelName:       channel.Name,
		BaseURLs:          channel.GetAllBaseURLs(),
		ServiceType:       channel.ServiceType,
		RestoredKeys:      restoredKeys,
		RestoredKeyModels: restoredModels,
		ActivatedChannel:  activate,
	}, nil
}

func keylessSuspension(channel *UpstreamConfig) bool {
	return channel.Status == "suspended" && len(channel.APIKeys) == 0
}

func (dk DisabledKeyInfo) dueForScheduledRecovery(now time.Time) bool {
	if !IsAutoRecoverableDisabledReason(dk.Reason) {
		return false
	}
	if recoverAt, err := time.Parse(time.RFC3339, dk.RecoverAt); err == nil {
		return !now.Before(recoverAt)
	}
	disabledAt, err := time.Parse(time.RFC3339, dk.DisabledAt)
	// 兼容没有有效禁用时间的旧记录，只有可解析的时间才能触发一小时保护。
	return err != nil || now.Sub(disabledAt) >= time.Hour
}

func (cm *ConfigManager) saveKeyRecoveryLocked(apiType string, index int, candidate Config, channel *UpstreamConfig, keys []string) error {
	if err := cm.saveConfigLocked(candidate); err != nil {
		return err
	}
	for _, key := range keys {
		delete(cm.failedKeysCache, failedKeyCacheKey(apiType, key))
	}
	if len(keys) > 0 {
		log.Printf("[%s-Blacklist] 渠道 [%d] %s 自动恢复了 %d 个 Key", apiType, index, channel.Name, len(keys))
	}
	return nil
}
