package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"sort"
	"strings"

	"github.com/BenedictKing/ccx/internal/types"
)

var (
	ErrSubagentRoutingRevisionConflict = errors.New("子代理配置已变化，请重新加载后合并修改")
	ErrInvalidSubagentRouting          = errors.New("无效的子代理配置")
)

type SubagentRoutingChannel struct {
	ChannelUID string `json:"channelUid"`
	Enabled    bool   `json:"enabled"`
}

// SubagentRoutingPolicy 只描述子代理独立渠道池；网关不改写子代理请求模型。
type SubagentRoutingPolicy struct {
	Channels []SubagentRoutingChannel `json:"channels"`
}

type SubagentRoutingChannelView struct {
	ChannelUID     string `json:"channelUid"`
	ChannelIndex   int    `json:"channelIndex"`
	ChannelName    string `json:"channelName"`
	ServiceType    string `json:"serviceType"`
	Status         string `json:"status"`
	EffectiveState string `json:"effectiveState"`
	Enabled        bool   `json:"enabled"`
	// 与渠道列表一致的计费分组信息，供子代理顺序列表展示倍率徽标。
	SiteGroup       string   `json:"siteGroup,omitempty"`
	GroupMultiplier *float64 `json:"groupMultiplier,omitempty"`
}

type SubagentRoutingView struct {
	Protocol  string                       `json:"protocol"`
	Activated bool                         `json:"activated"`
	Revision  string                       `json:"revision"`
	Policy    SubagentRoutingPolicy        `json:"policy"`
	Channels  []SubagentRoutingChannelView `json:"channels"`
}

func NormalizeSubagentProtocol(protocol string) (string, bool) {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	switch protocol {
	case "messages", "responses", "chat", "gemini":
		return protocol, true
	default:
		return "", false
	}
}

func UpstreamsForProtocol(cfg Config, protocol string) []UpstreamConfig {
	switch protocol {
	case "messages":
		return cfg.Upstream
	case "responses":
		return cfg.ResponsesUpstream
	case "chat":
		return cfg.ChatUpstream
	case "gemini":
		return cfg.GeminiUpstream
	case "images":
		return cfg.ImagesUpstream
	case "vectors":
		return cfg.VectorsUpstream
	default:
		return nil
	}
}

func SubagentRoutingForConfig(cfg Config, protocol string) (*SubagentRoutingPolicy, bool) {
	policy, ok := cfg.SubagentRouting[protocol]
	if !ok {
		return nil, false
	}
	policy.Channels = append([]SubagentRoutingChannel(nil), policy.Channels...)
	return &policy, true
}

// appendMissingSubagentChannels 让新增渠道默认进入子代理选择空间；备用池渠道始终不补入。
func appendMissingSubagentChannels(cfg Config, protocol string, policy *SubagentRoutingPolicy) {
	if policy == nil {
		return
	}
	existing := make(map[string]struct{}, len(policy.Channels))
	for _, channel := range policy.Channels {
		existing[channel.ChannelUID] = struct{}{}
	}
	for _, upstream := range UpstreamsForProtocol(cfg, protocol) {
		if GetChannelStatus(&upstream) == "disabled" {
			continue
		}
		if _, ok := existing[upstream.ChannelUID]; ok {
			continue
		}
		policy.Channels = append(policy.Channels, SubagentRoutingChannel{ChannelUID: upstream.ChannelUID, Enabled: true})
		existing[upstream.ChannelUID] = struct{}{}
	}
}

func ResolveSubagentRouting(cfg Config, protocol, agentRole, confidence string) (*SubagentRoutingPolicy, bool) {
	policy, activated := SubagentRoutingForConfig(cfg, protocol)
	if !activated {
		return nil, false
	}
	appendMissingSubagentChannels(cfg, protocol, policy)
	return policy, types.UsesSubagentPool(agentRole) && confidence == "exact"
}

// subagentRevisionChannel 只投影影响子代理视图与校验的渠道字段；
// Key、促销、价格快照等运行时写盘不应让自动保存无故 409。
type subagentRevisionChannel struct {
	ChannelUID      string   `json:"channelUid"`
	Name            string   `json:"name"`
	ServiceType     string   `json:"serviceType"`
	Status          string   `json:"status"`
	EffectiveState  string   `json:"effectiveState"`
	Priority        int      `json:"priority"`
	SiteGroup       string   `json:"siteGroup,omitempty"`
	GroupMultiplier *float64 `json:"groupMultiplier,omitempty"`
}

