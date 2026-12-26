package config

import "testing"

func TestResolveAgentModelProfile_CodexBuiltins(t *testing.T) {
	profile := ResolveAgentModelProfile("gpt-5.4", nil)
	if !profile.Known {
		t.Fatal("expected built-in gpt-5.4 profile")
	}
	if profile.Profile.ContextWindowTokens != 272000 {
		t.Fatalf("ContextWindowTokens = %d, want 272000", profile.Profile.ContextWindowTokens)
	}
	if profile.Profile.MaxContextWindowTokens != 1000000 {
		t.Fatalf("MaxContextWindowTokens = %d, want 1000000", profile.Profile.MaxContextWindowTokens)
	}
	if profile.Profile.TruncationMode != "tokens" {
		t.Fatalf("TruncationMode = %q, want tokens", profile.Profile.TruncationMode)
	}
}

func TestResolveAgentModelProfile_GPT56BedrockBuiltins(t *testing.T) {
	profile := ResolveAgentModelProfile("gpt-5.6-sol", nil)
	if !profile.Known {
		t.Fatal("expected built-in gpt-5.6-sol profile")
	}
	if profile.Profile.ContextWindowTokens != 272000 {
		t.Fatalf("ContextWindowTokens = %d, want 272000", profile.Profile.ContextWindowTokens)
	}
	if profile.Profile.MaxContextWindowTokens != 272000 {
		t.Fatalf("MaxContextWindowTokens = %d, want 272000", profile.Profile.MaxContextWindowTokens)
	}
	if !containsString(profile.Profile.ReasoningEfforts, "max") {
		t.Fatalf("ReasoningEfforts = %v, want max", profile.Profile.ReasoningEfforts)
	}
}

func TestResolveAgentModelProfile_LatestBuiltins(t *testing.T) {
	for _, tt := range []struct {
		model, display string
		context        int
	}{
		{"gpt-6.3-astra", "GPT-6.3 Astra", 272000},
		{"gpt-6.2-sol", "GPT-6.2 Sol", 500000},
		{"gpt-6.2-astra", "GPT-6.2 Astra", 272000},
		{"claude-opus-5-6", "Claude Opus 5.6", 1000000},
		{"claude-sonnet-5-6", "Claude Sonnet 5.6", 1000000},
		{"claude-fable-5-2", "Claude Fable 5.2", 1000000},
		{"claude-mythos-5-2", "Claude Mythos 5.2", 1000000},
		{"claude-opus-5-5", "Claude Opus 5.5", 1000000},
		{"claude-sonnet-5-5", "Claude Sonnet 5.5", 1000000},
		{"claude-haiku-5-5", "Claude Haiku 5.5", 1000000},
		{"glm-5.4[1m]", "GLM-5.4", 1048576},
		{"MiniMax-M4", "MiniMax M4", 1000000},
		{"MiniMax-M3.1-Flash", "MiniMax M3.1 Flash", 1000000},
		{"deepseek-v4.1-flash-1214", "DeepSeek V4.1 Flash", 1000000},
		{"deepseek-flash", "DeepSeek V4.1 Flash alias", 1000000},
	} {
		t.Run(tt.model, func(t *testing.T) {
			profile := ResolveAgentModelProfile(tt.model, nil)
			if !profile.Known || profile.Profile.DisplayName != tt.display {
				t.Fatalf("profile = %+v, want display %q", profile, tt.display)
			}
			if profile.Profile.ContextWindowTokens != tt.context {
				t.Fatalf("ContextWindowTokens = %d, want %d", profile.Profile.ContextWindowTokens, tt.context)
			}
		})
	}
}

