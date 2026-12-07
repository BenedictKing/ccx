package config

import (
	"fmt"
	"log"
	"strings"
	"time"
)

// Messages 的既有状态和促销文案省略协议名。
func orchestrationProtocolLabel(protocol string) string {
	if protocol == "Messages" {
		return ""
	}
	return " " + protocol + " "
}

func (cm *ConfigManager) reorderChannels(protocol string, order []int, expectedUIDs ...[]string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if len(order) == 0 {
		return fmt.Errorf("排序数组不能为空")
	}
	// 可选渠道身份列表：拖拽基于的列表已变化时拒绝，避免把优先级写到相邻渠道。
	if err := checkChannelIdentities(UpstreamsForProtocol(cm.config, strings.ToLower(protocol)), order, firstUIDs(expectedUIDs)); err != nil {
		return err
	}
	next := cm.config.withClonedChannelLists()
	channels := UpstreamsForProtocol(next, strings.ToLower(protocol))
	seen := make(map[int]bool)
	for position, index := range order {
		if index < 0 || index >= len(channels) {
			return fmt.Errorf("无效的渠道索引: %d", index)
		}
		if seen[index] {
			return fmt.Errorf("重复的渠道索引: %d", index)
		}
		seen[index] = true
		channels[index].Priority = position + 1
	}

	if err := cm.saveConfigLocked(next); err != nil {
		return err
	}
	log.Printf("[Config-Reorder] 已更新 %s 渠道优先级顺序 (%d 个渠道)", protocol, len(order))
	return nil
}

func (cm *ConfigManager) setChannelStatus(protocol string, index int, status string, expectedUID ...string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	next := cm.config.withClonedChannelLists()
	channels := UpstreamsForProtocol(next, strings.ToLower(protocol))
	if index < 0 || index >= len(channels) {
		return fmt.Errorf("无效的上游索引: %d", index)
	}
	if err := checkChannelIdentity(channels, index, expectedUID); err != nil {
		return err
	}
	status = strings.ToLower(status)
	switch status {
	case "active", "suspended", "disabled":
	default:
		return fmt.Errorf("无效的状态: %s (允许值: active, suspended, disabled)", status)
	}

	channel := &channels[index]
	setExplicitChannelStatus(channel, status)
	clearPromotion := status == "suspended" && channel.PromotionUntil != nil
	if clearPromotion {
		channel.PromotionUntil = nil
	}
	if err := cm.saveConfigLocked(next); err != nil {
		return err
	}
	label := orchestrationProtocolLabel(protocol)
	if clearPromotion {
		log.Printf("[Config-Status] 已清除%s渠道 [%d] %s 的促销期", label, index, channel.Name)
	}
	log.Printf("[Config-Status] 已设置%s渠道 [%d] %s 状态为: %s", label, index, channel.Name, status)
	return nil
}

func setExplicitChannelStatus(channel *UpstreamConfig, status string) {
	channel.Status = status
	channel.ManuallySuspended = status == "suspended"
}

func (cm *ConfigManager) setChannelPromotion(protocol string, index int, duration time.Duration, expectedUID ...string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	next := cm.config.withClonedChannelLists()
	channels := UpstreamsForProtocol(next, strings.ToLower(protocol))
	label := orchestrationProtocolLabel(protocol)
	if index < 0 || index >= len(channels) {
		return fmt.Errorf("无效的%s上游索引: %d", label, index)
	}
	if err := checkChannelIdentity(channels, index, expectedUID); err != nil {
		return err
	}
	channel := &channels[index]
	if duration <= 0 {
		channel.PromotionUntil = nil
	} else {
		for i := range channels {
			channels[i].PromotionUntil = nil
		}
		until := time.Now().Add(duration)
		channel.PromotionUntil = &until
	}
	if err := cm.saveConfigLocked(next); err != nil {
		return err
	}
	if channel.PromotionUntil == nil {
		log.Printf("[Config-Promotion] 已清除%s渠道 [%d] %s 的促销期", label, index, channel.Name)
	} else {
		log.Printf("[Config-Promotion] 已设置%s渠道 [%d] %s 进入促销期，截止: %s", label, index, channel.Name, channel.PromotionUntil.Format(time.RFC3339))
	}
	return nil
}

// firstUIDs 取出可选的渠道身份列表；未提供时返回 nil。
func firstUIDs(expectedUIDs [][]string) []string {
	if len(expectedUIDs) == 0 {
		return nil
	}
	return expectedUIDs[0]
}
