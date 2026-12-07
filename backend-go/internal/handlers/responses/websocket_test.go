package responses

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func TestNormalizeWebSocketResponseCreatePayload(t *testing.T) {
	body, warmup, err := normalizeWebSocketResponseCreatePayload([]byte(`{
		"type":"response.create",
		"model":"gpt-5",
		"input":"hello",
		"stream":false,
		"generate":false,
		"client_metadata":{"x-codex-installation-id":"install"}
	}`))
	if err != nil {
		t.Fatalf("normalizeWebSocketResponseCreatePayload() err = %v", err)
	}
	if !warmup {
		t.Fatal("warmup = false, want true")
	}

	var got map[string]interface{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("unmarshal normalized body: %v", err)
	}
	for _, key := range []string{"type", "generate", "client_metadata"} {
		if _, ok := got[key]; ok {
			t.Fatalf("normalized body still contains %q: %s", key, string(body))
		}
	}
	if got["stream"] != true {
		t.Fatalf("stream = %v, want true", got["stream"])
	}
}

func TestNormalizeNativeWebSocketResponseCreatePayload_PreservesV2Fields(t *testing.T) {
	body, err := normalizeNativeWebSocketResponseCreatePayload([]byte(`{
		"type":"response.create",
		"model":"gpt-5",
		"input":"hello",
		"stream":false,
		"generate":false,
		"previous_response_id":"resp-1",
		"client_metadata":{"x-codex-installation-id":"install"}
	}`))
	if err != nil {
		t.Fatalf("normalizeNativeWebSocketResponseCreatePayload() err = %v", err)
	}

	var got map[string]interface{}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("unmarshal native body: %v", err)
	}
	for _, key := range []string{"type", "generate", "previous_response_id", "client_metadata"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("native body missing %q: %s", key, string(body))
		}
	}
	if got["stream"] != true {
		t.Fatalf("stream = %v, want true", got["stream"])
	}
}

func TestResponsesWebSocketHandler_ResponsesUpstreamKeepsNativeV2Continuation(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamBody := make(chan map[string]interface{}, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("upstream path = %s, want /v1/responses", r.URL.Path)
		}
		if got := r.Header.Get(responsesWebSocketV2BetaHeader); got != responsesWebSocketV2BetaHeaderValue {
			t.Errorf("OpenAI-Beta = %q, want WebSocket v2", got)
		}
		upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade upstream: %v", err)
			return
		}
		defer conn.Close()
		for i := 0; i < 2; i++ {
			var req map[string]interface{}
			if err := conn.ReadJSON(&req); err != nil {
				t.Errorf("read upstream request: %v", err)
				return
			}
			upstreamBody <- req
			if err := conn.WriteJSON(map[string]interface{}{"type": "response.completed", "response": map[string]interface{}{"id": fmt.Sprintf("resp-%d", i+1), "status": "completed"}}); err != nil {
				t.Errorf("write upstream response: %v", err)
				return
			}
		}
	}))
	defer upstream.Close()

	store, _ := metrics.NewRoutingStore(nil)
	defer store.Close()
	router := newResponsesWebSocketTestRouter(t, config.UpstreamConfig{
		Name:         "responses-ws-test",
		BaseURL:      upstream.URL,
		APIKeys:      []string{"sk-test"},
		ServiceType:  "responses",
		Status:       "active",
		ModelMapping: map[string]string{"gpt-5": "gpt-subagent", "gpt-second": "gpt-subagent"},
	}, store)
	server := httptest.NewServer(router)
	defer server.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", http.Header{
		"x-api-key": []string{"secret-key"},
	})
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer conn.Close()

	err = conn.WriteJSON(map[string]interface{}{
		"type":            "response.create",
		"model":           "gpt-5",
		"input":           "hello",
		"stream":          false,
		"generate":        true,
		"client_metadata": map[string]interface{}{"x-codex-installation-id": "install", "x-openai-subagent": "review"},
	})
	if err != nil {
		t.Fatalf("write websocket request: %v", err)
	}

	completed := readWebSocketJSONUntilType(t, conn, "response.completed")
	if completed["type"] != "response.completed" {
		t.Fatalf("terminal event type = %v, want response.completed", completed["type"])
	}
	if err := conn.WriteJSON(map[string]interface{}{
		"type": "response.create", "model": "gpt-second", "previous_response_id": "resp-1",
		"input": []interface{}{map[string]interface{}{"type": "function_call_output", "call_id": "call-1", "output": "Fri"}},
	}); err != nil {
		t.Fatalf("write continuation: %v", err)
	}
	_ = readWebSocketJSONUntilType(t, conn, "response.completed")

	deadline := time.Now().Add(time.Second)
	for {
		records, _ := store.Snapshot("responses", time.Now().Add(-time.Hour), time.Now().Add(time.Second))
		if len(records) == 2 && records[0].Status == metrics.RoutingStatusSuccess && records[1].Status == metrics.RoutingStatusSuccess {
			for _, request := range records {
				if len(request.Attempts) != 1 || request.Attempts[0].Transport != "websocket" || request.Attempts[0].SentModel != "gpt-subagent" {
					t.Fatalf("native observation=%+v", request)
				}
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("native records=%+v", records)
		}
		time.Sleep(time.Millisecond)
	}
	first := <-upstreamBody
	second := <-upstreamBody
	if first["type"] != "response.create" || second["previous_response_id"] != "resp-1" {
		t.Fatalf("native continuation was not forwarded: first=%v second=%v", first, second)
	}
	if first["model"] != "gpt-subagent" || second["model"] != "gpt-subagent" {
		t.Fatalf("model mapping was not applied to both turns: first=%v second=%v", first, second)
	}
}

