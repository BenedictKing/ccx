package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/chat"
	"github.com/BenedictKing/ccx/internal/handlers/gemini"
	"github.com/BenedictKing/ccx/internal/handlers/images"
	"github.com/BenedictKing/ccx/internal/handlers/messages"
	"github.com/BenedictKing/ccx/internal/handlers/responses"
	"github.com/BenedictKing/ccx/internal/handlers/vectors"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/gin-gonic/gin"
)

type channelDeleteFixture struct {
	cm     *config.ConfigManager
	sch    *scheduler.ChannelScheduler
	mm     *metrics.MetricsManager
	router *gin.Engine
	path   string
}

func newChannelDeleteFixture(t *testing.T) *channelDeleteFixture {
	t.Helper()
	channels := func(protocol string) []config.UpstreamConfig {
		var result []config.UpstreamConfig
		for _, suffix := range []string{"a", "b", "c"} {
			uid := protocol + "-" + suffix
			result = append(result, config.UpstreamConfig{ChannelUID: uid, Name: "same-name", BaseURL: "https://relay.test", APIKeys: []string{uid}})
		}
		return result
	}
	cfg := config.Config{
		Upstream: channels("messages"), ResponsesUpstream: channels("responses"), ChatUpstream: channels("chat"),
		GeminiUpstream: channels("gemini"), ImagesUpstream: channels("images"), VectorsUpstream: channels("vectors"),
	}
	cfg.SubagentRouting = make(map[string]config.SubagentRoutingPolicy)
	for _, protocol := range []string{"messages", "responses", "chat", "gemini"} {
		policy := config.SubagentRoutingPolicy{Model: "test-model"}
		for i, ch := range config.UpstreamsForProtocol(cfg, protocol) {
			policy.Channels = append(policy.Channels, config.SubagentRoutingChannel{ChannelUID: ch.ChannelUID, Enabled: i != 0})
		}
		cfg.SubagentRouting[protocol] = policy
	}
	path := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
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
	t.Cleanup(func() { _ = cm.Close() })
	mm := metrics.NewMetricsManager()
	t.Cleanup(mm.Stop)
	sch := scheduler.NewChannelScheduler(cm, mm, mm, mm, mm, mm, nil, nil, mm)
	t.Cleanup(sch.Stop)

	router := gin.New()
	api := router.Group("/api")
	api.DELETE("/messages/channels/:id", messages.DeleteUpstream(cm, sch))
	api.DELETE("/responses/channels/:id", responses.DeleteUpstream(cm, sch))
	api.DELETE("/chat/channels/:id", chat.DeleteUpstream(cm, sch))
	api.DELETE("/gemini/channels/:id", gemini.DeleteUpstream(cm, sch))
	api.DELETE("/images/channels/:id", images.DeleteUpstream(cm, sch))
	api.DELETE("/vectors/channels/:id", vectors.DeleteUpstream(cm, sch))
	return &channelDeleteFixture{cm: cm, sch: sch, mm: mm, router: router, path: path}
}

func (f *channelDeleteFixture) delete(protocol, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/"+protocol+"/channels/"+target, nil))
	return w
}

