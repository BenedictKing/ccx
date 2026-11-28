package config

import (
	"errors"

	"github.com/google/uuid"
)

var ErrChannelUIDConflict = errors.New("渠道已移位或移除，请刷新后重试")

// 调用方持有删除操作的写锁。省略 UID 时沿用各协议原有的索引校验。
func matchesChannelDeleteUID(channels []UpstreamConfig, index int, expectedUID []string) bool {
	if len(expectedUID) == 0 {
		return true
	}
	return index >= 0 && index < len(channels) && expectedUID[0] != "" && channels[index].ChannelUID == expectedUID[0]
}

func newChannelUID() string { return uuid.NewString() }

// normalizeChannelUIDs 只补齐观测身份，不改变渠道排序或调度策略。
func normalizeChannelUIDs(cfg *Config) bool {
	seen := map[string]bool{}
	changed := false
	for _, channels := range [][]UpstreamConfig{cfg.Upstream, cfg.ChatUpstream, cfg.ResponsesUpstream, cfg.GeminiUpstream, cfg.ImagesUpstream, cfg.VectorsUpstream} {
		for i := range channels {
			if channels[i].ChannelUID == "" || seen[channels[i].ChannelUID] {
				channels[i].ChannelUID = newChannelUID()
				changed = true
			}
			seen[channels[i].ChannelUID] = true
		}
	}
	return changed
}