func SubagentRoutingRevision(cfg Config, protocol string) string {
	policy, activated := SubagentRoutingForConfig(cfg, protocol)
	upstreams := UpstreamsForProtocol(cfg, protocol)
	channels := make([]subagentRevisionChannel, 0, len(upstreams))
	for i := range upstreams {
		upstream := &upstreams[i]
		channels = append(channels, subagentRevisionChannel{
			ChannelUID: upstream.ChannelUID, Name: upstream.Name, ServiceType: upstream.ServiceType,
			Status: GetChannelStatus(upstream), EffectiveState: GetChannelEffectiveState(upstream),
			Priority: GetChannelPriority(upstream, i), SiteGroup: upstream.SiteGroup, GroupMultiplier: upstream.GroupMultiplier,
		})
	}
	data, _ := json.Marshal(struct {
		Channels  []subagentRevisionChannel `json:"channels"`
		Policy    *SubagentRoutingPolicy    `json:"policy"`
		Activated bool                      `json:"activated"`
	}{channels, policy, activated})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func BuildSubagentRoutingView(cfg Config, protocol string) (SubagentRoutingView, error) {
	protocol, ok := NormalizeSubagentProtocol(protocol)
	if !ok {
		return SubagentRoutingView{}, fmt.Errorf("%w: 不支持的协议 %s", ErrInvalidSubagentRouting, protocol)
	}
	upstreams := UpstreamsForProtocol(cfg, protocol)
	policy, activated := SubagentRoutingForConfig(cfg, protocol)
	if !activated {
		policy = &SubagentRoutingPolicy{Channels: make([]SubagentRoutingChannel, 0, len(upstreams))}
		type indexedUpstream struct {
			upstream UpstreamConfig
			index    int
		}
		ordered := make([]indexedUpstream, 0, len(upstreams))
		for i, upstream := range upstreams {
			if GetChannelStatus(&upstream) == "disabled" {
				continue
			}
			ordered = append(ordered, indexedUpstream{upstream: upstream, index: i})
		}
		sort.SliceStable(ordered, func(i, j int) bool {
			return GetChannelPriority(&ordered[i].upstream, ordered[i].index) < GetChannelPriority(&ordered[j].upstream, ordered[j].index)
		})
		for _, item := range ordered {
			policy.Channels = append(policy.Channels, SubagentRoutingChannel{ChannelUID: item.upstream.ChannelUID, Enabled: true})
		}
	}
	appendMissingSubagentChannels(cfg, protocol, policy)

	visibleChannels := make([]SubagentRoutingChannel, 0, len(policy.Channels))
	views := make([]SubagentRoutingChannelView, 0, len(policy.Channels))
	for _, entry := range policy.Channels {
		for index, upstream := range upstreams {
			if upstream.ChannelUID != entry.ChannelUID {
				continue
			}
			if GetChannelStatus(&upstream) == "disabled" {
				break
			}
			visibleChannels = append(visibleChannels, entry)
			views = append(views, SubagentRoutingChannelView{
				ChannelUID: upstream.ChannelUID, ChannelIndex: index, ChannelName: upstream.Name,
				ServiceType: upstream.ServiceType, Status: GetChannelStatus(&upstream), EffectiveState: GetChannelEffectiveState(&upstream),
				Enabled:   entry.Enabled,
				SiteGroup: upstream.SiteGroup, GroupMultiplier: upstream.GroupMultiplier,
			})
			break
		}
	}
	policy.Channels = visibleChannels
	return SubagentRoutingView{
		Protocol: protocol, Activated: activated, Revision: SubagentRoutingRevision(cfg, protocol), Policy: *policy,
		Channels: views,
	}, nil
}

func (cm *ConfigManager) GetSubagentRouting(protocol string) (SubagentRoutingView, error) {
	cm.mu.RLock()
	cfg := cm.config.deepCopy()
	cm.mu.RUnlock()
	return BuildSubagentRoutingView(cfg, protocol)
}

func (cm *ConfigManager) UpdateSubagentRouting(protocol, revision string, policy SubagentRoutingPolicy) (SubagentRoutingView, error) {
	protocol, ok := NormalizeSubagentProtocol(protocol)
	if !ok {
		return SubagentRoutingView{}, fmt.Errorf("%w: 不支持的协议 %s", ErrInvalidSubagentRouting, protocol)
	}
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if SubagentRoutingRevision(cm.config, protocol) != revision {
		return SubagentRoutingView{}, ErrSubagentRoutingRevisionConflict
	}
	upstreams := UpstreamsForProtocol(cm.config, protocol)
	validUIDs := make(map[string]struct{}, len(upstreams))
	for _, upstream := range upstreams {
		validUIDs[upstream.ChannelUID] = struct{}{}
	}
	seen := make(map[string]struct{}, len(policy.Channels))
	for i := range policy.Channels {
		uid := strings.TrimSpace(policy.Channels[i].ChannelUID)
		if uid == "" {
			return SubagentRoutingView{}, fmt.Errorf("%w: channelUid 不能为空", ErrInvalidSubagentRouting)
		}
		if _, exists := validUIDs[uid]; !exists {
			return SubagentRoutingView{}, fmt.Errorf("%w: 渠道 UID 不属于 %s: %s", ErrInvalidSubagentRouting, protocol, uid)
		}
		if _, exists := seen[uid]; exists {
			return SubagentRoutingView{}, fmt.Errorf("%w: 渠道 UID 重复: %s", ErrInvalidSubagentRouting, uid)
		}
		seen[uid] = struct{}{}
		policy.Channels[i].ChannelUID = uid
	}
	policy.Channels = preserveHiddenSubagentChannels(cm.config, protocol, append([]SubagentRoutingChannel(nil), policy.Channels...))
	next := cm.config.deepCopy()
	if next.SubagentRouting == nil {
		next.SubagentRouting = make(map[string]SubagentRoutingPolicy)
	}
	next.SubagentRouting[protocol] = policy
	if err := cm.saveConfigLocked(next); err != nil {
		return SubagentRoutingView{}, err
	}
	return BuildSubagentRoutingView(cm.config, protocol)
}

// preserveHiddenSubagentChannels 保留已激活策略中未提交的备用池条目及其相对位置：
// 面板只提交可见渠道，其余原位置按提交顺序依次填入，多出的提交条目追加在末尾。
func preserveHiddenSubagentChannels(cfg Config, protocol string, submitted []SubagentRoutingChannel) []SubagentRoutingChannel {
	previous, activated := SubagentRoutingForConfig(cfg, protocol)
	if !activated {
		return submitted
	}
	hidden := make(map[string]struct{})
	upstreams := UpstreamsForProtocol(cfg, protocol)
	for i := range upstreams {
		if GetChannelStatus(&upstreams[i]) == "disabled" {
			hidden[upstreams[i].ChannelUID] = struct{}{}
		}
	}
	for _, entry := range submitted {
		delete(hidden, entry.ChannelUID)
	}
	merged := make([]SubagentRoutingChannel, 0, len(previous.Channels)+len(submitted))
	next := 0
	for _, entry := range previous.Channels {
		if _, ok := hidden[entry.ChannelUID]; ok {
			merged = append(merged, entry)
			continue
		}
		if next < len(submitted) {
			merged = append(merged, submitted[next])
			next++
		}
	}
	return append(merged, submitted[next:]...)
}

func appendSubagentChannelLocked(cfg *Config, protocol, uid string) {
	policy, activated := SubagentRoutingForConfig(*cfg, protocol)
	if !activated {
		return
	}
	policy.Channels = append(policy.Channels, SubagentRoutingChannel{ChannelUID: uid, Enabled: true})
	cfg.SubagentRouting = maps.Clone(cfg.SubagentRouting)
	cfg.SubagentRouting[protocol] = *policy
}

func removeSubagentChannelLocked(cfg *Config, protocol, uid string) {
	policy, activated := SubagentRoutingForConfig(*cfg, protocol)
	if !activated {
		return
	}
	channels := policy.Channels[:0]
	for _, channel := range policy.Channels {
		if channel.ChannelUID != uid {
			channels = append(channels, channel)
		}
	}
	policy.Channels = channels
	// SubagentRoutingForConfig 已复制当前策略的成员列表，候选配置只需隔离映射。
	cfg.SubagentRouting = maps.Clone(cfg.SubagentRouting)
	cfg.SubagentRouting[protocol] = *policy
}

// retiredSubagentModelSources 列出可能残留已退役子代理模型字段的渠道数组。
var retiredSubagentModelSources = []struct{ key, protocol string }{
	{"upstream", "messages"}, {"responsesUpstream", "responses"}, {"chatUpstream", "chat"},
	{"geminiUpstream", "gemini"}, {"imagesUpstream", "images"}, {"vectorsUpstream", "vectors"},
}

// warnRetiredSubagentModels 检测已退役的子代理模型配置（策略 model 与渠道 subagentModel）。
// 这些字段解码时已被忽略；存在非空值时告警并返回 true，让加载流程重写配置以清除残留。
func warnRetiredSubagentModels(rawConfig map[string]json.RawMessage) bool {
	found := false
	var routing map[string]struct {
		Model string `json:"model"`
	}
	if raw, ok := rawConfig["subagentRouting"]; ok && json.Unmarshal(raw, &routing) == nil {
		for protocol, policy := range routing {
			if model := strings.TrimSpace(policy.Model); model != "" {
				log.Printf("[Config-Subagent] 警告: %s 子代理默认模型 %q 已退役，子代理将使用客户端请求模型；如需指定请改在客户端配置", protocol, model)
				found = true
			}
		}
	}
	for _, source := range retiredSubagentModelSources {
		var channels []struct {
			Name          string `json:"name"`
			SubagentModel string `json:"subagentModel"`
		}
		raw, ok := rawConfig[source.key]
		if !ok || json.Unmarshal(raw, &channels) != nil {
			continue
		}
		for _, channel := range channels {
			if model := strings.TrimSpace(channel.SubagentModel); model != "" {
				log.Printf("[Config-Subagent] 警告: %s 渠道 %s 的子代理模型 %q 已退役，子代理将使用客户端请求模型", source.protocol, channel.Name, model)
				found = true
			}
		}
	}
	return found
}