func TestDeleteChannelExpectedUID(t *testing.T) {
	f := newChannelDeleteFixture(t)
	for _, tc := range []struct {
		protocol string
		success  string
		notFound string
	}{
		{"messages", "上游已删除", "Upstream not found"},
		{"responses", "Responses upstream deleted successfully", "Upstream not found"},
		{"chat", "Chat upstream deleted successfully", "Upstream not found"},
		{"gemini", "Gemini upstream deleted successfully", "Upstream not found"},
		{"images", "Images upstream deleted successfully", "Upstream not found"},
		{"vectors", "Vectors upstream deleted successfully", "无效的 Vectors 上游索引: 2"},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			request := func(target string) *httptest.ResponseRecorder { return f.delete(tc.protocol, target) }
			assertResponse := func(w *httptest.ResponseRecorder, code int, message, removedUID string) {
				t.Helper()
				var body struct {
					Message string                 `json:"message"`
					Error   string                 `json:"error"`
					Removed *config.UpstreamConfig `json:"removed"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if w.Code != code || (code == 200 && body.Message != message) || (code != 200 && body.Error != message) {
					t.Fatalf("status %d, body %s; want %d %q", w.Code, w.Body, code, message)
				}
				if tc.protocol == "messages" && code == 200 {
					if body.Removed == nil || body.Removed.ChannelUID != removedUID {
						t.Fatalf("removed = %+v, want UID %s", body.Removed, removedUID)
					}
				} else if body.Removed != nil {
					t.Fatalf("unexpected removed field: %s", w.Body)
				}
			}
			before := config.UpstreamsForProtocol(f.cm.GetConfig(), tc.protocol)
			a, b, c := before[0].ChannelUID, before[1].ChannelUID, before[2].ChannelUID
			query := func(uid string) string { return "?expectedChannelUid=" + url.QueryEscape(uid) }
			kind := scheduler.ChannelKind(tc.protocol)
			service := scheduler.NormalizedMetricsServiceType(kind, before[2].ServiceType)
			baseURL := before[2].BaseURL
			logKey := metrics.GenerateMetricsIdentityKey(baseURL, c, service)
			logs := f.sch.GetChannelLogStore(kind)
			logs.Record(logKey, &metrics.ChannelLog{RequestID: c})
			f.mm.RecordSuccess(baseURL, c, service)

			// 旧客户端删除 A，B 和 C 同时左移；原索引 1 此时仍是合法索引。
			assertResponse(request("0"), 200, tc.success, a)
			saved, err := os.ReadFile(f.path)
			if err != nil {
				t.Fatal(err)
			}
			assertResponse(request("invalid"+query(b)), 400, "Invalid upstream ID", "")
			assertResponse(request("2"), 404, tc.notFound, "")
			for _, target := range []string{"1" + query(b), "0" + query(a), "2" + query(c), "0" + query(""), "0?expectedChannelUid=%zz"} {
				assertResponse(request(target), 409, config.ErrChannelUIDConflict.Error(), "")
			}
			after, err := os.ReadFile(f.path)
			if err != nil || !bytes.Equal(saved, after) {
				t.Fatalf("configuration changed on conflict, read error: %v", err)
			}

			// 两个客户端同时确认删除 B，只能有一个成功，接替其索引的 C 应完整保留。
			start := make(chan struct{})
			results := make(chan *httptest.ResponseRecorder, 2)
			for range 2 {
				go func() {
					<-start
					results <- request("0" + query(b))
				}()
			}
			close(start)
			first, second := <-results, <-results
			if first.Code != 200 {
				first, second = second, first
			}
			assertResponse(first, 200, tc.success, b)
			assertResponse(second, 409, config.ErrChannelUIDConflict.Error(), "")
			left := config.UpstreamsForProtocol(f.cm.GetConfig(), tc.protocol)
			if len(left) != 1 || left[0].ChannelUID != c {
				t.Fatalf("remaining channels = %+v, want only %q", left, c)
			}
			if got := f.mm.GetKeyMetrics(baseURL, c, service); got == nil || got.RequestCount != 1 {
				t.Errorf("remaining channel metrics = %+v", got)
			}
			if got := logs.Get(logKey); len(got) != 1 || got[0].RequestID != c {
				t.Errorf("remaining channel logs = %+v", got)
			}
		})
	}
}

func TestDeleteChannelSaveFailure(t *testing.T) {
	for _, tc := range []struct{ protocol, failedKeyScope string }{
		{"messages", "Messages"}, {"responses", "Responses"}, {"chat", "chat"},
		{"gemini", "Gemini"}, {"images", "Images"}, {"vectors", "Vectors"},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			f := newChannelDeleteFixture(t)
			// 测试主动切换路径以触发真实写入错误，避免被当作外部配置编辑重载。
			f.cm.CloseWatcher()
			before := f.cm.GetConfig()
			channels := config.UpstreamsForProtocol(before, tc.protocol)
			target, successor := channels[1], channels[2]
			request := "1?expectedChannelUid=" + url.QueryEscape(target.ChannelUID)
			kind := scheduler.ChannelKind(tc.protocol)
			service := scheduler.NormalizedMetricsServiceType(kind, target.ServiceType)
			logs := f.sch.GetChannelLogStore(kind)
			for _, ch := range []config.UpstreamConfig{target, successor} {
				key := ch.APIKeys[0]
				f.cm.MarkKeyAsFailed(key, tc.failedKeyScope)
				f.mm.RecordSuccess(ch.BaseURL, key, service)
				logs.Record(metrics.GenerateMetricsIdentityKey(ch.BaseURL, key, service), &metrics.ChannelLog{RequestID: ch.ChannelUID})
			}
			checkRuntime := func(ch config.UpstreamConfig, present bool) {
				t.Helper()
				key := ch.APIKeys[0]
				if got := f.cm.IsKeyFailed(key, tc.failedKeyScope); got != present {
					t.Errorf("%s failed Key present=%v, want %v", ch.ChannelUID, got, present)
				}
				m := f.mm.GetKeyMetrics(ch.BaseURL, key, service)
				entries := logs.Get(metrics.GenerateMetricsIdentityKey(ch.BaseURL, key, service))
				if present {
					if m == nil || m.RequestCount != 1 || len(entries) != 1 || entries[0].RequestID != ch.ChannelUID {
						t.Errorf("%s lost metrics or logs: metrics=%+v logs=%+v", ch.ChannelUID, m, entries)
					}
				} else if m != nil || len(entries) != 0 {
					t.Errorf("%s retained exclusive metrics or logs after delete", ch.ChannelUID)
				}
			}

			w := func() *httptest.ResponseRecorder {
				dir := filepath.Dir(f.path)
				held := filepath.Join(t.TempDir(), "held")
				if err := os.Rename(dir, held); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := os.Rename(held, dir); err != nil {
						t.Fatal(err)
					}
				}()
				return f.delete(tc.protocol, request)
			}()
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("write failure: status %d, body %s", w.Code, w.Body)
			}
			if !reflect.DeepEqual(f.cm.GetConfig(), before) {
				t.Error("failed delete changed the published configuration")
			}
			checkRuntime(target, true)
			checkRuntime(successor, true)

			if w := f.delete(tc.protocol, request); w.Code != http.StatusOK {
				t.Fatalf("retry with original UID: status %d, body %s", w.Code, w.Body)
			}
			if w := f.delete(tc.protocol, request); w.Code != http.StatusConflict {
				t.Fatalf("replay at reused index: status %d, body %s", w.Code, w.Body)
			}
			checkRuntime(target, false)
			checkRuntime(successor, true)
			wantChannels := []config.UpstreamConfig{channels[0], successor}
			wantRouting := before.SubagentRouting
			if policy, ok := wantRouting[tc.protocol]; ok {
				policy.Channels = []config.SubagentRoutingChannel{policy.Channels[0], policy.Channels[2]}
				wantRouting[tc.protocol] = policy
			}
			current := f.cm.GetConfig()
			if !reflect.DeepEqual(config.UpstreamsForProtocol(current, tc.protocol), wantChannels) || !reflect.DeepEqual(current.SubagentRouting, wantRouting) {
				t.Fatal("retry did not publish the expected channels and subagent references")
			}
			data, err := os.ReadFile(f.path)
			if err != nil {
				t.Fatal(err)
			}
			var saved config.Config
			if err := json.Unmarshal(data, &saved); err != nil {
				t.Fatal(err)
			}
			diskChannels := config.UpstreamsForProtocol(saved, tc.protocol)
			if len(diskChannels) != 2 || diskChannels[0].ChannelUID != channels[0].ChannelUID || diskChannels[1].ChannelUID != successor.ChannelUID || !reflect.DeepEqual(saved.SubagentRouting, wantRouting) {
				t.Fatal("persisted channels or subagent references differ from the successful delete")
			}
		})
	}
}
