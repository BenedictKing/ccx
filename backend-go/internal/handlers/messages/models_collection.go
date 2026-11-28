package messages

import (
	"context"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/scheduler"
)

const (
	modelsUsageWindow       = 72 * time.Hour
	modelsUsageQueryTimeout = 500 * time.Millisecond
	modelsCollectTimeout    = 2 * time.Second
	modelsMaxChannels       = 5
)

var modelsChannelKinds = [...]scheduler.ChannelKind{
	scheduler.ChannelKindMessages,
	scheduler.ChannelKindResponses,
	scheduler.ChannelKindChat,
	scheduler.ChannelKindGemini,
	scheduler.ChannelKindImages,
	scheduler.ChannelKindVectors,
}

type modelsCollectionRequest struct {
	ctx          context.Context
	cfgManager   *config.ConfigManager
	cfg          config.Config
	usage        map[string]map[string]int
	nativeModels func(string, *config.UpstreamConfig) []string
	routePrefix  string
	channelName  string
}

type modelsKindResult struct {
	live         []ModelEntry
	supplement   []ModelEntry
	hasCandidate bool
}

func collectModelsFromAllKinds(req modelsCollectionRequest) map[scheduler.ChannelKind]modelsKindResult {
	var collected [len(modelsChannelKinds)]modelsKindResult
	var wg sync.WaitGroup
	for i, kind := range modelsChannelKinds {
		wg.Go(func() { collected[i] = collectModelsForKind(req, kind) })
	}
	wg.Wait()

	results := make(map[scheduler.ChannelKind]modelsKindResult, len(modelsChannelKinds))
	for i, kind := range modelsChannelKinds {
		results[kind] = collected[i]
	}
	return results
}

func collectModelsForKind(req modelsCollectionRequest, kind scheduler.ChannelKind) modelsKindResult {
	channels := rankedModelsChannels(req, kind)
	selected := make([]*config.UpstreamConfig, 0, min(len(channels), modelsMaxChannels))
	var disabledKeyFallback *config.UpstreamConfig
	for _, channel := range channels {
		if len(channel.APIKeys) == 0 {
			if disabledKeyFallback == nil {
				disabledKeyFallback = channel
			}
		} else if len(selected) < modelsMaxChannels {
			selected = append(selected, channel)
		}
	}

	ctx, cancel := context.WithTimeout(req.ctx, modelsCollectTimeout)
	defer cancel()

	reason := "recent_usage_rank"
	if req.channelName != "" {
		reason = "channel_pin"
	}
	lists := make([][]ModelEntry, len(selected))
	var wg sync.WaitGroup
	for i, channel := range selected {
		wg.Go(func() { lists[i] = fetchModelsFromUpstream(ctx, req, kind, channel, reason) })
	}

	result := modelsKindResult{hasCandidate: len(selected) > 0}
	if req.nativeModels != nil {
		for _, channel := range channels {
			if len(channel.APIKeys) == 0 {
				continue
			}
			for _, id := range req.nativeModels(string(kind), channel) {
				id = strings.TrimSpace(id)
				if id == "" || !channel.SupportsModel(id) || config.RedirectModel(id, channel) != id {
					continue
				}
				result.supplement = append(result.supplement, normalizeModelEntry(ModelEntry{
					ID: id, InputModalities: inputModalitiesForRequestModel(channel, id),
				}, channel, req.cfg.UpstreamModelCapabilities))
			}
		}
	}

	wg.Wait()
	for i, live := range lists {
		if len(live) == 0 {
			result.supplement = append(result.supplement, configuredModelsForUpstream(selected[i], req.cfg.UpstreamModelCapabilities)...)
		}
	}
	result.live = mergeModels(lists...)
	// 保留仅有停用 Key 的旧回退，但不超出该协议的查询上限或请求范围。
	if len(result.live) == 0 && len(selected) < modelsMaxChannels && disabledKeyFallback != nil && ctx.Err() == nil {
		result.live = fetchModelsFromUpstream(ctx, req, kind, disabledKeyFallback, "disabled_key_fallback")
	}

	if len(result.live) > 0 || len(result.supplement) > 0 {
		log.Printf("[%s-Models] 协议采集完成: selectedChannels=%d, live=%d, supplemental=%d",
			channelKindLabel(kind), len(selected), len(result.live), len(result.supplement))
	}
	return result
}

func rankedModelsChannels(req modelsCollectionRequest, kind scheduler.ChannelKind) []*config.UpstreamConfig {
	type candidate struct {
		channel  *config.UpstreamConfig
		priority int
	}
	upstreams := config.UpstreamsForProtocol(req.cfg, string(kind))
	candidates := make([]candidate, 0, len(upstreams))
	for i := range upstreams {
		ch := &upstreams[i]
		if config.GetChannelStatus(ch) == "disabled" || ch.RoutePrefix != req.routePrefix ||
			(req.channelName != "" && ch.Name != req.channelName) ||
			(len(ch.APIKeys) == 0 && len(ch.DisabledAPIKeys) == 0) {
			continue
		}
		candidates = append(candidates, candidate{channel: ch, priority: config.GetChannelPriority(ch, i)})
	}

	usage := req.usage[string(kind)]
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if aCount, bCount := usage[a.channel.ChannelUID], usage[b.channel.ChannelUID]; aCount != bCount {
			return aCount > bCount
		}
		return a.priority < b.priority
	})
	if req.channelName != "" && len(candidates) > 1 {
		candidates = candidates[:1]
	}
	channels := make([]*config.UpstreamConfig, 0, len(candidates))
	for _, c := range candidates {
		channels = append(channels, c.channel)
	}
	return channels
}

func fetchModelsFromUpstream(ctx context.Context, req modelsCollectionRequest, kind scheduler.ChannelKind, channel *config.UpstreamConfig, reason string) []ModelEntry {
	body, ok := requestModelsFromUpstream(ctx, req.cfgManager, channel, "GET", "", kind, reason)
	if !ok {
		return nil
	}
	return parseModelsResponseForKind(body, channel, req.cfg.UpstreamModelCapabilities, kind)
}

func configuredModelsForUpstream(upstream *config.UpstreamConfig, globalCapabilities map[string]config.UpstreamModelCapability) []ModelEntry {
	explicitModels := explicitSupportedModelIDs(upstream.SupportedModels)
	models := make([]ModelEntry, 0, len(explicitModels))
	for _, modelID := range explicitModels {
		if _, isRedirectSource := upstream.ModelMapping[modelID]; isRedirectSource {
			continue
		}
		models = append(models, ModelEntry{ID: modelID, Object: "model"})
	}
	return enrichModelsForUpstream(models, upstream, globalCapabilities)
}

func explicitSupportedModelIDs(rules []string) []string {
	seen := make(map[string]bool, len(rules))
	models := make([]string, 0, len(rules))

	for _, raw := range rules {
		for _, rule := range splitSupportedModelFallbackInput(raw) {
			if rule == "" || strings.HasPrefix(rule, "!") || strings.Contains(rule, "*") {
				continue
			}
			if seen[rule] {
				continue
			}
			seen[rule] = true
			models = append(models, rule)
		}
	}

	return models
}

func splitSupportedModelFallbackInput(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == '，' || r == '、'
	})
}
