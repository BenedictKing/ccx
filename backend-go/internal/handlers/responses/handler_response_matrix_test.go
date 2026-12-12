package responses

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/conversation"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/gin-gonic/gin"
)

func setupResponsesTestConfigManager(t *testing.T, upstream []config.UpstreamConfig) *config.ConfigManager {
	t.Helper()
	cfg := config.Config{ResponsesUpstream: upstream}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("serialize config: %v", err)
	}
	tmpFile := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(tmpFile, data, 0644); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	cm, err := config.NewConfigManager(tmpFile, "")
	if err != nil {
		t.Fatalf("NewConfigManager() err = %v", err)
	}
	t.Cleanup(func() { cm.Close() })
	return cm
}

func newResponsesTestRouter(t *testing.T, upstream config.UpstreamConfig, sessionManager *session.SessionManager) *gin.Engine {
	return newResponsesTestRouterWithConversationTracker(t, upstream, sessionManager, nil)
}

func newResponsesTestRouterWithConversationTracker(t *testing.T, upstream config.UpstreamConfig, sessionManager *session.SessionManager, tracker *conversation.ConversationTracker) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfgManager := setupResponsesTestConfigManager(t, []config.UpstreamConfig{upstream})
	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager,
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		session.NewTraceAffinityManager(),
		nil,
	)
	if tracker != nil {
		channelScheduler.SetConversationTracker(tracker)
	}
	envCfg := &config.EnvConfig{
		ProxyAccessKey:     "secret-key",
		MaxRequestBodySize: 1024 * 1024,
	}

	r := gin.New()
	r.POST("/v1/responses", Handler(envCfg, cfgManager, sessionManager, channelScheduler))
	return r
}

