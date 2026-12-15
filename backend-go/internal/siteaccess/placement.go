package siteaccess

import (
	"fmt"
	"sort"

	"github.com/BenedictKing/ccx/internal/config"
)

// placeCreatedChannels 与添加渠道一致：按有效优先级重排未停用渠道，新建渠道放在最前或最后。
// placement 为空时保持旧行为（新渠道已在列表最前），不重排。
func placeCreatedChannels(cm *config.ConfigManager, apiType string, names []string, placement string) error {
	if placement == "" || len(names) == 0 {
		return nil
	}
	created := make(map[string]bool, len(names))
	for _, name := range names {
		created[name] = true
	}
	type entry struct {
		index, priority int
		uid             string
	}
	var fresh, others []entry
	for i, channel := range protocolChannels(cm, apiType) {
		if config.GetChannelStatus(&channel) == "disabled" {
			continue
		}
		e := entry{index: i, priority: config.GetChannelPriority(&channel, i), uid: channel.ChannelUID}
		if created[channel.Name] {
			fresh = append(fresh, e)
		} else {
			others = append(others, e)
		}
	}
	sort.SliceStable(others, func(i, j int) bool { return others[i].priority < others[j].priority })
	ordered := append(append([]entry{}, fresh...), others...)
	if placement == "bottom" {
		ordered = append(append([]entry{}, others...), fresh...)
	}
	order := make([]int, len(ordered))
	uids := make([]string, len(ordered))
	for i, e := range ordered {
		order[i], uids[i] = e.index, e.uid
	}
	switch apiType {
	case "Messages":
		return cm.ReorderUpstreams(order, uids)
	case "Chat":
		return cm.ReorderChatUpstreams(order, uids)
	case "Responses":
		return cm.ReorderResponsesUpstreams(order, uids)
	case "Gemini":
		return cm.ReorderGeminiUpstreams(order, uids)
	default:
		return fmt.Errorf("不支持的 apiType: %s", apiType)
	}
}