// GPT-6.3 Astra 与 astra 短别名共用后缀：精确模型名必须命中更精确的专属条目，并沿用官方两档定价。
func TestResolveUpstreamCapability_GPT63AstraBuiltin(t *testing.T) {
	const wantPattern = `(?:^|[-/])gpt-6\.3-astra(?=$|@)`

	for _, variant := range []string{"gpt-6.3-astra", "GPT-6.3-ASTRA", "openai/gpt-6.3-astra", "gpt-6.3-astra@custom"} {
		t.Run(variant, func(t *testing.T) {
			resolved := ResolveUpstreamCapability(variant, nil, nil)
			capability := resolved.Capability
			if !resolved.Known || resolved.Source != "builtin" || resolved.MatchedPattern != wantPattern {
				t.Fatalf("resolved = %+v, want builtin match %q", resolved, wantPattern)
			}
			if capability.DisplayName != "GPT-6.3 Astra" {
				t.Fatalf("DisplayName = %q, want GPT-6.3 Astra", capability.DisplayName)
			}
			if capability.ContextWindowTokens != 1050000 || capability.MaxOutputTokens != 128000 {
				t.Fatalf("unexpected token limits: %+v", capability)
			}
			wantEfforts := []string{"low", "medium", "high", "xhigh", "max"}
			if len(capability.ReasoningEfforts) != len(wantEfforts) {
				t.Fatalf("ReasoningEfforts = %v, want %v", capability.ReasoningEfforts, wantEfforts)
			}
			for i, effort := range wantEfforts {
				if capability.ReasoningEfforts[i] != effort {
					t.Fatalf("ReasoningEfforts = %v, want %v", capability.ReasoningEfforts, wantEfforts)
				}
			}
			for _, key := range []string{"vision", "audioInput", "toolCalls", "jsonMode", "webSearch"} {
				if !capability.Capabilities[key] {
					t.Errorf("Capabilities[%s] = false, want true", key)
				}
			}

			pricing := capability.Pricing
			if pricing == nil {
				t.Fatal("missing registered pricing")
			}
			if pricing.Unit != "per_1m_tokens_usd" || pricing.Currency != "USD" {
				t.Fatalf("unit/currency = %s/%s, want per_1m_tokens_usd/USD", pricing.Unit, pricing.Currency)
			}
			assertFloatPointerValue(t, pricing.InputCacheMissPrice, 8, "input price")
			assertFloatPointerValue(t, pricing.InputCacheHitPrice, 0.4, "cache hit price")
			assertFloatPointerValue(t, pricing.OutputPrice, 40, "output price")

			if len(pricing.Tiers) != 2 {
				t.Fatalf("len(Pricing.Tiers) = %d, want 2", len(pricing.Tiers))
			}
			shortTier, longTier := pricing.Tiers[0], pricing.Tiers[1]
			if shortTier.InputTokensAbove != 0 || shortTier.InputTokensUpTo != 272000 {
				t.Fatalf("short tier bounds = (%d, %d), want (0, 272000)", shortTier.InputTokensAbove, shortTier.InputTokensUpTo)
			}
			assertFloatPointerValue(t, shortTier.InputCacheMissPrice, 8, "Pricing.Tiers[0].InputCacheMissPrice")
			assertFloatPointerValue(t, shortTier.InputCacheHitPrice, 0.4, "Pricing.Tiers[0].InputCacheHitPrice")
			assertFloatPointerValue(t, shortTier.OutputPrice, 40, "Pricing.Tiers[0].OutputPrice")
			if longTier.InputTokensAbove != 272000 || longTier.InputTokensUpTo != 1050000 {
				t.Fatalf("long tier bounds = (%d, %d), want (272000, 1050000)", longTier.InputTokensAbove, longTier.InputTokensUpTo)
			}
			assertFloatPointerValue(t, longTier.InputCacheMissPrice, 16, "Pricing.Tiers[1].InputCacheMissPrice")
			assertFloatPointerValue(t, longTier.InputCacheHitPrice, 0.8, "Pricing.Tiers[1].InputCacheHitPrice")
			assertFloatPointerValue(t, longTier.OutputPrice, 60, "Pricing.Tiers[1].OutputPrice")
		})
	}

	profile := ResolveAgentModelProfile("gpt-6.3-astra", nil)
	if !profile.Known || profile.MatchedPattern != "gpt-6.3-astra" {
		t.Fatalf("profile = %+v, want builtin gpt-6.3-astra", profile)
	}
	if profile.Profile.MaxContextWindowTokens != 1050000 || !profile.Profile.SupportsPriorityTier {
		t.Fatalf("unexpected profile: %+v", profile.Profile)
	}
	if !containsString(profile.Profile.ReasoningEfforts, "max") || containsString(profile.Profile.ReasoningEfforts, "none") {
		t.Fatalf("ReasoningEfforts = %v, want low~max without none", profile.Profile.ReasoningEfforts)
	}

	// 行业配置（如医疗版）有独立计费口径，不得被通用条目或 astra 别名误吃。
	if resolved := ResolveUpstreamCapability("gpt-6.3-astra-healthcare", nil, nil); resolved.Known && resolved.Capability.DisplayName == "GPT-6.3 Astra" {
		t.Errorf("unexpected partial match for gpt-6.3-astra-healthcare: %s", resolved.MatchedPattern)
	}
}

// 无版本号的短别名默认指向同系列最新版本：astra 按 GPT-6.3 Astra 解析，固定版本名称保持原条目。
func TestResolveUpstreamCapability_AstraAliasFollowsLatest(t *testing.T) {
	const aliasPattern = `(?:^|[-/])astra(?=$|@)`

	for _, variant := range []string{"astra", "ASTRA", "openai/astra", "astra@custom"} {
		t.Run("alias "+variant, func(t *testing.T) {
			resolved := ResolveUpstreamCapability(variant, nil, nil)
			capability := resolved.Capability
			if !resolved.Known || resolved.Source != "builtin" || resolved.MatchedPattern != aliasPattern {
				t.Fatalf("resolved = %+v, want builtin match %q", resolved, aliasPattern)
			}
			if capability.DisplayName != "GPT-6.3 Astra" {
				t.Fatalf("DisplayName = %q, want GPT-6.3 Astra", capability.DisplayName)
			}
			if capability.Pricing == nil {
				t.Fatal("missing registered pricing")
			}
			assertFloatPointerValue(t, capability.Pricing.InputCacheMissPrice, 8, "input price")
			assertFloatPointerValue(t, capability.Pricing.OutputPrice, 40, "output price")
		})
	}

	for _, tt := range []struct{ model, pattern string }{
		{"gpt-6-astra", `(?:^|[-/])gpt-6-astra(?=$|@)`},
		{"gpt-6", `(?:^|[-/])gpt-6(?=$|@)`},
	} {
		t.Run(tt.model, func(t *testing.T) {
			resolved := ResolveUpstreamCapability(tt.model, nil, nil)
			if !resolved.Known || resolved.MatchedPattern != tt.pattern || resolved.Capability.DisplayName != "GPT-6 Astra" {
				t.Fatalf("resolved = %+v, want GPT-6 Astra via %q", resolved, tt.pattern)
			}
			if resolved.Capability.Pricing == nil {
				t.Fatal("missing registered pricing")
			}
			assertFloatPointerValue(t, resolved.Capability.Pricing.InputCacheMissPrice, 10, "input price")
			assertFloatPointerValue(t, resolved.Capability.Pricing.OutputPrice, 50, "output price")
		})
	}
}

