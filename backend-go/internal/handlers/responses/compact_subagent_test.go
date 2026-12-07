package responses

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/conversation"
	"github.com/gin-gonic/gin"
)

// 子代理 compact 必须使用子代理池，且不得改写主对话的成功来源。
func TestCompactSubagentUsesSubagentPoolAndKeepsMainSource(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const compacted = `{"id":"cmp","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"summary"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`
	var mainCalls, poolCalls atomic.Int32
	newServer := func(calls *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, compacted)
		}))
	}
	mainServer, poolServer := newServer(&mainCalls), newServer(&poolCalls)
	defer mainServer.Close()
	defer poolServer.Close()

	cm, sch := newEncryptedAffinityTestScheduler(t, []config.UpstreamConfig{
		{Name: "main", BaseURL: mainServer.URL, APIKeys: []string{"a"}, ServiceType: "responses", Status: "active"},
		{Name: "pool", BaseURL: poolServer.URL, APIKeys: []string{"b"}, ServiceType: "responses", Status: "active"},
	})
	tracker := conversation.NewConversationTracker(time.Hour, 24*time.Hour)
	defer tracker.Stop()
	sch.SetConversationTracker(tracker)
	upstreams := cm.GetConfig().ResponsesUpstream
	view, err := cm.GetSubagentRouting("responses")
	if err != nil {
		t.Fatal(err)
	}
	view.Policy.Channels = []config.SubagentRoutingChannel{{ChannelUID: upstreams[1].ChannelUID, Enabled: true}, {ChannelUID: upstreams[0].ChannelUID, Enabled: false}}
	if _, err := cm.UpdateSubagentRouting("responses", view.Revision, view.Policy); err != nil {
		t.Fatal(err)
	}
	tracker.Track("responses", "parent", "astra", 0, "main", "", "hello", 1, "main")
	mainSource := conversation.SuccessfulChannel{
		ChannelEntry: conversation.ChannelEntry{ChannelIndex: 0, ChannelName: "main"},
		ChannelUID:   upstreams[0].ChannelUID, RequestModel: "astra", Model: "astra", BaseURL: mainServer.URL, ServiceType: "responses",
	}
	tracker.RecordSuccessfulChannel("responses", "parent", "", mainSource)

	router := gin.New()
	router.POST("/v1/responses/compact", CompactHandler(&config.EnvConfig{ProxyAccessKey: "secret", MaxRequestBodySize: 1 << 20}, cm, nil, sch))
	r := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", strings.NewReader(`{"model":"astra","input":[{"role":"user","content":"hello"}],`+subagentMetadata+`}`))
	r.Header.Set("x-api-key", "secret")
	r.Header.Set("Session_id", "parent")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if poolCalls.Load() != 1 || mainCalls.Load() != 0 {
		t.Fatalf("子代理 compact 应只发往子代理池: pool=%d main=%d", poolCalls.Load(), mainCalls.Load())
	}
	if got, ok := tracker.GetSuccessfulChannel("responses", "parent", "main"); !ok || got != mainSource {
		t.Fatalf("子代理 compact 改写了主对话成功来源: %+v", got)
	}
}