func TestResponsesWebSocketHandler_NonResponsesUpstreamKeepsHTTPBridge(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamBody := make(chan map[string]interface{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read upstream request: %v", err)
		}
		var req map[string]interface{}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal upstream request: %v", err)
		}
		upstreamBody <- req

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":123,\"model\":\"gpt-5\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":123,\"model\":\"gpt-5\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":123,\"model\":\"gpt-5\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer upstream.Close()

	router := newResponsesWebSocketTestRouter(t, config.UpstreamConfig{
		Name:        "responses-ws-bridge-test",
		BaseURL:     upstream.URL,
		APIKeys:     []string{"sk-test"},
		ServiceType: "openai",
		Status:      "active",
	})
	server := httptest.NewServer(router)
	defer server.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", http.Header{
		"x-api-key": []string{"secret-key"},
	})
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer conn.Close()

	if err := conn.WriteJSON(map[string]interface{}{
		"type":            "response.create",
		"model":           "gpt-5",
		"input":           "hello",
		"stream":          false,
		"generate":        true,
		"client_metadata": map[string]interface{}{"x-codex-installation-id": "install"},
	}); err != nil {
		t.Fatalf("write websocket request: %v", err)
	}

	_ = readWebSocketJSONUntilType(t, conn, "response.output_text.delta")
	completed := readWebSocketJSONUntilType(t, conn, "response.completed")
	if completed["type"] != "response.completed" {
		t.Fatalf("terminal event type = %v, want response.completed", completed["type"])
	}

	select {
	case req := <-upstreamBody:
		for _, key := range []string{"type", "generate", "client_metadata"} {
			if _, ok := req[key]; ok {
				t.Fatalf("bridge upstream request still contains %q: %#v", key, req)
			}
		}
		if req["stream"] != true {
			t.Fatalf("bridge upstream stream = %v, want true", req["stream"])
		}
	case <-time.After(time.Second):
		t.Fatal("HTTP bridge upstream did not receive request")
	}
}

func newResponsesWebSocketTestRouter(t *testing.T, upstream config.UpstreamConfig, stores ...*metrics.RoutingStore) *gin.Engine {
	t.Helper()
	return newTrackedResponsesWebSocketTestRouter(t, upstream, NewWebSocketConnectionTracker(), stores...)
}

func newTrackedResponsesWebSocketTestRouter(t *testing.T, upstream config.UpstreamConfig, tracker *WebSocketConnectionTracker, stores ...*metrics.RoutingStore) *gin.Engine {
	t.Helper()
	return newResponsesWebSocketTestRouterWithChannels(t, []config.UpstreamConfig{upstream}, tracker, stores...)
}

func newResponsesWebSocketTestRouterWithChannels(t *testing.T, upstreams []config.UpstreamConfig, tracker *WebSocketConnectionTracker, stores ...*metrics.RoutingStore) *gin.Engine {
	t.Helper()
	cfgManager := setupResponsesTestConfigManager(t, upstreams)
	newMetrics := func() *metrics.MetricsManager {
		manager := metrics.NewMetricsManager()
		t.Cleanup(manager.Stop)
		return manager
	}
	affinity := session.NewTraceAffinityManager()
	t.Cleanup(affinity.Stop)
	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager, newMetrics(), newMetrics(), newMetrics(), newMetrics(), newMetrics(), affinity, nil,
	)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := tracker.Shutdown(ctx); err != nil {
			t.Errorf("WebSocket test handler did not drain: %v", err)
		}
	})
	envCfg := &config.EnvConfig{
		ProxyAccessKey:     "secret-key",
		MaxRequestBodySize: 1024 * 1024,
	}

	r := gin.New()
	if len(stores) > 0 {
		r.Use(common.RoutingStoreMiddleware(stores[0]))
	}
	r.GET("/v1/responses", WebSocketHandler(envCfg, cfgManager, session.NewSessionManager(time.Hour, 100, 100000), channelScheduler, tracker))
	return r
}