// assertGemini4BuiltinVariant 校验 Gemini 4 条目的通用形态：统一 1M 上下文、long decode 最高 1M 输出、
// adaptive 思考、与官方能力表一致的能力集合，以及不含缓存写入价的单档官方美元定价。
func assertGemini4BuiltinVariant(t *testing.T, variant, wantPattern, displayName string, wantEfforts []string, input, hit, output float64) {
	t.Helper()

	resolved := ResolveUpstreamCapability(variant, nil, nil)
	capability := resolved.Capability
	if !resolved.Known || resolved.Source != "builtin" || resolved.MatchedPattern != wantPattern {
		t.Fatalf("resolved = %+v, want builtin match %q", resolved, wantPattern)
	}
	if capability.Provider != "google" || capability.DisplayName != displayName {
		t.Fatalf("unexpected identity: %s/%q, want google/%s", capability.Provider, capability.DisplayName, displayName)
	}
	if capability.ContextWindowTokens != 1048576 || capability.MaxOutputTokens != 1048576 {
		t.Fatalf("unexpected token limits: %+v", capability)
	}
	if capability.ThinkingMode != "adaptive" {
		t.Fatalf("ThinkingMode = %q, want adaptive", capability.ThinkingMode)
	}
	if len(capability.ReasoningEfforts) != len(wantEfforts) {
		t.Fatalf("ReasoningEfforts = %v, want %v", capability.ReasoningEfforts, wantEfforts)
	}
	for i, effort := range wantEfforts {
		if capability.ReasoningEfforts[i] != effort {
			t.Fatalf("ReasoningEfforts = %v, want %v", capability.ReasoningEfforts, wantEfforts)
		}
	}
	for _, key := range []string{"document", "vision", "audioInput", "videoInput", "toolCalls", "webSearch", "codeExecution", "structuredOutput", "contextCaching"} {
		if !capability.Capabilities[key] {
			t.Errorf("Capabilities[%s] = false, want true", key)
		}
	}

	pricing := capability.Pricing
	if pricing == nil {
		t.Fatal("missing registered pricing")
	}
	if pricing.Unit != "per_1m_tokens_usd" || pricing.Currency != "USD" {
		t.Fatalf("unit/currency = %s/%s, want per_1m_tokens_usd/USD", pricing.Unit, pricing.Currency)
	}
	assertFloatPointerValue(t, pricing.InputCacheMissPrice, input, "input price")
	assertFloatPointerValue(t, pricing.InputCacheHitPrice, hit, "cache hit price")
	assertFloatPointerValue(t, pricing.OutputPrice, output, "output price")
	// 官方只公布隐式缓存读取价，未公布缓存写入价，也不设阶梯。
	if len(pricing.Tiers) != 0 {
		t.Errorf("tiers = %+v, want single tier", pricing.Tiers)
	}
	if pricing.CacheCreation5mPrice != nil || pricing.CacheCreation1hPrice != nil {
		t.Errorf("unexpected cache write pricing: %v/%v", pricing.CacheCreation5mPrice, pricing.CacheCreation1hPrice)
	}
}

// assertNoGeminiPartialMatch 确保带额外后缀的变体不会被同族模式误吃。
func assertNoGeminiPartialMatch(t *testing.T, displayName string, variants ...string) {
	t.Helper()

	for _, variant := range variants {
		if resolved := ResolveUpstreamCapability(variant, nil, nil); resolved.Known && resolved.Capability.DisplayName == displayName {
			t.Errorf("unexpected partial match for %q: %s", variant, resolved.MatchedPattern)
		}
	}
}

// Gemini Helium 的官方模型 ID 不带代际号（gemini-helium），带 4- 的写法是生态别名，两者归入同一条目；
// EAP、latest 等变体不得被该模式误吃。
func TestResolveUpstreamCapability_GeminiHeliumBuiltin(t *testing.T) {
	const wantPattern = `(?:^|[-/])gemini-(?:4-)?helium(?=$|@)`

	for _, variant := range []string{"gemini-helium", "Gemini-4-Helium", "google/gemini-helium", "models/gemini-helium", "gemini-helium@custom"} {
		t.Run(variant, func(t *testing.T) {
			assertGemini4BuiltinVariant(t, variant, wantPattern, "Gemini Helium", []string{"minimal", "low", "medium", "high", "xhigh"}, 1.5, 0.075, 7.5)
		})
	}

	assertNoGeminiPartialMatch(t, "Gemini Helium", "gemini-4-helium-eap", "gemini-helium-latest", "gemini-helium-pro")

	// 前代 Hydrogen 保持独立条目。
	if resolved := ResolveUpstreamCapability("gemini-4-hydrogen", nil, nil); !resolved.Known || resolved.Capability.DisplayName != "Gemini 4 Hydrogen" {
		t.Fatalf("gemini-4-hydrogen resolved = %+v, want Gemini 4 Hydrogen", resolved)
	}
}

