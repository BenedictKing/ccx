package config

import (
	"errors"
	"fmt"
	"slices"
)

// ChannelIdentityConflictCode 是渠道身份冲突（HTTP 409）的 API 错误码，与子代理路由的 409 风格一致。
const ChannelIdentityConflictCode = "CHANNEL_IDENTITY_CONFLICT"

// ErrChannelSnapshotStale 表示在途请求持有的渠道快照已与当前配置不符：
// 渠道已移位、移除，或 Key 已不属于该渠道。调用方应跳过本次写回并记录日志。
var ErrChannelSnapshotStale = errors.New("渠道快照已失效，跳过写回")

// checkChannelIdentity 校验管理接口可选的渠道身份参数。调用方持有配置写锁。
//
// expectedUID 为空表示调用方没有提供身份，保持按索引定位的旧行为以兼容脚本调用；
// 提供了身份（含空字符串）而索引越界或该位置渠道的 UID 不一致时返回 ErrChannelUIDConflict，
// 由接口层转成 409，不写配置。
func checkChannelIdentity(channels []UpstreamConfig, index int, expectedUID []string) error {
	if len(expectedUID) == 0 {
		return nil
	}
	if index < 0 || index >= len(channels) || expectedUID[0] == "" || channels[index].ChannelUID != expectedUID[0] {
		return ErrChannelUIDConflict
	}
	return nil
}

// ChannelSource identifies the channel used as the source for a managed copy.
type ChannelSource struct {
	Index int
	UID   string
}

func checkChannelCopySource(channels []UpstreamConfig, source []ChannelSource) error {
	if len(source) == 0 {
		return nil
	}
	return checkChannelIdentity(channels, source[0].Index, []string{source[0].UID})
}

// checkChannelIdentities 校验排序请求可选的渠道身份列表。
// 身份列表与 order 长度不一致，或任一位置的渠道 UID 不符，均视为冲突。
func checkChannelIdentities(channels []UpstreamConfig, order []int, expectedUIDs []string) error {
	if len(expectedUIDs) == 0 {
		return nil
	}
	if len(expectedUIDs) != len(order) {
		return ErrChannelUIDConflict
	}
	for i, index := range order {
		if err := checkChannelIdentity(channels, index, expectedUIDs[i:i+1]); err != nil {
			return err
		}
	}
	return nil
}

// ChannelSnapshot 是在途请求持有的渠道快照身份，用于把请求期间的配置写回定位到原渠道。
type ChannelSnapshot struct {
	Index int
	UID   string
}

// RequestChannelSnapshot 由请求选中的渠道构造快照身份；index 是该渠道在请求配置快照中的下标。
func RequestChannelSnapshot(index int, upstream *UpstreamConfig) ChannelSnapshot {
	if upstream == nil {
		return ChannelSnapshot{Index: index}
	}
	return ChannelSnapshot{Index: index, UID: upstream.ChannelUID}
}

// checkRequestSnapshotLocked 在写锁内核对在途请求的渠道快照。调用方持有 cm.mu。
//
// 未提供快照时沿用旧行为。快照中的渠道已被其他渠道接替或移除时返回包裹 ErrChannelSnapshotStale 的错误；
// requireKey 为 true 时还要求 Key 仍在该渠道的现用列表中。
func (cm *ConfigManager) checkRequestSnapshotLocked(apiType string, channelIndex int, apiKey string, snapshot []ChannelSnapshot, requireKey bool) error {
	if len(snapshot) == 0 {
		return nil
	}
	channels := cm.getUpstreamSliceLocked(apiType)
	if channels == nil || channelIndex < 0 || channelIndex >= len(*channels) {
		return fmt.Errorf("%w: 渠道 [%d] 已移除", ErrChannelSnapshotStale, channelIndex)
	}
	channel := &(*channels)[channelIndex]
	if snapshot[0].UID != "" && channel.ChannelUID != snapshot[0].UID {
		return fmt.Errorf("%w: 渠道 [%d] 已被其他渠道接替", ErrChannelSnapshotStale, channelIndex)
	}
	if requireKey && !slices.Contains(channel.APIKeys, apiKey) {
		return fmt.Errorf("%w: Key 已不属于渠道 [%d] %s", ErrChannelSnapshotStale, channelIndex, channel.Name)
	}
	return nil
}
