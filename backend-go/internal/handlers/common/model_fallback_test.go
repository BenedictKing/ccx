package common_test

import (
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/scheduler"
)

func TestExplicitFallbackExhaustsPrimaryBeforeBackup(t *testing.T) {
	for _, handled := range []bool{false, true} {
		t.Run(map[bool]string{false: "retries", true: "already_committed"}[handled], func(t *testing.T) {
			cfg := config.Config{ModelFallbackPolicies: map[string]config.ModelFallbackPolicy{"chat:gpt": {Protocol: "chat", RequestModel: "gpt", Models: []string{"primary", "backup"}, MaxAttempts: 6, MaxWaitSeconds: 90}}}
			for _, ch := range []struct{ name, model string }{{"backup-first", "backup"}, {"primary-a", "primary"}, {"primary-b", "primary"}} {
				cfg.ChatUpstream = append(cfg.ChatUpstream, config.UpstreamConfig{Name: ch.name, BaseURL: "https://" + ch.name + ".example", APIKeys: []string{ch.name}, Status: "active", SupportedModels: []string{ch.model}})
			}
			env := newAffinityTestEnv(t, cfg)
			defer env.cleanup()
			c := newTestGinContext(httptest.NewRecorder())
			var attempts []string
			common.HandleMultiChannelFailover(c, config.NewEnvConfig(), env.scheduler, scheduler.ChannelKindChat, "Chat", "", "gpt-client", "", func(selection *scheduler.SelectionResult) common.MultiChannelAttemptResult {
				target := config.RedirectModel("gpt-client", selection.Upstream)
				attempts = append(attempts, selection.Upstream.Name+":"+target)
				return common.MultiChannelAttemptResult{Handled: handled || target == "backup", Attempted: true}
			}, nil, nil)
			want := []string{"primary-a:primary", "primary-b:primary", "backup-first:backup"}
			if handled {
				want = want[:1]
			}
			if !reflect.DeepEqual(attempts, want) {
				t.Fatalf("实际顺序 %v，期望 %v", attempts, want)
			}
		})
	}
}

// 回归：主对话加密续轮（encrypted_content / previous_response_id）曾只在子代理策略下关闭模型候选链，
// 失败后会换到回退模型，而密文只能由原上游解密。来源保护对主对话同样生效。
func TestResponsesEncryptedContinuationDisablesModelFallbackChain(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "主对话带加密内容只尝试原模型",
			body: `{"model":"client","input":[{"type":"reasoning","encrypted_content":"cipher","summary":[]},{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`,
			want: []string{"origin-a:client", "origin-b:client"},
		},
		{
			name: "主对话带 previous_response_id 只尝试原模型",
			body: `{"model":"client","previous_response_id":"resp_1","input":"hi"}`,
			want: []string{"origin-a:client", "origin-b:client"},
		},
		{
			name: "无续轮字段的普通请求仍按候选链执行",
			body: `{"model":"client","input":"hi"}`,
			want: []string{"origin-a:primary", "origin-b:primary", "backup:backup"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{
				ResponsesUpstream: []config.UpstreamConfig{
					{Name: "origin-a", BaseURL: "https://origin-a.example", APIKeys: []string{"a"}, Status: "active", SupportedModels: []string{"client", "primary"}},
					{Name: "origin-b", BaseURL: "https://origin-b.example", APIKeys: []string{"b"}, Status: "active", SupportedModels: []string{"client", "primary"}},
					{Name: "backup", BaseURL: "https://backup.example", APIKeys: []string{"c"}, Status: "active", SupportedModels: []string{"backup"}},
				},
				ModelFallbackPolicies: map[string]config.ModelFallbackPolicy{"responses:client": {Protocol: "responses", RequestModel: "client", Models: []string{"primary", "backup"}, MaxAttempts: 6, MaxWaitSeconds: 90}},
			}
			env := newAffinityTestEnv(t, cfg)
			defer env.cleanup()
			c := newTestGinContext(httptest.NewRecorder())
			c.Set("requestBodyBytes", []byte(tc.body))
			var attempts []string
			common.HandleMultiChannelFailover(c, config.NewEnvConfig(), env.scheduler, scheduler.ChannelKindResponses, "Responses", "", "client", "", func(selection *scheduler.SelectionResult) common.MultiChannelAttemptResult {
				attempts = append(attempts, selection.Upstream.Name+":"+config.RedirectModel("client", selection.Upstream))
				return common.MultiChannelAttemptResult{Attempted: true}
			}, nil, nil)
			if !reflect.DeepEqual(attempts, tc.want) {
				t.Fatalf("实际尝试 %v，期望 %v", attempts, tc.want)
			}
		})
	}
}