// Gemini 4 Neon 的官方模型 ID 带代际号：思考档位为 low~xhigh 且不含 minimal，cyber-permissive 等变体不得被误吃。
func TestResolveUpstreamCapability_Gemini4NeonBuiltin(t *testing.T) {
	const wantPattern = `(?:^|[-/])gemini-4-neon(?=$|@)`

	for _, variant := range []string{"gemini-4-neon", "GEMINI-4-NEON", "google/gemini-4-neon", "models/gemini-4-neon", "gemini-4-neon@custom"} {
		t.Run(variant, func(t *testing.T) {
			assertGemini4BuiltinVariant(t, variant, wantPattern, "Gemini 4 Neon", []string{"low", "medium", "high", "xhigh"}, 3, 0.15, 15)
		})
	}

	assertNoGeminiPartialMatch(t, "Gemini 4 Neon", "gemini-4-neon-cyber-permissive", "gemini-4-neon-latest", "gemini-neon")
}

func TestResolveAgentModelProfile_ClaudeBuiltins(t *testing.T) {
	profile := ResolveAgentModelProfile("claude-sonnet-4-6", nil)
	if !profile.Known {
		t.Fatal("expected built-in claude-sonnet-4-6 profile")
	}
	if profile.Profile.ContextWindowTokens != 1000000 {
		t.Fatalf("ContextWindowTokens = %d, want 1000000", profile.Profile.ContextWindowTokens)
	}
	if profile.Profile.MaxOutputTokens != 64000 {
		t.Fatalf("MaxOutputTokens = %d, want 64000", profile.Profile.MaxOutputTokens)
	}

	alias := ResolveAgentModelProfile("sonnet", nil)
	if !alias.Known {
		t.Fatal("expected built-in sonnet alias profile")
	}
	if alias.Profile.ContextWindowTokens != 1000000 {
		t.Fatalf("alias ContextWindowTokens = %d, want 1000000", alias.Profile.ContextWindowTokens)
	}
	// sonnet 短别名跟随同系列最新版本（Sonnet 5.6），最大输出为 128000。
	if alias.Profile.MaxOutputTokens != 128000 {
		t.Fatalf("alias MaxOutputTokens = %d, want 128000", alias.Profile.MaxOutputTokens)
	}

	// haiku 短别名跟随同系列最新版本（Haiku 5.5），窗口 1000000、最大输出 128000。
	haiku := ResolveAgentModelProfile("haiku", nil)
	if !haiku.Known {
		t.Fatal("expected built-in haiku alias profile")
	}
	if haiku.Profile.ContextWindowTokens != 1000000 || haiku.Profile.MaxOutputTokens != 128000 {
		t.Fatalf("haiku alias window/output = %d/%d, want 1000000/128000", haiku.Profile.ContextWindowTokens, haiku.Profile.MaxOutputTokens)
	}
}

func TestResolveAgentModelProfile_GlobalOverrideWins(t *testing.T) {
	profile := ResolveAgentModelProfile("gpt-5.4", map[string]AgentModelProfile{
		"gpt-5.4": {ContextWindowTokens: 512000},
	})
	if !profile.Known || profile.Source != "global" {
		t.Fatalf("profile source = %q known=%v, want global known", profile.Source, profile.Known)
	}
	if profile.Profile.ContextWindowTokens != 512000 {
		t.Fatalf("ContextWindowTokens = %d, want 512000", profile.Profile.ContextWindowTokens)
	}
}

func TestResolveUpstreamCapability_UsesActualModelAfterMapping(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{
			"agent": "claude-sonnet-4-6",
		},
	}

	resolved := ResolveUpstreamCapability("agent", upstream, nil)
	if !resolved.Known {
		t.Fatal("expected built-in upstream capability")
	}
	if resolved.ActualModel != "claude-sonnet-4-6" {
		t.Fatalf("ActualModel = %q, want claude-sonnet-4-6", resolved.ActualModel)
	}
	if resolved.Capability.ContextWindowTokens != 1000000 {
		t.Fatalf("ContextWindowTokens = %d, want 1000000", resolved.Capability.ContextWindowTokens)
	}
	if resolved.Capability.MaxOutputTokens != 64000 {
		t.Fatalf("MaxOutputTokens = %d, want 64000", resolved.Capability.MaxOutputTokens)
	}
}

func TestResolveUpstreamCapability_ChannelOverrideWins(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{"agent": "claude-sonnet-4-6"},
		ModelCapabilities: map[string]UpstreamModelCapability{
			"claude-sonnet-4-6": {ContextWindowTokens: 200000, MaxOutputTokens: 32000},
		},
	}

	resolved := ResolveUpstreamCapability("agent", upstream, map[string]UpstreamModelCapability{
		"claude-sonnet-4-6": {ContextWindowTokens: 500000},
	})
	if resolved.Source != "channel" {
		t.Fatalf("source = %q, want channel", resolved.Source)
	}
	if resolved.Capability.ContextWindowTokens != 200000 {
		t.Fatalf("ContextWindowTokens = %d, want 200000", resolved.Capability.ContextWindowTokens)
	}
}