func performResponsesHandlerRequest(t *testing.T, router *gin.Engine, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "secret-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestResponsesHandler_BoundSourceRestrictsOnlyMappedKeyModel(t *testing.T) {
	const model = "gpt-6.3-astra"
	var rejected, fallback, otherModel atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		key := r.Header.Get("Authorization")
		switch {
		case key == "Bearer first" && req.Model == model:
			rejected.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = fmt.Fprint(w, `{"error":{"code":"token_route_session_unavailable","message":"已绑定的来源当前均不可用：cg_42（不支持该模型）","type":"new_api_error"}}`)
			return
		case key == "Bearer second" && req.Model == model:
			fallback.Add(1)
		case key == "Bearer first" && req.Model == "gpt-6.2-sol":
			otherModel.Add(1)
		default:
			t.Errorf("意外的上游请求: %s %s", key, req.Model)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: response.completed\ndata: "+`{"type":"response.completed","response":{"id":"resp_ok","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}}`+"\n\n")
	}))
	defer server.Close()
	cm, sch := newEncryptedAffinityTestScheduler(t, []config.UpstreamConfig{{
		Name: "bound", BaseURL: server.URL, ServiceType: "responses", Status: "active",
		ModelMapping: map[string]string{"astra-alias": model}, APIKeys: []string{"first", "second"},
		APIKeyConfigs: []config.APIKeyConfig{{Key: "first", QuotaGroup: "shared"}, {Key: "second", QuotaGroup: "shared"}},
	}})
	router := gin.New()
	router.POST("/v1/responses", Handler(&config.EnvConfig{ProxyAccessKey: "secret-key", MaxRequestBodySize: 1 << 20}, cm, nil, sch))
	request := func(name string) {
		t.Helper()
		w := performResponsesHandlerRequest(t, router, `{"model":"`+name+`","stream":true,"input":"hello"}`)
		if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("response.completed")) {
			t.Fatalf("%s: HTTP %d %s", name, w.Code, w.Body.String())
		}
	}
	request("astra-alias")
	up := cm.GetConfig().ResponsesUpstream[0]
	if len(up.DisabledAPIKeys) != 0 || len(up.DisabledKeyModels) != 1 ||
		up.DisabledKeyModels[0].Reason != "model_not_found" || !up.IsKeyModelDisabledNow("first", model, time.Now()) {
		t.Fatalf("应仅限制 first 的实际模型，整 Key=%v，模型=%v", up.DisabledAPIKeys, up.DisabledKeyModels)
	}
	if cm.IsKeyFailed("first", "Responses") {
		t.Error("模型不匹配不应冷却整把 Key")
	}
	m := sch.GetResponsesMetricsManager().GetKeyMetrics(server.URL, "first", "responses")
	if m == nil || m.FailureCount != 1 || m.ConsecutiveFailures != 0 {
		t.Error("模型不匹配应记录失败但不计入熔断")
	}
	request(model)
	request("gpt-6.2-sol")
	if rejected.Load() != 1 || fallback.Load() != 2 || otherModel.Load() != 1 {
		t.Fatalf("上游次数: 拒绝=%d 同组接手=%d 原 Key 其他模型=%d", rejected.Load(), fallback.Load(), otherModel.Load())
	}
}

func TestResponsesHandler_NonStreamMatrix_AllFourUpstreams(t *testing.T) {
	sessionManager := session.NewSessionManager(time.Hour, 100, 100000)

	tests := []struct {
		name              string
		serviceType       string
		responseBody      string
		expectedText      string
		expectedStatus    string
		expectedInputTok  int
		expectedOutputTok int
	}{
		{
			name:              "responses_handler_to_responses",
			serviceType:       "responses",
			responseBody:      `{"id":"resp_native","model":"gpt-5","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":11,"output_tokens":7,"total_tokens":18}}`,
			expectedText:      "hi",
			expectedStatus:    "completed",
			expectedInputTok:  11,
			expectedOutputTok: 7,
		},
		{
			name:              "responses_handler_to_claude",
			serviceType:       "claude",
			responseBody:      `{"id":"msg_1","model":"claude-3-5-sonnet","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":13,"output_tokens":5}}`,
			expectedText:      "hi",
			expectedStatus:    "completed",
			expectedInputTok:  13,
			expectedOutputTok: 5,
		},
		{
			name:              "responses_handler_to_openai",
			serviceType:       "openai",
			responseBody:      `{"id":"chatcmpl_1","model":"gpt-4o","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":17,"completion_tokens":3,"total_tokens":20}}`,
			expectedText:      "hi",
			expectedStatus:    "completed",
			expectedInputTok:  17,
			expectedOutputTok: 3,
		},
		{
			name:              "responses_handler_to_gemini",
			serviceType:       "gemini",
			responseBody:      `{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":19,"candidatesTokenCount":9,"totalTokenCount":28}}`,
			expectedText:      "hi",
			expectedStatus:    "completed",
			expectedInputTok:  19,
			expectedOutputTok: 9,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tt.responseBody))
			}))
			defer upstream.Close()

			router := newResponsesTestRouter(t, config.UpstreamConfig{
				Name:        tt.name,
				BaseURL:     upstream.URL,
				APIKeys:     []string{"sk-test"},
				ServiceType: tt.serviceType,
				Status:      "active",
			}, sessionManager)

			w := performResponsesHandlerRequest(t, router, `{"model":"gpt-5","input":"hello"}`)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusOK, w.Body.String())
			}

			var resp struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Output []struct {
					Type    string      `json:"type"`
					Role    string      `json:"role"`
					Content interface{} `json:"content"`
				} `json:"output"`
				Usage struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal response: %v, body=%s", err, w.Body.String())
			}

			if resp.Status != tt.expectedStatus {
				t.Fatalf("status = %q, want %q", resp.Status, tt.expectedStatus)
			}
			if len(resp.Output) == 0 {
				t.Fatalf("output empty: %s", w.Body.String())
			}
			if got := fmt.Sprint(resp.Output[0].Content); got == "<nil>" {
				t.Fatalf("first output content is nil: %#v", resp.Output)
			}
			if resp.Usage.InputTokens != tt.expectedInputTok {
				t.Fatalf("input_tokens = %d, want %d", resp.Usage.InputTokens, tt.expectedInputTok)
			}
			if resp.Usage.OutputTokens != tt.expectedOutputTok {
				t.Fatalf("output_tokens = %d, want %d", resp.Usage.OutputTokens, tt.expectedOutputTok)
			}

			bodyText := w.Body.String()
			if !bytes.Contains([]byte(bodyText), []byte(tt.expectedText)) {
				t.Fatalf("response body %q does not contain expected text %q", bodyText, tt.expectedText)
			}
		})
	}
}

