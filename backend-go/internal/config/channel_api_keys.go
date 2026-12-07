package config

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/BenedictKing/ccx/internal/utils"
)

// 先在当前配置上校验；只有需要保存时才克隆候选配置。调用方持有写锁。
func (cfg Config) channelForAPIKey(protocol string, index int) (*UpstreamConfig, error) {
	channels := UpstreamsForProtocol(cfg, protocol)
	if index < 0 || index >= len(channels) {
		return nil, fmt.Errorf("无效的上游索引: %d", index)
	}
	return &channels[index], nil
}

func apiKeyLogUpstream(apiType string) string {
	if apiType == "Messages" {
		return "上游"
	}
	return " " + apiType + " 上游"
}

func (cm *ConfigManager) addChannelAPIKey(apiType string, index int, apiKey string, expectedUID ...string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	protocol := strings.ToLower(apiType)
	current, err := cm.config.channelForAPIKey(protocol, index)
	if err != nil {
		return err
	}
	if err := checkChannelIdentity(UpstreamsForProtocol(cm.config, protocol), index, expectedUID); err != nil {
		return err
	}
	if slices.Contains(current.APIKeys, apiKey) {
		return fmt.Errorf("API密钥已存在")
	}

	next, channel := cm.config.forChannelUpdate(protocol, index)
	channel.APIKeys = append(channel.APIKeys, apiKey)
	// 旧配置可能有重复禁用或历史项。添加时移除全部匹配项，删空时保留原有的 nil 表示。
	var disabled []DisabledKeyInfo
	for _, entry := range channel.DisabledAPIKeys {
		if entry.Key != apiKey {
			disabled = append(disabled, entry)
		}
	}
	channel.DisabledAPIKeys = disabled
	removeDisabledKeyModelsForKey(channel, apiKey)

	var history []string
	for _, key := range channel.HistoricalAPIKeys {
		if key != apiKey {
			history = append(history, key)
		}
	}
	restored := len(channel.HistoricalAPIKeys) - len(history)
	channel.HistoricalAPIKeys = history

	if err := cm.saveConfigLocked(next); err != nil {
		return err
	}
	for range restored {
		log.Printf("[%s-Key] 上游 [%d] %s: Key %s 已从历史列表恢复", apiType, index, channel.Name, utils.MaskAPIKey(apiKey))
	}
	log.Printf("[%s-Key] 已添加API密钥到%s [%d] %s", apiType, apiKeyLogUpstream(apiType), index, channel.Name)
	return nil
}

func (cm *ConfigManager) removeChannelAPIKey(apiType string, index int, apiKey string, expectedUID ...string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	protocol := strings.ToLower(apiType)
	current, err := cm.config.channelForAPIKey(protocol, index)
	if err != nil {
		return err
	}
	if err := checkChannelIdentity(UpstreamsForProtocol(cm.config, protocol), index, expectedUID); err != nil {
		return err
	}
	active := slices.Index(current.APIKeys, apiKey)
	disabled := slices.IndexFunc(current.DisabledAPIKeys, func(entry DisabledKeyInfo) bool { return entry.Key == apiKey })
	if active < 0 && disabled < 0 {
		return fmt.Errorf("API密钥不存在")
	}

	next, channel := cm.config.forChannelUpdate(protocol, index)
	if active >= 0 {
		channel.APIKeys = slices.Delete(channel.APIKeys, active, active+1)
	}
	if disabled >= 0 {
		channel.DisabledAPIKeys = slices.Delete(channel.DisabledAPIKeys, disabled, disabled+1)
		removeDisabledKeyModelsForKey(channel, apiKey)
	}
	addToHistory := !slices.Contains(channel.HistoricalAPIKeys, apiKey)
	if addToHistory {
		channel.HistoricalAPIKeys = append(channel.HistoricalAPIKeys, apiKey)
	}

	if err := cm.saveConfigLocked(next); err != nil {
		return err
	}
	if disabled >= 0 {
		// 冷却缓存使用区分大小写的运行时 apiType，而渠道列表使用小写协议名。
		delete(cm.failedKeysCache, failedKeyCacheKey(apiType, apiKey))
	}
	if addToHistory {
		log.Printf("[%s-Key] 上游 [%d] %s: Key %s 已移入历史列表", apiType, index, channel.Name, utils.MaskAPIKey(apiKey))
	}
	log.Printf("[%s-Key] 已从%s [%d] %s 删除API密钥", apiType, apiKeyLogUpstream(apiType), index, channel.Name)
	return nil
}

func (cm *ConfigManager) moveChannelAPIKey(protocol string, index int, apiKey string, toTop bool, expectedUID ...string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	current, err := cm.config.channelForAPIKey(protocol, index)
	if err != nil {
		return err
	}
	if err := checkChannelIdentity(UpstreamsForProtocol(cm.config, protocol), index, expectedUID); err != nil {
		return err
	}
	from := slices.Index(current.APIKeys, apiKey)
	to := len(current.APIKeys) - 1
	if toTop {
		to = 0
	}
	if from < 0 || from == to {
		return nil
	}

	return cm.moveChannelAPIKeyLocked(protocol, index, from, to)
}

// 调用方在写锁内确定渠道和移动位置，配置写盘成功后才发布新顺序。
func (cm *ConfigManager) moveChannelAPIKeyLocked(protocol string, index, from, to int) error {
	next, channel := cm.config.forChannelUpdate(protocol, index)
	apiKey := channel.APIKeys[from]
	keys := slices.Delete(channel.APIKeys, from, from+1)
	channel.APIKeys = slices.Insert(keys, to, apiKey)
	return cm.saveConfigLocked(next)
}
