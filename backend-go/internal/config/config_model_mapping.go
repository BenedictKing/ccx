package config

import (
	"fmt"
	"log"
	"strings"
)

// UpdateChannelModelMapping 在一份候选配置中修改目标和推理档位。
func (cm *ConfigManager) UpdateChannelModelMapping(protocol string, index int, sourcePattern, targetModel, reasoning string, expectedUID ...string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	channels := UpstreamsForProtocol(cm.config, protocol)
	if index < 0 || index >= len(channels) {
		return fmt.Errorf("无效的上游索引: %d", index)
	}
	if err := checkChannelIdentity(channels, index, expectedUID); err != nil {
		return err
	}
	if _, exists := channels[index].ModelMapping[sourcePattern]; !exists {
		return fmt.Errorf("源模型匹配模式 '%s' 不存在", sourcePattern)
	}
	if !isValidReasoningEffort(reasoning) {
		return fmt.Errorf("无效的 reasoning 级别: %s", reasoning)
	}

	next, channel := cm.config.forChannelUpdate(protocol, index)
	channel.ModelMapping[sourcePattern] = targetModel
	if reasoning == "" {
		delete(channel.ReasoningMapping, sourcePattern)
	} else {
		if channel.ReasoningMapping == nil {
			channel.ReasoningMapping = make(map[string]string)
		}
		channel.ReasoningMapping[sourcePattern] = reasoning
	}
	if err := cm.saveConfigLocked(next); err != nil {
		return err
	}

	label := strings.ToUpper(protocol[:1]) + protocol[1:]
	if protocol == "messages" {
		label = "Upstream"
	}
	log.Printf("[Config-%s] 已更新上游 [%d] %s 的模型映射: %s -> %s (reasoning: %s)",
		label, index, channel.Name, sourcePattern, targetModel, reasoning)
	return nil
}