func TestResponsesHandler_NonStreamMatrix_FunctionCall(t *testing.T) {
	sessionManager := session.NewSessionManager(time.Hour, 100, 100000)

	tests := []struct {
		name         string
		serviceType  string
		responseBody string
		expectCall   string
		expectName   string
	}{
		{
			name:         "responses_handler_function_call_from_claude",
			serviceType:  "claude",
			responseBody: `{"id":"msg_tool","model":"claude-3-5-sonnet","content":[{"type":"tool_use","id":"call_claude","name":"Read","input":{"file_path":"/tmp/a"}}],"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}`,
			expectCall:   "call_claude",
			expectName:   "Read",
		},
		{
			name:         "responses_handler_function_call_from_openai",
			serviceType:  "openai",
			responseBody: `{"id":"chat_tool","model":"gpt-4o","choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_openai","type":"function","function":{"name":"Read","arguments":"{\"file_path\":\"/tmp/b\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`,
			expectCall:   "call_openai",
			expectName:   "Read",
		},
		{
			name:         "responses_handler_function_call_from_gemini",
			serviceType:  "gemini",
			responseBody: `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"search_docs","args":{"query":"responses"}}}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`,
			expectCall:   "search_docs",
			expectName:   "search_docs",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tt.responseBody))
			}))
			defer upstream.Close()

			router := newResponsesTestRouter(t, config.UpstreamConfig{
				Name:        tt.name,
				BaseURL:     upstream.URL,
				APIKeys:     []string{"sk-test"},
				ServiceType: tt.serviceType,
				Status:      "active",
			}, sessionManager)

			w := performResponsesHandlerRequest(t, router, `{"model":"gpt-5","input":"hello"}`)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusOK, w.Body.String())
			}
			if !bytes.Contains(w.Body.Bytes(), []byte(`"type":"function_call"`)) {
				t.Fatalf("expected function_call in response body, got %s", w.Body.String())
			}
			if !bytes.Contains(w.Body.Bytes(), []byte(tt.expectCall)) {
				t.Fatalf("expected call id %q in response body, got %s", tt.expectCall, w.Body.String())
			}
			if !bytes.Contains(w.Body.Bytes(), []byte(tt.expectName)) {
				t.Fatalf("expected tool/function name %q in response body, got %s", tt.expectName, w.Body.String())
			}
		})
	}
}

