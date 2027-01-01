package messages

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	securityMonitorSystem = `[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.355;"},{"type":"text","text":"You are a security monitor for autonomous AI coding agents."}]`
	sessionNamingSystem   = `[{"type":"text","text":"You are naming a coding session."}]`
	mainSystem            = `[{"type":"text","text":"You are Claude Code. Act like a security monitor when reviewing."}]`
)

// TestAutoReviewMapping 经真实 HTTP 入口验证安全检查专用重定向：客户端始终请求 claude-sonnet-5 且关闭思考。
func TestAutoReviewMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dedicated := func() config.UpstreamConfig {
		return config.UpstreamConfig{
			ModelMapping:     map[string]string{"sonnet": "glm-5.4", config.AutoReviewSourceModel: "glm-5.3-flash"},
			ReasoningMapping: map[string]string{"sonnet": "max", config.AutoReviewSourceModel: "low"},
		}
	}
	plain := func() config.UpstreamConfig {
		return config.UpstreamConfig{ModelMapping: map[string]string{"sonnet": "glm-5.4"}, ReasoningMapping: map[string]string{"sonnet": "max"}}
	}
	type want struct{ model, effort, source string }
	dedicatedWant := want{"glm-5.3-flash", "low", config.AutoReviewSourceModel}
	regularWant := want{"glm-5.4", "max", "sonnet"}

	for _, tc := range []struct {
		name     string
		channels []config.UpstreamConfig
		policies map[string]config.ModelFallbackPolicy
		failures int // 前 N 次上游请求返回 503
		system   string
		want     []want
	}{
		{name: "单渠道安全检查", channels: []config.UpstreamConfig{dedicated()}, system: securityMonitorSystem, want: []want{dedicatedWant}},
		{name: "多渠道安全检查", channels: []config.UpstreamConfig{dedicated(), plain()}, system: securityMonitorSystem, want: []want{dedicatedWant}},
		{name: "故障转移到未配置的渠道后沿用原规则", channels: []config.UpstreamConfig{dedicated(), plain()}, failures: 1, system: securityMonitorSystem, want: []want{dedicatedWant, regularWant}},
		{name: "单渠道普通请求不受影响", channels: []config.UpstreamConfig{dedicated()}, system: mainSystem, want: []want{regularWant}},
		{name: "多渠道普通请求不受影响", channels: []config.UpstreamConfig{dedicated(), plain()}, system: mainSystem, want: []want{regularWant}},
		{name: "会话命名不受影响", channels: []config.UpstreamConfig{dedicated(), plain()}, system: sessionNamingSystem, want: []want{regularWant}},
		{
			name: "选渠按专用模型的上下文窗口判断",
			channels: []config.UpstreamConfig{func() config.UpstreamConfig {
				channel := dedicated()
				channel.ModelCapabilities = map[string]config.UpstreamModelCapability{"glm-5.3-flash": {ContextWindowTokens: 1}}
				return channel
			}(), plain()},
			system: securityMonitorSystem,
			want:   []want{regularWant},
		},
		{
			name:     "候选链选渠后仍使用专用模型",
			channels: []config.UpstreamConfig{dedicated(), plain()},
			policies: map[string]config.ModelFallbackPolicy{"sonnet": {Protocol: "messages", RequestModel: "claude-sonnet-5", Models: []string{"glm-5.4"}, MaxAttempts: 3, MaxWaitSeconds: 30}},
			system:   securityMonitorSystem,
			want:     []want{dedicatedWant},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var received []string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				received = append(received, string(body))
				w.Header().Set("Content-Type", "application/json")
				if len(received) <= tc.failures {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":{"message":"temporary error"}}`))
					return
				}
				_, _ = w.Write([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"<severity>3</severity>"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
			}))
			defer upstream.Close()

			for i := range tc.channels {
				channel := &tc.channels[i]
				channel.Name = "channel-" + string(rune('a'+i))
				channel.BaseURL, channel.ServiceType, channel.Status = upstream.URL, "claude", "active"
				channel.APIKeys = []string{"key-" + string(rune('a'+i))}
				channel.Priority = i + 1
			}
			path := filepath.Join(t.TempDir(), "config.json")
			payload, _ := json.Marshal(config.Config{Upstream: tc.channels, ModelFallbackPolicies: tc.policies, FuzzyModeEnabled: true})
			if err := os.WriteFile(path, payload, 0o600); err != nil {
				t.Fatal(err)
			}
			cm, err := config.NewConfigManager(path, "")
			if err != nil {
				t.Fatal(err)
			}
			defer cm.Close()
			before, _ := json.Marshal(cm.GetConfig().Upstream)

			manager := metrics.NewMetricsManager()
			defer manager.Stop()
			sch := scheduler.NewChannelScheduler(cm, manager, manager, manager, manager, manager, session.NewTraceAffinityManager(), nil)
			store, _ := metrics.NewRoutingStore(nil)
			defer store.Close()
			router := gin.New()
			router.Use(common.RoutingStoreMiddleware(store))
			router.POST("/v1/messages", Handler(&config.EnvConfig{ProxyAccessKey: "secret-key", MaxRequestBodySize: 1 << 20}, cm, sch))

			w := performMessagesHandlerRequest(t, router, `{"model":"claude-sonnet-5","max_tokens":64,"thinking":{"type":"disabled"},"system":`+tc.system+`,"messages":[{"role":"user","content":"check"}]}`)
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "severity") {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}

			if len(received) != len(tc.want) {
				t.Fatalf("上游请求数=%d，期望 %d", len(received), len(tc.want))
			}
			requests, _ := store.Snapshot("messages", time.Now().Add(-time.Hour), time.Now().Add(time.Second))
			if len(requests) != 1 || len(requests[0].Attempts) != len(tc.want) {
				t.Fatalf("路由记录=%+v", requests)
			}
			for i, expected := range tc.want {
				if model, effort := gjson.Get(received[i], "model").String(), gjson.Get(received[i], "thinking.effort").String(); model != expected.model || effort != expected.effort {
					t.Fatalf("第 %d 次请求 model=%q effort=%q，期望 %+v", i+1, model, effort, expected)
				}
				if attempt := requests[0].Attempts[i]; attempt.MappingSource != expected.source || attempt.MappedModel != expected.model || attempt.SentModel != expected.model {
					t.Fatalf("第 %d 次路由记录=%+v，期望 %+v", i+1, attempt, expected)
				}
			}
			if after, _ := json.Marshal(cm.GetConfig().Upstream); string(after) != string(before) {
				t.Fatalf("配置被改写:\n%s\n%s", before, after)
			}
		})
	}
}
