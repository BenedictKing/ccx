package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/chat"
	"github.com/BenedictKing/ccx/internal/handlers/gemini"
	"github.com/BenedictKing/ccx/internal/handlers/images"
	"github.com/BenedictKing/ccx/internal/handlers/messages"
	"github.com/BenedictKing/ccx/internal/handlers/responses"
	"github.com/BenedictKing/ccx/internal/handlers/vectors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestChannelAddPublishesAfterSave(t *testing.T) {
	for _, tc := range []struct {
		protocol, serviceType, field string
		value                        any
		get, add                     func(*config.ConfigManager) gin.HandlerFunc
		textProtocol                 bool
	}{
		{"messages", "claude", "passbackThinkingBlocks", true, messages.GetUpstreams, messages.AddUpstream, true},
		{"responses", "responses", "responsesReasoningFold", true, responses.GetUpstreams, responses.AddUpstream, true},
		{"chat", "openai", "normalizeNonstandardChatRoles", true, chat.GetUpstreams, chat.AddUpstream, true},
		{"gemini", "gemini", "injectDummyThoughtSignature", true, gemini.GetUpstreams, gemini.AddUpstream, true},
		{"images", "openai", "convertImageUrlToB64Json", true, images.GetUpstreams, images.AddUpstream, false},
		{"vectors", "openai", "embeddingCapabilities", map[string]any{"embed": map[string]any{"dimensions": float64(384)}}, vectors.GetUpstreams, vectors.AddUpstream, false},
	} {
		for _, mode := range []string{"success", "retry"} {
			t.Run(tc.protocol+"/"+mode, func(t *testing.T) {
				listKey := tc.protocol + "Upstream"
				if tc.protocol == "messages" {
					listKey = "upstream"
				}
				initial := map[string]any{listKey: []config.UpstreamConfig{
					{Name: "first", ChannelUID: "uid-a", APIKeys: []string{"old-a"}},
					{Name: "second", ChannelUID: "uid-b", APIKeys: []string{"old-b"}},
				}}
				activePolicy := mode == "retry" && tc.textProtocol
				if activePolicy {
					initial["subagentRouting"] = map[string]config.SubagentRoutingPolicy{tc.protocol: {
						Model: "sub-model", Channels: []config.SubagentRoutingChannel{
							{ChannelUID: "uid-b", Enabled: true}, {ChannelUID: "uid-a", Enabled: false},
						},
					}}
				}
				dir := t.TempDir()
				path := filepath.Join(dir, "config.json")
				data, err := json.Marshal(initial)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				cm, err := config.NewConfigManager(path, "")
				if err != nil {
					t.Fatal(err)
				}
				// 只观察新增处理器的发布行为，避免测试移动目录触发外部配置重载。
				cm.CloseWatcher()
				route := "/api/" + tc.protocol + "/channels"
				router := gin.New()
				router.GET(route, tc.get(cm))
				router.POST(route, tc.add(cm))
				body, err := json.Marshal(map[string]any{
					"channelUid": "client-supplied", "name": "added", "baseUrl": "https://relay.test",
					"apiKeys": []string{"new-key", "new-key"}, tc.field: tc.value,
				})
				if err != nil {
					t.Fatal(err)
				}
				post := func() *httptest.ResponseRecorder {
					w := httptest.NewRecorder()
					req := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
					router.ServeHTTP(w, req)
					return w
				}
				list := func() []map[string]any {
					t.Helper()
					w := httptest.NewRecorder()
					router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, route, nil))
					var result struct{ Channels []map[string]any }
					if err := json.Unmarshal(w.Body.Bytes(), &result); w.Code != http.StatusOK || err != nil {
						t.Fatalf("GET status=%d, decode error=%v", w.Code, err)
					}
					return result.Channels
				}
				before := cm.GetConfig()
				if mode == "retry" {
					visible := list()
					held := filepath.Join(t.TempDir(), "held")
					if err := os.Rename(dir, held); err != nil {
						t.Fatal(err)
					}
					w := post()
					if err := os.Rename(held, dir); err != nil {
						t.Fatal(err)
					}
					if w.Code != http.StatusInternalServerError {
						t.Fatalf("write failure: status=%d body=%s", w.Code, w.Body)
					}
					if !reflect.DeepEqual(list(), visible) {
						t.Error("failed POST changed the visible channel list")
					}
					if !reflect.DeepEqual(cm.GetConfig().SubagentRouting, before.SubagentRouting) {
						t.Error("failed POST published a subagent member")
					}
				}
				if w := post(); w.Code != http.StatusOK {
					t.Fatalf("POST with writable directory: status=%d body=%s", w.Code, w.Body)
				}
				published := cm.GetConfig()
				channels := config.UpstreamsForProtocol(published, tc.protocol)
				if len(channels) != 3 || !reflect.DeepEqual(channels[1:], config.UpstreamsForProtocol(before, tc.protocol)) {
					t.Fatal("expected one new channel followed by the original channels in order")
				}
				added := channels[0]
				if _, err := uuid.Parse(added.ChannelUID); err != nil || added.ChannelUID == "client-supplied" {
					t.Fatalf("expected a server-assigned UID, got %q", added.ChannelUID)
				}
				if added.Name != "added" || added.ServiceType != tc.serviceType || added.Status != "active" || !slices.Equal(added.APIKeys, []string{"new-key"}) {
					t.Fatalf("unexpected saved channel defaults: %+v", added)
				}
				visible := list()
				if len(visible) != 3 || visible[0]["channelUid"] != added.ChannelUID || !reflect.DeepEqual(visible[0][tc.field], tc.value) {
					t.Fatalf("GET must expose the saved UID and %s", tc.field)
				}
				wantRouting := before.SubagentRouting
				if activePolicy {
					policy := wantRouting[tc.protocol]
					policy.Channels = append(policy.Channels, config.SubagentRoutingChannel{ChannelUID: added.ChannelUID, Enabled: true})
					wantRouting[tc.protocol] = policy
				}
				if !reflect.DeepEqual(published.SubagentRouting, wantRouting) {
					t.Fatalf("unexpected subagent policy: %+v", published.SubagentRouting)
				}
				data, err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var saved config.Config
				if err := json.Unmarshal(data, &saved); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(config.UpstreamsForProtocol(saved, tc.protocol), channels) || !reflect.DeepEqual(saved.SubagentRouting, wantRouting) {
					t.Fatal("persisted channels or subagent members differ from published state")
				}
			})
		}
	}
}
