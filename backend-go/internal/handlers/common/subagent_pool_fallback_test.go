package common

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/BenedictKing/ccx/internal/warmup"
	"github.com/gin-gonic/gin"
)

// 子代理池耗尽后按普通请求退回普通池：跳过已失败渠道；显式 X-Channel 不退回。
func TestSubagentPoolFallsBackToRegularPool(t *testing.T) {
	cases := []struct {
		name         string
		poolStatus   string
		poolFails    bool
		pinChannel   string
		maxAttempts  int
		wantCode     int
		wantSent     []string
		wantFallback bool
	}{
		{name: "子代理渠道暂停时改用普通渠道", poolStatus: "suspended", wantCode: 200, wantSent: []string{"regular:regular-client"}, wantFallback: true},
		{name: "子代理渠道失败后改用普通渠道且不重试失败渠道", poolStatus: "active", poolFails: true, wantCode: 200, wantSent: []string{"pool:pool-client", "regular:regular-client"}, wantFallback: true},
		{name: "子代理渠道可用时不退回", poolStatus: "active", wantCode: 200, wantSent: []string{"pool:pool-client"}},
		{name: "显式指定渠道不退回普通池", poolStatus: "suspended", pinChannel: "pool", wantCode: 503},
		{name: "双池共用一次出站预算", poolStatus: "active", poolFails: true, maxAttempts: 1, wantCode: 500, wantSent: []string{"pool:client"}, wantFallback: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sent := make(chan string, 4)
			newUpstream := func(name string, fail bool) *httptest.Server {
				return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var body map[string]any
					_ = json.NewDecoder(r.Body).Decode(&body)
					model, _ := body["model"].(string)
					sent <- name + ":" + model
					w.Header().Set("Content-Type", "application/json")
					if fail {
						w.WriteHeader(http.StatusInternalServerError)
						_, _ = w.Write([]byte(`{"error":{"message":"retry"}}`))
						return
					}
					_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
				}))
			}
			pool := newUpstream("pool", tc.poolFails)
			defer pool.Close()
			regular := newUpstream("regular", false)
			defer regular.Close()

			cfg := config.Config{
				ChatUpstream: []config.UpstreamConfig{
					{Name: "pool", ChannelUID: "uid-pool", ServiceType: "openai", BaseURL: pool.URL, APIKeys: []string{"p"}, Status: tc.poolStatus, Priority: 1, ModelMapping: map[string]string{"client": "pool-client"}},
					{Name: "regular", ChannelUID: "uid-regular", ServiceType: "openai", BaseURL: regular.URL, APIKeys: []string{"r"}, Status: "active", Priority: 2, ModelMapping: map[string]string{"client": "regular-client"}},
				},
				SubagentRouting: map[string]config.SubagentRoutingPolicy{"chat": {Channels: []config.SubagentRoutingChannel{
					{ChannelUID: "uid-pool", Enabled: true},
					{ChannelUID: "uid-regular", Enabled: false},
				}}},
			}
			if tc.maxAttempts > 0 {
				cfg.ModelFallbackPolicies = map[string]config.ModelFallbackPolicy{"chat:client": {
					Protocol: "chat", RequestModel: "client", Models: []string{"client"}, MaxAttempts: tc.maxAttempts, MaxWaitSeconds: 10,
				}}
				for i := range cfg.ChatUpstream {
					cfg.ChatUpstream[i].ModelMapping = nil
				}
			}
			data, _ := json.Marshal(cfg)
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			cm, err := config.NewConfigManager(path, "")
			if err != nil {
				t.Fatal(err)
			}
			defer cm.Close()
			manager := metrics.NewMetricsManager()
			defer manager.Stop()
			sch := scheduler.NewChannelScheduler(cm, manager, manager, manager, manager, manager, session.NewTraceAffinityManager(), warmup.NewURLManager(time.Minute, 3))

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			body := []byte(`{"model":"client","messages":[{"role":"user","content":"hello"}]}`)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
			if tc.pinChannel != "" {
				c.Request.Header.Set("X-Channel", tc.pinChannel)
			}
			SetRequestLogContextWithAgent(c, "user", 1, &types.AgentContext{AgentRole: "subagent", Confidence: "exact"})
			env := config.NewEnvConfig()

			HandleMultiChannelFailover(c, env, sch, scheduler.ChannelKindChat, "Chat", "user", "client", "subagent", func(selection *scheduler.SelectionResult) MultiChannelAttemptResult {
				handled, key, index, failover, usage, lastErr := TryUpstreamWithAllKeys(c, env, cm, sch, scheduler.ChannelKindChat, "Chat", manager, selection.Upstream, []warmup.URLLatencyResult{{URL: selection.Upstream.BaseURL}}, body, nil, false,
					func(up *config.UpstreamConfig, failed map[string]bool) (string, error) {
						return cm.GetNextChatAPIKey(up, failed)
					},
					func(c *gin.Context, up *config.UpstreamConfig, key string) (*http.Request, error) {
						payload, _ := json.Marshal(map[string]string{"model": config.RedirectModel("client", up)})
						return http.NewRequestWithContext(c.Request.Context(), http.MethodPost, up.BaseURL, bytes.NewReader(payload))
					}, nil, nil, nil,
					func(c *gin.Context, resp *http.Response, up *config.UpstreamConfig, key string, actual []byte) (*types.Usage, error) {
						defer resp.Body.Close()
						payload, err := io.ReadAll(resp.Body)
						if err == nil {
							c.Data(200, "application/json", payload)
						}
						return nil, err
					}, "client", "", selection.ChannelIndex, sch.GetChannelLogStore(scheduler.ChannelKindChat))
				return MultiChannelAttemptResult{Handled: handled, Attempted: true, SuccessKey: key, SuccessBaseURLIdx: index, FailoverError: failover, Usage: usage, LastError: lastErr}
			}, nil, nil)

			if recorder.Code != tc.wantCode {
				t.Fatalf("status=%d, want %d, body=%s", recorder.Code, tc.wantCode, recorder.Body.String())
			}
			close(sent)
			var got []string
			for item := range sent {
				got = append(got, item)
			}
			if len(got) != len(tc.wantSent) {
				t.Fatalf("上游请求=%v, want %v", got, tc.wantSent)
			}
			for i := range got {
				if got[i] != tc.wantSent[i] {
					t.Fatalf("上游请求=%v, want %v", got, tc.wantSent)
				}
			}
			if c.GetBool(SubagentPoolFallbackKey) != tc.wantFallback {
				t.Fatalf("fallback 标记=%v, want %v", c.GetBool(SubagentPoolFallbackKey), tc.wantFallback)
			}
			if tc.wantFallback && c.GetBool("ccxSubagentRoutingApplied") {
				t.Fatal("退回普通池后渠道日志仍标记子代理策略")
			}
		})
	}
}