func TestResolveUpstreamCapability_KimiK27Builtin(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{
			"agent": "Kimi-K2.7-Code-HighSpeed",
		},
	}

	resolved := ResolveUpstreamCapability("agent", upstream, nil)
	if !resolved.Known || resolved.Source != "builtin" {
		t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
	}
	if resolved.Capability.ContextWindowTokens != 262144 {
		t.Fatalf("ContextWindowTokens = %d, want 262144", resolved.Capability.ContextWindowTokens)
	}
	if resolved.Capability.MaxOutputTokens != 32768 {
		t.Fatalf("MaxOutputTokens = %d, want 32768", resolved.Capability.MaxOutputTokens)
	}
	if resolved.Capability.DefaultOutputTokens != 32768 {
		t.Fatalf("DefaultOutputTokens = %d, want 32768", resolved.Capability.DefaultOutputTokens)
	}
	if resolved.Capability.RecommendedOutputTokens != 32768 {
		t.Fatalf("RecommendedOutputTokens = %d, want 32768", resolved.Capability.RecommendedOutputTokens)
	}
	if resolved.Capability.ThinkingMode != "thinking" {
		t.Fatalf("ThinkingMode = %q, want thinking", resolved.Capability.ThinkingMode)
	}
}

func TestResolveUpstreamCapability_Qwen37MaxBuiltin(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{
			"agent": "qwen3.7-max-2026-05-20",
		},
	}

	resolved := ResolveUpstreamCapability("agent", upstream, nil)
	if !resolved.Known || resolved.Source != "builtin" {
		t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
	}
	if resolved.Capability.ContextWindowTokens != 991808 {
		t.Fatalf("ContextWindowTokens = %d, want 991808", resolved.Capability.ContextWindowTokens)
	}
	if resolved.Capability.MaxOutputTokens != 65536 {
		t.Fatalf("MaxOutputTokens = %d, want 65536", resolved.Capability.MaxOutputTokens)
	}
	if resolved.Capability.ThinkingMode != "thinking" {
		t.Fatalf("ThinkingMode = %q, want thinking", resolved.Capability.ThinkingMode)
	}
	pricing := resolved.Capability.Pricing
	if pricing == nil {
		t.Fatal("Pricing = nil, want qwen3.7-max pricing")
	}
	assertFloatPointerValue(t, pricing.InputCacheHitPrice, 2.4, "Pricing.InputCacheHitPrice")
	assertFloatPointerValue(t, pricing.InputCacheMissPrice, 12, "Pricing.InputCacheMissPrice")
	assertFloatPointerValue(t, pricing.OutputPrice, 36, "Pricing.OutputPrice")
}

func TestResolveUpstreamCapability_LongCat20Builtin(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{
			"agent": "LongCat-2.0",
		},
	}

	resolved := ResolveUpstreamCapability("agent", upstream, nil)
	if !resolved.Known || resolved.Source != "builtin" {
		t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
	}
	if resolved.Capability.Provider != "longcat" {
		t.Fatalf("Provider = %q, want longcat", resolved.Capability.Provider)
	}
	pricing := resolved.Capability.Pricing
	if pricing == nil {
		t.Fatal("Pricing = nil, want LongCat-2.0 pricing")
	}
	if pricing.Currency != "CNY" {
		t.Fatalf("Pricing.Currency = %q, want CNY", pricing.Currency)
	}
	assertFloatPointerValue(t, pricing.InputCacheHitPrice, 0.04, "Pricing.InputCacheHitPrice")
	assertFloatPointerValue(t, pricing.InputCacheMissPrice, 2, "Pricing.InputCacheMissPrice")
	assertFloatPointerValue(t, pricing.OutputPrice, 8, "Pricing.OutputPrice")
}

func TestResolveUpstreamCapability_Step37FlashBuiltin(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{
			"agent": "step-3.7-flash",
		},
	}

	resolved := ResolveUpstreamCapability("agent", upstream, nil)
	if !resolved.Known || resolved.Source != "builtin" {
		t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
	}
	if resolved.Capability.Provider != "stepfun" {
		t.Fatalf("Provider = %q, want stepfun", resolved.Capability.Provider)
	}
	if resolved.Capability.ContextWindowTokens != 262144 {
		t.Fatalf("ContextWindowTokens = %d, want 262144", resolved.Capability.ContextWindowTokens)
	}
	if resolved.Capability.ThinkingMode != "thinking" {
		t.Fatalf("ThinkingMode = %q, want thinking", resolved.Capability.ThinkingMode)
	}
	if !containsString(resolved.Capability.ReasoningEfforts, "medium") {
		t.Fatalf("ReasoningEfforts = %v, want medium", resolved.Capability.ReasoningEfforts)
	}
	if !resolved.Capability.Capabilities["vision"] {
		t.Fatal("step-3.7-flash should advertise vision")
	}
	if !resolved.Capability.Capabilities["videoInput"] {
		t.Fatal("step-3.7-flash should advertise videoInput")
	}
	if !resolved.Capability.Capabilities["toolCalls"] {
		t.Fatal("step-3.7-flash should advertise toolCalls")
	}
	pricing := resolved.Capability.Pricing
	if pricing == nil {
		t.Fatal("Pricing = nil, want step-3.7-flash pricing")
	}
	assertFloatPointerValue(t, pricing.InputCacheHitPrice, 0.27, "Pricing.InputCacheHitPrice")
	assertFloatPointerValue(t, pricing.InputCacheMissPrice, 1.35, "Pricing.InputCacheMissPrice")
	assertFloatPointerValue(t, pricing.OutputPrice, 8.1, "Pricing.OutputPrice")
}

