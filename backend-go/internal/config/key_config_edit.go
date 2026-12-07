package config

import (
	"reflect"
	"strings"
)

// preserveKeySiteState keeps authoritative site fields when an older admin client
// submits the entire Key configuration list.
func preserveKeySiteState(current, submitted []APIKeyConfig) []APIKeyConfig {
	byKey := make(map[string]APIKeyConfig, len(current))
	for _, cfg := range current {
		byKey[cfg.Key] = cfg
	}
	out := normalizeAPIKeyConfigs(nil, submitted)
	for i := range out {
		old := byKey[out[i].Key]
		copyKeySiteState(&out[i], old)
		delete(byKey, out[i].Key)
	}
	for _, cfg := range current {
		if _, missing := byKey[cfg.Key]; missing && (cfg.SiteDetached || cfg.SourceAccountUID != "" || cfg.SourceRemoteTokenID != 0 || cfg.RemoteStatus != "") {
			kept := APIKeyConfig{Key: cfg.Key}
			copyKeySiteState(&kept, cfg)
			out = append(out, kept)
		}
	}
	return out
}

func copyKeySiteState(dst *APIKeyConfig, src APIKeyConfig) {
	dst.SourceAccountUID = src.SourceAccountUID
	dst.SourceRemoteTokenID = src.SourceRemoteTokenID
	dst.RemoteStatus = src.RemoteStatus
	dst.SiteDetached = src.SiteDetached
	if src.SourceAccountUID != "" && strings.HasPrefix(src.QuotaGroup, src.SourceAccountUID+"/") {
		dst.QuotaGroup = src.QuotaGroup
	}
}

// mergeEditedKeyConfigs applies only the editable fields that differ from the
// opened draft; membership is handled separately by the apiKeys merge.
func mergeEditedKeyConfigs(current, baseline, submitted []APIKeyConfig) []APIKeyConfig {
	base := make(map[string]APIKeyConfig, len(baseline))
	for _, cfg := range normalizeAPIKeyConfigs(nil, baseline) {
		base[cfg.Key] = cfg
	}
	out := normalizeAPIKeyConfigs(nil, current)
	positions := make(map[string]int, len(out))
	for i, cfg := range out {
		positions[cfg.Key] = i
	}
	apply := func(key string, before, after APIKeyConfig) {
		index, exists := positions[key]
		cfg := APIKeyConfig{Key: key}
		if exists {
			cfg = out[index]
		}
		old := cfg
		applyKeySetting(&cfg.Name, before.Name, after.Name)
		applyKeySetting(&cfg.Enabled, before.Enabled, after.Enabled)
		applyKeySetting(&cfg.QuotaGroup, before.QuotaGroup, after.QuotaGroup)
		applyKeySetting(&cfg.RateLimitRPM, before.RateLimitRPM, after.RateLimitRPM)
		applyKeySetting(&cfg.RateLimitWindowMinutes, before.RateLimitWindowMinutes, after.RateLimitWindowMinutes)
		applyKeySetting(&cfg.RateLimitMaxConcurrent, before.RateLimitMaxConcurrent, after.RateLimitMaxConcurrent)
		applyKeySetting(&cfg.RateLimitAutoFromHeaders, before.RateLimitAutoFromHeaders, after.RateLimitAutoFromHeaders)
		applyKeySetting(&cfg.Weight, before.Weight, after.Weight)
		applyKeySetting(&cfg.Models, before.Models, after.Models)
		copyKeySiteState(&cfg, old)
		if exists {
			out[index] = cfg
		} else if IsAPIKeyConfigEffective(cfg) {
			out = append(out, cfg)
		}
	}
	for _, cfg := range normalizeAPIKeyConfigs(nil, submitted) {
		apply(cfg.Key, base[cfg.Key], cfg)
		delete(base, cfg.Key)
	}
	for key, before := range base {
		apply(key, before, APIKeyConfig{})
	}
	return out
}

func applyKeySetting[T any](current *T, before, after T) {
	if !reflect.DeepEqual(before, after) {
		*current = after
	}
}
