package channelpreset

import "testing"

func TestTieredRolePresets(t *testing.T) {
	tests := []struct {
		name          string
		provider      string
		strong        string
		flash         string
		secondEffort  string
		thirdEffort   string // 空值表示默认 high
		lightEffort   string
		testMessages  bool
		testReasoning bool
	}{
		{name: "deepseek", provider: ProviderDeepSeek, strong: "deepseek-flash", flash: "deepseek-flash", secondEffort: "high", lightEffort: "high", testMessages: true, testReasoning: true},
		{name: "mimo", provider: ProviderMiMo, strong: "mimo-v2.6-pro", flash: "mimo-v2.6-flash", secondEffort: "high", lightEffort: "medium", testMessages: true, testReasoning: true},
		{name: "glm", provider: ProviderGLM, strong: "glm-5.4", flash: "glm-5.3-flash", secondEffort: "high", thirdEffort: "max", lightEffort: "high", testMessages: true, testReasoning: true},
		{name: "minimax", provider: ProviderMiniMax, strong: "MiniMax-M4", flash: "MiniMax-M3.1-Flash", secondEffort: "xhigh", lightEffort: "medium", testMessages: true, testReasoning: true},
		{name: "sensenova", provider: ProviderSenseNova, strong: "glm-5.2", flash: "deepseek-v4-flash", testMessages: true},
		{name: "dashscope", provider: ProviderDashScope, strong: "MiniMax/MiniMax-M4", flash: "MiniMax/MiniMax-M3.1-Flash", secondEffort: "xhigh", lightEffort: "medium", testMessages: true, testReasoning: true},
		{name: "opencode zen", provider: ProviderOpenCodeZen, strong: "glm-5.2", flash: "deepseek-v4-flash", secondEffort: "high", lightEffort: "high", testMessages: true, testReasoning: true},
		{name: "opencode go", provider: ProviderOpenCodeGo, strong: "glm-5.2", flash: "deepseek-v4-flash", secondEffort: "high", lightEffort: "high", testMessages: true, testReasoning: true},
		{name: "modelscope", provider: ProviderModelScope, strong: "deepseek-ai/DeepSeek-V4.1-Flash-1017", flash: "deepseek-ai/DeepSeek-V4.1-Flash-1017", secondEffort: "high", lightEffort: "high", testMessages: true, testReasoning: true},
		{name: "volc ark", provider: ProviderVolcArk, strong: "glm-5.2", flash: "deepseek-v4-flash", secondEffort: "high", lightEffort: "high", testMessages: true, testReasoning: true},
		{name: "qianfan", provider: ProviderQianfan, strong: "qianfan-code-latest", flash: "qianfan-code-latest", testMessages: true},
		{name: "xfyun", provider: ProviderXFyun, strong: "astron-code-latest", flash: "astron-code-latest", testMessages: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			targets := []string{TargetResponses}
			if tt.testMessages {
				targets = append(targets, TargetMessages)
			}
			for _, target := range targets {
				t.Run(target, func(t *testing.T) {
					payload, err := BuildPayload(CreateChannelRequest{Provider: tt.provider, Target: target, APIKey: "sk-test"})
					if err != nil {
						t.Fatal(err)
					}
					strongSources := []string{"astra", "sol"}
					flashSources := []string{"codex-auto-review", "terra", "luna"}
					thirdEffort := tt.thirdEffort
					if thirdEffort == "" {
						thirdEffort = "high"
					}
					efforts := map[string]string{
						"astra": "max", "sol": tt.secondEffort,
						"codex-auto-review": thirdEffort, "terra": thirdEffort, "luna": tt.lightEffort,
					}
					if target == TargetMessages {
						strongSources = []string{"fable", "opus"}
						flashSources = []string{"sonnet", "haiku"}
						efforts = map[string]string{
							"fable": "max", "opus": tt.secondEffort, "sonnet": thirdEffort, "haiku": tt.lightEffort,
						}
					}
					for _, source := range strongSources {
						if got := payload.ModelMapping[source]; got != tt.strong {
							t.Errorf("ModelMapping[%q] = %q, want strong model %q", source, got, tt.strong)
						}
					}
					for _, source := range flashSources {
						if got := payload.ModelMapping[source]; got != tt.flash {
							t.Errorf("ModelMapping[%q] = %q, want flash model %q", source, got, tt.flash)
						}
					}
					if !tt.testReasoning {
						if len(payload.ReasoningMapping) != 0 {
							t.Errorf("ReasoningMapping = %#v, want no overrides", payload.ReasoningMapping)
						}
						return
					}
					for source, want := range efforts {
						if got := payload.ReasoningMapping[source]; got != want {
							t.Errorf("ReasoningMapping[%q] = %q, want %q", source, got, want)
						}
					}
				})
			}
		})
	}
}