func TestResolveUpstreamCapability_GPT56BedrockBuiltin(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{
			"agent": "gpt-5.6-terra",
		},
	}

	resolved := ResolveUpstreamCapability("agent", upstream, nil)
	if !resolved.Known || resolved.Source != "builtin" {
		t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
	}
	if resolved.Capability.Provider != "amazon-bedrock" {
		t.Fatalf("Provider = %q, want amazon-bedrock", resolved.Capability.Provider)
	}
	if resolved.Capability.ContextWindowTokens != 1050000 {
		t.Fatalf("ContextWindowTokens = %d, want 1050000", resolved.Capability.ContextWindowTokens)
	}
	if resolved.Capability.MaxOutputTokens != 128000 {
		t.Fatalf("MaxOutputTokens = %d, want 128000", resolved.Capability.MaxOutputTokens)
	}
	if !containsString(resolved.Capability.ReasoningEfforts, "max") {
		t.Fatalf("ReasoningEfforts = %v, want max", resolved.Capability.ReasoningEfforts)
	}
}

func TestResolveUpstreamCapability_Qwen37PlusTieredPricing(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{
			"agent": "qwen3.7-plus-2026-05-26",
		},
	}

	resolved := ResolveUpstreamCapability("agent", upstream, nil)
	if !resolved.Known || resolved.Source != "builtin" {
		t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
	}
	if resolved.Capability.ContextWindowTokens != 991808 {
		t.Fatalf("ContextWindowTokens = %d, want 991808", resolved.Capability.ContextWindowTokens)
	}
	if resolved.Capability.MaxOutputTokens != 65536 {
		t.Fatalf("MaxOutputTokens = %d, want 65536", resolved.Capability.MaxOutputTokens)
	}
	if !resolved.Capability.Capabilities["vision"] {
		t.Fatalf("Capabilities[vision] = false, want true")
	}
	pricing := resolved.Capability.Pricing
	if pricing == nil {
		t.Fatal("Pricing = nil, want qwen3.7-plus pricing")
	}
	if pricing.Currency != "CNY" {
		t.Fatalf("Pricing.Currency = %q, want CNY", pricing.Currency)
	}
	assertFloatPointerValue(t, pricing.InputCacheHitPrice, 0.4, "Pricing.InputCacheHitPrice")
	assertFloatPointerValue(t, pricing.InputCacheMissPrice, 2, "Pricing.InputCacheMissPrice")
	assertFloatPointerValue(t, pricing.OutputPrice, 8, "Pricing.OutputPrice")
	if len(pricing.Tiers) != 2 {
		t.Fatalf("len(Pricing.Tiers) = %d, want 2", len(pricing.Tiers))
	}

	firstTier := pricing.Tiers[0]
	if firstTier.InputTokensAbove != 0 || firstTier.InputTokensUpTo != 262144 {
		t.Fatalf("first tier bounds = (%d, %d), want (0, 262144)", firstTier.InputTokensAbove, firstTier.InputTokensUpTo)
	}
	assertFloatPointerValue(t, firstTier.InputCacheHitPrice, 0.4, "Pricing.Tiers[0].InputCacheHitPrice")
	assertFloatPointerValue(t, firstTier.InputCacheMissPrice, 2, "Pricing.Tiers[0].InputCacheMissPrice")
	assertFloatPointerValue(t, firstTier.OutputPrice, 8, "Pricing.Tiers[0].OutputPrice")

	secondTier := pricing.Tiers[1]
	if secondTier.InputTokensAbove != 262144 || secondTier.InputTokensUpTo != 1048576 {
		t.Fatalf("second tier bounds = (%d, %d), want (262144, 1048576)", secondTier.InputTokensAbove, secondTier.InputTokensUpTo)
	}
	assertFloatPointerValue(t, secondTier.InputCacheHitPrice, 1.2, "Pricing.Tiers[1].InputCacheHitPrice")
	assertFloatPointerValue(t, secondTier.InputCacheMissPrice, 6, "Pricing.Tiers[1].InputCacheMissPrice")
	assertFloatPointerValue(t, secondTier.OutputPrice, 24, "Pricing.Tiers[1].OutputPrice")
}

func TestResolveUpstreamCapability_MimoVisionCapabilities(t *testing.T) {
	upstream := &UpstreamConfig{}

	pro := ResolveUpstreamCapability("mimo-v2.5-pro", upstream, nil)
	if !pro.Known || pro.Source != "builtin" {
		t.Fatalf("pro source = %q known=%v, want builtin known", pro.Source, pro.Known)
	}
	if pro.Capability.ContextWindowTokens != 1048576 {
		t.Fatalf("pro ContextWindowTokens = %d, want 1048576", pro.Capability.ContextWindowTokens)
	}
	if pro.Capability.MaxOutputTokens != 131072 {
		t.Fatalf("pro MaxOutputTokens = %d, want 131072", pro.Capability.MaxOutputTokens)
	}
	if pro.Capability.Capabilities["vision"] {
		t.Fatal("mimo-v2.5-pro should not advertise vision")
	}

	multimodal := ResolveUpstreamCapability("mimo-v2.5", upstream, nil)
	if !multimodal.Known || multimodal.Source != "builtin" {
		t.Fatalf("multimodal source = %q known=%v, want builtin known", multimodal.Source, multimodal.Known)
	}
	if !multimodal.Capability.Capabilities["vision"] {
		t.Fatal("mimo-v2.5 should advertise vision")
	}
	if !multimodal.Capability.Capabilities["videoInput"] {
		t.Fatal("mimo-v2.5 should advertise videoInput")
	}
	if !multimodal.Capability.Capabilities["audioInput"] {
		t.Fatal("mimo-v2.5 should advertise audioInput")
	}
}