func readWebSocketJSON(t *testing.T, conn *websocket.Conn) map[string]interface{} {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var event map[string]interface{}
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatalf("read websocket json: %v", err)
	}
	return event
}

func readWebSocketJSONUntilType(t *testing.T, conn *websocket.Conn, wantType string) map[string]interface{} {
	t.Helper()
	for i := 0; i < 10; i++ {
		event := readWebSocketJSON(t, conn)
		if event["type"] == wantType {
			return event
		}
	}
	t.Fatalf("websocket event type %q not received", wantType)
	return nil
}

func TestResponsesWebSocketHandshakeFailover(t *testing.T) {
	for _, scenario := range []string{"key", "address", "channel", "terminal-handshake", "failed-after-upgrade"} {
		t.Run(scenario, func(t *testing.T) {
			var calls atomic.Int32
			var fallbackCalls atomic.Int32
			serveSuccess := func(w http.ResponseWriter, r *http.Request) {
				upgrader := websocket.Upgrader{}
				upstream, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Errorf("upgrade: %v", err)
					return
				}
				defer upstream.Close()
				if _, _, err := upstream.ReadMessage(); err != nil {
					return
				}
				if scenario != "failed-after-upgrade" {
					_ = upstream.WriteJSON(map[string]any{"type": "response.completed", "response": map[string]any{"id": "test-response", "status": "completed"}})
				}
			}
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				switch {
				case scenario == "terminal-handshake":
					w.WriteHeader(400)
					_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"fixture"}}`)
				case scenario == "failed-after-upgrade" || scenario == "key" && r.Header.Get("Authorization") == "Bearer key-good":
					serveSuccess(w, r)
				case scenario == "key":
					w.WriteHeader(401)
				default:
					w.WriteHeader(503)
				}
			}))
			defer first.Close()
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallbackCalls.Add(1)
				serveSuccess(w, r)
			}))
			defer second.Close()
			channel := config.UpstreamConfig{Name: "first", BaseURL: first.URL, APIKeys: []string{"key-first"}, ServiceType: "responses", Status: "active", Priority: 1}
			channels := []config.UpstreamConfig{channel}
			switch scenario {
			case "key":
				channel.APIKeys = append(channel.APIKeys, "key-good")
				channels[0] = channel
			case "address":
				channels[0].BaseURLs = []string{first.URL, second.URL}
			default:
				channels = append(channels, config.UpstreamConfig{Name: "backup", BaseURL: second.URL, APIKeys: []string{"key-backup"}, ServiceType: "responses", Status: "active", Priority: 2})
			}
			store, _ := metrics.NewRoutingStore(nil)
			defer store.Close()
			router := newResponsesWebSocketTestRouterWithChannels(t, channels, NewWebSocketConnectionTracker(), store)
			server := httptest.NewServer(router)
			defer server.Close()
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", http.Header{"x-api-key": []string{"secret-key"}})
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			if err := ws.WriteJSON(map[string]string{"type": "response.create", "model": "fixture", "input": "hello"}); err != nil {
				t.Fatal(err)
			}
			if scenario == "terminal-handshake" {
				if event := readWebSocketJSON(t, ws); event["type"] != "error" {
					t.Fatalf("expected final error: %v", event)
				}
			} else if scenario == "failed-after-upgrade" {
				_ = ws.SetReadDeadline(time.Now().Add(time.Second))
				if _, _, err := ws.ReadMessage(); err == nil {
					t.Fatal("expected the opened socket to close without replay")
				}
			} else {
				_ = readWebSocketJSONUntilType(t, ws, "response.completed")
			}
			if scenario == "key" && calls.Load() != 2 ||
				(scenario == "address" || scenario == "channel") && (calls.Load() != 1 || fallbackCalls.Load() != 1) ||
				(scenario == "terminal-handshake" || scenario == "failed-after-upgrade") && (calls.Load() != 1 || fallbackCalls.Load() != 0) {
				t.Fatalf("unexpected handshake counts: first=%d backup=%d", calls.Load(), fallbackCalls.Load())
			}
			if scenario == "key" || scenario == "address" || scenario == "channel" {
				deadline := time.Now().Add(time.Second)
				for {
					records, _ := store.Snapshot("responses", time.Now().Add(-time.Hour), time.Now().Add(time.Second))
					if len(records) == 1 && records[0].Status == metrics.RoutingStatusSuccess {
						a := records[0].Attempts
						if len(a) != 2 || a[0].Status != metrics.RoutingStatusFailed || a[1].Status != metrics.RoutingStatusSuccess {
							t.Fatalf("wrong attempt states: %+v", a)
						}
						break
					}
					if !time.Now().Before(deadline) {
						t.Fatalf("missing successful turn: %+v", records)
					}
					time.Sleep(time.Millisecond)
				}
			}
		})
	}
}
