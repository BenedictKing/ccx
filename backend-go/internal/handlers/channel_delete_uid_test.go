package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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

func TestDeleteChannelExpectedUID(t *testing.T) {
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

	for _, tc := range []struct {
		protocol string
		handler  gin.HandlerFunc
		success  string
		notFound string
	}{
		{"messages", messages.DeleteUpstream(cm, sch), "上游已删除", "Upstream not found"},
		{"responses", responses.DeleteUpstream(cm, sch), "Responses upstream deleted successfully", "Upstream not found"},
		{"chat", chat.DeleteUpstream(cm, sch), "Chat upstream deleted successfully", "Upstream not found"},
		{"gemini", gemini.DeleteUpstream(cm, sch), "Gemini upstream deleted successfully", "Upstream not found"},
		{"images", images.DeleteUpstream(cm, sch), "Images upstream deleted successfully", "Upstream not found"},
		{"vectors", vectors.DeleteUpstream(cm, sch), "Vectors upstream deleted successfully", "无效的 Vectors 上游索引: 2"},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			base := "/api/" + tc.protocol + "/channels/"
			router := gin.New()
			router.DELETE(base+":id", tc.handler)
			request := func(target string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, base+target, nil))
				return w
			}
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
			before := config.UpstreamsForProtocol(cm.GetConfig(), tc.protocol)
			a, b, c := before[0].ChannelUID, before[1].ChannelUID, before[2].ChannelUID
			query := func(uid string) string { return "?expectedChannelUid=" + url.QueryEscape(uid) }
			kind := scheduler.ChannelKind(tc.protocol)
			service := scheduler.NormalizedMetricsServiceType(kind, before[2].ServiceType)
			baseURL := before[2].BaseURL
			logKey := metrics.GenerateMetricsIdentityKey(baseURL, c, service)
			logs := sch.GetChannelLogStore(kind)
			logs.Record(logKey, &metrics.ChannelLog{RequestID: c})
			mm.RecordSuccess(baseURL, c, service)

			// 旧客户端删除 A，B 和 C 同时左移；原索引 1 此时仍是合法索引。
			assertResponse(request("0"), 200, tc.success, a)
			saved, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			assertResponse(request("invalid"+query(b)), 400, "Invalid upstream ID", "")
			assertResponse(request("2"), 404, tc.notFound, "")
			for _, target := range []string{"1" + query(b), "0" + query(a), "2" + query(c), "0" + query(""), "0?expectedChannelUid=%zz"} {
				assertResponse(request(target), 409, config.ErrChannelUIDConflict.Error(), "")
			}
			after, err := os.ReadFile(path)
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
			left := config.UpstreamsForProtocol(cm.GetConfig(), tc.protocol)
			if len(left) != 1 || left[0].ChannelUID != c {
				t.Fatalf("remaining channels = %+v, want only %q", left, c)
			}
			if got := mm.GetKeyMetrics(baseURL, c, service); got == nil || got.RequestCount != 1 {
				t.Errorf("remaining channel metrics = %+v", got)
			}
			if got := logs.Get(logKey); len(got) != 1 || got[0].RequestID != c {
				t.Errorf("remaining channel logs = %+v", got)
			}
		})
	}
}