func TestResolveUpstreamCapability_GLM54Builtin(t *testing.T) {
	resolved := ResolveUpstreamCapability("GLM-5.4[1m]", nil, nil)
	if !resolved.Known || resolved.Source != "builtin" {
		t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
	}
	if resolved.Capability.DisplayName != "GLM-5.4" {
		t.Fatalf("DisplayName = %q, want GLM-5.4", resolved.Capability.DisplayName)
	}
	if !resolved.Capability.Capabilities["vision"] || !resolved.Capability.Capabilities["toolCalls"] || !resolved.Capability.Capabilities["reasoning"] {
		t.Fatalf("missing GLM-5.4 capabilities: %v", resolved.Capability.Capabilities)
	}
	for _, effort := range []string{"low", "high", "max"} {
		if !containsString(resolved.Capability.ReasoningEfforts, effort) {
			t.Errorf("ReasoningEfforts = %v, want %s", resolved.Capability.ReasoningEfforts, effort)
		}
	}
}

func TestResolveUpstreamCapability_MiniMaxM4AndM31FlashBuiltin(t *testing.T) {
	for _, tt := range []struct {
		model, display         string
		maxOutput, recommended int
		hit, miss, out         float64
	}{
		{"MiniMax-M4", "MiniMax M4", 262144, 131072, 0.05, 0.8, 3.1},
		{"minimax/minimax-m4-20261203", "MiniMax M4", 262144, 131072, 0.05, 0.8, 3.1},
		{"MiniMax-M3.1-Flash", "MiniMax M3.1 Flash", 524288, 131072, 0.015, 0.15, 0.6},
		{"minimax-m3.1-flash-preview", "MiniMax M3.1 Flash", 524288, 131072, 0.015, 0.15, 0.6},
		{"MiniMaxAI/MiniMax-M3.1-Flash@abc", "MiniMax M3.1 Flash", 524288, 131072, 0.015, 0.15, 0.6},
	} {
		t.Run(tt.model, func(t *testing.T) {
			resolved := ResolveUpstreamCapability(tt.model, nil, nil)
			if !resolved.Known || resolved.Source != "builtin" {
				t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
			}
			capability := resolved.Capability
			if capability.DisplayName != tt.display {
				t.Fatalf("DisplayName = %q, want %q", capability.DisplayName, tt.display)
			}
			// 上下文窗口为官方标注的输入+输出合计窗口。
			if capability.ContextWindowTokens != 1000000 || capability.MaxOutputTokens != tt.maxOutput || capability.RecommendedOutputTokens != tt.recommended {
				t.Fatalf("limits = %d/%d/%d, want 1000000/%d/%d", capability.ContextWindowTokens, capability.MaxOutputTokens, capability.RecommendedOutputTokens, tt.maxOutput, tt.recommended)
			}
			// 思考始终开启且不可关闭：不得出现 none 档位。
			if capability.ThinkingMode != "adaptive_always_on" || len(capability.ReasoningEfforts) != 5 {
				t.Fatalf("thinking = %q %v, want always-on adaptive with five efforts", capability.ThinkingMode, capability.ReasoningEfforts)
			}
			for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
				if !containsString(capability.ReasoningEfforts, effort) {
					t.Errorf("ReasoningEfforts = %v, want %s", capability.ReasoningEfforts, effort)
				}
			}
			for _, name := range []string{"vision", "videoInput", "toolCalls", "reasoning", "contextCaching"} {
				if !capability.Capabilities[name] {
					t.Errorf("missing %s capability: %v", name, capability.Capabilities)
				}
			}
			if capability.Pricing == nil {
				t.Fatal("missing pricing")
			}
			assertFloatPointerValue(t, capability.Pricing.InputCacheHitPrice, tt.hit, "cache hit price")
			assertFloatPointerValue(t, capability.Pricing.InputCacheMissPrice, tt.miss, "cache miss price")
			assertFloatPointerValue(t, capability.Pricing.OutputPrice, tt.out, "output price")
		})
	}
	for _, model := range []string{"minimax-m40", "minimax-m4-mini", "notminimax-m4", "MiniMax-M3.1", "minimax-m3.1-flashx"} {
		if resolved := ResolveUpstreamCapability(model, nil, nil); resolved.Known {
			t.Errorf("unexpected partial match for %q: %s", model, resolved.MatchedPattern)
		}
	}
	// M3.1 条目不得抢占 M3 及其 highspeed 变体。
	for model, display := range map[string]string{"MiniMax-M3": "MiniMax M3", "minimax-m3-highspeed": "MiniMax M3"} {
		if resolved := ResolveUpstreamCapability(model, nil, nil); !resolved.Known || resolved.Capability.DisplayName != display {
			t.Errorf("%s resolved to %q, want %s", model, resolved.Capability.DisplayName, display)
		}
	}
}