func TestResponsesHandler_SingleChannelTracksConversation(t *testing.T) {
	sessionManager := session.NewSessionManager(time.Hour, 100, 100000)
	tracker := conversation.NewConversationTracker(time.Hour, 2*time.Hour)
	t.Cleanup(func() { tracker.Stop() })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"resp_single","model":"gpt-5","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
	}))
	defer upstream.Close()

	router := newResponsesTestRouterWithConversationTracker(t, config.UpstreamConfig{
		Name:        "single-channel",
		BaseURL:     upstream.URL,
		APIKeys:     []string{"sk-test"},
		ServiceType: "responses",
		Status:      "active",
	}, sessionManager, tracker)

	w := performResponsesHandlerRequest(t, router, `{"model":"gpt-5","input":"hello conversation","user":"user-single-channel"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusOK, w.Body.String())
	}

	convs := tracker.GetActiveConversations(string(scheduler.ChannelKindResponses))
	if len(convs) != 1 {
		t.Fatalf("expected 1 responses conversation, got %d", len(convs))
	}
	conv := convs[0]
	if conv.RawUserID != "user-single-channel" {
		t.Fatalf("RawUserID = %q, want user-single-channel", conv.RawUserID)
	}
	if conv.LastModel != "gpt-5" {
		t.Fatalf("LastModel = %q, want gpt-5", conv.LastModel)
	}
	if conv.CurrentChannel != 0 {
		t.Fatalf("CurrentChannel = %d, want 0", conv.CurrentChannel)
	}
	if conv.ChannelName != "single-channel" {
		t.Fatalf("ChannelName = %q, want single-channel", conv.ChannelName)
	}
	if conv.RequestCount != 1 {
		t.Fatalf("RequestCount = %d, want 1", conv.RequestCount)
	}
	if conv.FallbackTitle != "hello conversation" {
		t.Fatalf("FallbackTitle = %q, want hello conversation", conv.FallbackTitle)
	}
}

func TestResponsesHandler_CompactionTriggerUsesLocalCompactForOpenAIStream(t *testing.T) {
	sessionManager := session.NewSessionManager(time.Hour, 100, 100000)
	var upstreamBody map[string]interface{}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&upstreamBody); err != nil {
			t.Fatalf("decode upstream request: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-compact\",\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"## Summary\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-compact\",\"choices\":[{\"delta\":{\"content\":\"\\nCompacted context\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-compact\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":101,\"completion_tokens\":9,\"total_tokens\":110}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upstream.Close()

	router := newResponsesTestRouter(t, config.UpstreamConfig{
		Name:        "openai-compact-v2",
		BaseURL:     upstream.URL,
		APIKeys:     []string{"sk-test"},
		ServiceType: "openai",
		Status:      "active",
	}, sessionManager)

	body := `{"model":"gpt-5","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Need a compact summary"}]},{"type":"compaction_trigger"}]}`
	w := performResponsesHandlerRequest(t, router, body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}

	if got := upstreamBody["stream"]; got != true {
		t.Fatalf("upstream stream = %v, want true", got)
	}
	messages, ok := upstreamBody["messages"].([]interface{})
	if !ok || len(messages) == 0 {
		t.Fatalf("upstream request should be chat completions with messages, got %#v", upstreamBody)
	}
	if _, ok := upstreamBody["tools"]; ok {
		t.Fatalf("local compact upstream request should not include tools: %#v", upstreamBody)
	}
	upstreamJSON, _ := json.Marshal(upstreamBody)
	if !bytes.Contains(upstreamJSON, []byte("conversation compressor")) {
		t.Fatalf("upstream request should use local compact prompt, got %s", string(upstreamJSON))
	}
	if bytes.Contains(upstreamJSON, []byte("compaction_trigger")) {
		t.Fatalf("upstream local compact prompt should not forward compaction_trigger item, got %s", string(upstreamJSON))
	}

	bodyText := w.Body.String()
	if count := bytes.Count(w.Body.Bytes(), []byte(`"type":"compaction"`)); count != 2 {
		t.Fatalf("expected compaction item in item.done and completed output only, count=%d body=%s", count, bodyText)
	}
	if bytes.Contains(w.Body.Bytes(), []byte(`"type":"message"`)) {
		t.Fatalf("v2 compact stream should not return message output item: %s", bodyText)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`"encrypted_content":"## Summary\nCompacted context"`)) {
		t.Fatalf("response missing compaction encrypted_content summary: %s", bodyText)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`event: response.output_item.done`)) ||
		!bytes.Contains(w.Body.Bytes(), []byte(`event: response.completed`)) {
		t.Fatalf("response missing required SSE events: %s", bodyText)
	}
}

func TestResponsesHandler_CompactionTriggerUsesLocalCompactForOpenAINonStream(t *testing.T) {
	sessionManager := session.NewSessionManager(time.Hour, 100, 100000)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"chatcmpl-compact","choices":[{"message":{"role":"assistant","content":"plain compact summary"},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":4,"total_tokens":24}}`))
	}))
	defer upstream.Close()

	router := newResponsesTestRouter(t, config.UpstreamConfig{
		Name:        "openai-compact-v2-nonstream",
		BaseURL:     upstream.URL,
		APIKeys:     []string{"sk-test"},
		ServiceType: "openai",
		Status:      "active",
	}, sessionManager)

	body := `{"model":"gpt-5","stream":false,"input":[{"type":"message","role":"user","content":"Need compact"},{"type":"compaction_trigger"}]}`
	w := performResponsesHandlerRequest(t, router, body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		Output []struct {
			Type             string `json:"type"`
			EncryptedContent string `json:"encrypted_content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v, body=%s", err, w.Body.String())
	}
	if len(resp.Output) != 1 {
		t.Fatalf("output len = %d, want 1: %s", len(resp.Output), w.Body.String())
	}
	if resp.Output[0].Type != "compaction" || resp.Output[0].EncryptedContent != "plain compact summary" {
		t.Fatalf("unexpected compaction output: %#v", resp.Output[0])
	}
}

func TestResponsesHandler_NativeCompactionTriggerAllowsUsageOnlyCompletedStream(t *testing.T) {
	sessionManager := session.NewSessionManager(time.Hour, 100, 100000)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("event: response.completed\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_compact_usage_only\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":12,\"output_tokens\":0,\"total_tokens\":12}}}\n\n"))
	}))
	defer upstream.Close()

	router := newResponsesTestRouter(t, config.UpstreamConfig{
		Name:        "responses-compact-usage-only",
		BaseURL:     upstream.URL,
		APIKeys:     []string{"sk-test"},
		ServiceType: "responses",
		Status:      "active",
	}, sessionManager)

	body := `{"model":"gpt-5","stream":true,"input":[{"type":"message","role":"user","content":"Need compact"},{"type":"compaction_trigger"}]}`
	w := performResponsesHandlerRequest(t, router, body)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(`event: response.completed`)) {
		t.Fatalf("response should forward completed event: %s", w.Body.String())
	}
}

func TestResponsesHandler_NativeUsageOnlyCompletedStreamFailsForNormalTurn(t *testing.T) {
	sessionManager := session.NewSessionManager(time.Hour, 100, 100000)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("event: response.completed\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_empty\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":12,\"output_tokens\":0,\"total_tokens\":12}}}\n\n"))
	}))
	defer upstream.Close()

	router := newResponsesTestRouter(t, config.UpstreamConfig{
		Name:        "responses-normal-usage-only",
		BaseURL:     upstream.URL,
		APIKeys:     []string{"sk-test"},
		ServiceType: "responses",
		Status:      "active",
	}, sessionManager)

	w := performResponsesHandlerRequest(t, router, `{"model":"gpt-5","stream":true,"input":"hello"}`)
	if w.Code == http.StatusOK {
		t.Fatalf("status = 200, want failure for normal usage-only stream, body=%s", w.Body.String())
	}
}