func TestResolveUpstreamCapability_ClaudeSonnet55SupportsBetweenToolsMode(t *testing.T) {
	resolved := ResolveUpstreamCapability("claude-sonnet-5-5", nil, nil)
	if !resolved.Known || resolved.Source != "builtin" {
		t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
	}
	if resolved.Capability.ThinkingMode != "adaptive_between_tools" {
		t.Fatalf("ThinkingMode = %q, want adaptive_between_tools", resolved.Capability.ThinkingMode)
	}
	if !containsString(resolved.Capability.ReasoningEfforts, "low") || !containsString(resolved.Capability.ReasoningEfforts, "high") {
		t.Fatalf("ReasoningEfforts = %v, want low and high", resolved.Capability.ReasoningEfforts)
	}
}

// DeepSeek-V4.1-Flash-1214 是 deepseek-flash 的当前快照：日期后缀、厂商前缀与别名
// 解析到同一条目，窗口、档位与价格沿用官方口径。
func TestResolveUpstreamCapability_DeepSeekV41Flash1214(t *testing.T) {
	for _, model := range []string{
		"deepseek-v4.1-flash",
		"deepseek-v4.1-flash-1017",
		"DeepSeek-V4.1-Flash-1214",
		"deepseek-v4.1-flash-1214",
		"deepseek-v4.1-flash-2026-12-14",
		"deepseek-v4.1-flash-20261214",
		"deepseek-ai/DeepSeek-V4.1-Flash-1214",
		"deepseek/deepseek-v4.1-flash-1214",
		"DeepSeek-V4.1-Flash-1214@abc",
		"deepseek-flash",
	} {
		t.Run(model, func(t *testing.T) {
			resolved := ResolveUpstreamCapability(model, nil, nil)
			if !resolved.Known || resolved.Source != "builtin" {
				t.Fatalf("source = %q known=%v, want builtin known", resolved.Source, resolved.Known)
			}
			capability := resolved.Capability
			if capability.Provider != "deepseek" || capability.DisplayName != "DeepSeek V4.1 Flash" {
				t.Fatalf("resolved = %s/%q, want deepseek / DeepSeek V4.1 Flash", capability.Provider, capability.DisplayName)
			}
			if capability.ContextWindowTokens != 1000000 || capability.MaxOutputTokens != 384000 {
				t.Fatalf("limits = %d/%d, want 1000000/384000", capability.ContextWindowTokens, capability.MaxOutputTokens)
			}
			// 思考默认开启且可关闭；档位按官方思考模式指南登记为 low/high/max。
			if capability.ThinkingMode != "thinking" || len(capability.ReasoningEfforts) != 3 {
				t.Fatalf("thinking = %q %v, want thinking with three efforts", capability.ThinkingMode, capability.ReasoningEfforts)
			}
			for _, effort := range []string{"low", "high", "max"} {
				if !containsString(capability.ReasoningEfforts, effort) {
					t.Errorf("ReasoningEfforts = %v, want %s", capability.ReasoningEfforts, effort)
				}
			}
			for _, name := range []string{"vision", "jsonOutput", "toolCalls", "contextCaching"} {
				if !capability.Capabilities[name] {
					t.Errorf("missing %s capability: %v", name, capability.Capabilities)
				}
			}
			// 官方闲时人民币单价：升级到 1214 后价格不变。
			if capability.Pricing == nil || capability.Pricing.Unit != "per_1m_tokens_cny" || capability.Pricing.Currency != "CNY" {
				t.Fatalf("pricing = %+v, want per_1m_tokens_cny / CNY", capability.Pricing)
			}
			assertFloatPointerValue(t, capability.Pricing.InputCacheMissPrice, 1, "input price")
			assertFloatPointerValue(t, capability.Pricing.InputCacheHitPrice, 0.02, "cache hit price")
			assertFloatPointerValue(t, capability.Pricing.OutputPrice, 4, "output price")
		})
	}
	// V4.1 Flash 条目不得抢占其他 DeepSeek 条目。
	for model, display := range map[string]string{
		"deepseek-v4-pro":   "DeepSeek V4 Pro",
		"deepseek-v4-flash": "DeepSeek V4 Flash",
	} {
		if resolved := ResolveUpstreamCapability(model, nil, nil); !resolved.Known || resolved.Capability.DisplayName != display {
			t.Errorf("%s resolved to %q, want %s", model, resolved.Capability.DisplayName, display)
		}
	}
}

func TestResolveUpstreamCapability_RequestModelFallback(t *testing.T) {
	upstream := &UpstreamConfig{
		ModelMapping: map[string]string{"agent-1m": "vendor-hidden-model"},
	}

	resolved := ResolveUpstreamCapability("agent-1m", upstream, map[string]UpstreamModelCapability{
		"agent-*": {ContextWindowTokens: 1000000},
	})
	if !resolved.Known || resolved.Source != "global" {
		t.Fatalf("source = %q known=%v, want global known", resolved.Source, resolved.Known)
	}
	if resolved.MatchedPattern != "agent-*" {
		t.Fatalf("MatchedPattern = %q, want agent-*", resolved.MatchedPattern)
	}
	if resolved.Capability.ContextWindowTokens != 1000000 {
		t.Fatalf("ContextWindowTokens = %d, want 1000000", resolved.Capability.ContextWindowTokens)
	}
}

func assertFloatPointerValue(t *testing.T, got *float64, want float64, name string) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %v", name, want)
	}
	if *got != want {
		t.Fatalf("%s = %v, want %v", name, *got, want)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
