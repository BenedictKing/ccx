package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/thinkingcache"
	"github.com/gin-gonic/gin"
)

type testContextKey string

func newGinContext(method, url string, body []byte, ctx context.Context) *gin.Context {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	req := httptest.NewRequest(method, url, bytes.NewReader(body))
	if ctx != nil {
		req = req.WithContext(ctx)
	}
	c.Request = req
	return c
}

func TestClaudeProvider_ConvertToProviderRequest_PassbackConvertsRealThinking(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := []byte(`{
		"model": "mimo-v2.5-pro",
		"messages": [
			{"role": "assistant", "content": [
				{"type": "thinking", "thinking": "real reasoning"},
				{"type": "text", "text": "answer"}
			]}
		]
	}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{
		BaseURL:                  "https://api.example.com",
		ServiceType:              "claude",
		PassbackReasoningContent: true,
	}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}
	if !bytes.Contains(reqBody, []byte(`"reasoning_content":"real reasoning"`)) {
		t.Fatalf("request body missing reasoning_content: %s", string(reqBody))
	}
	if !bytes.Contains(reqBody, []byte(`"type":"thinking"`)) {
		t.Fatalf("request body should keep real thinking block for compatibility: %s", string(reqBody))
	}
}

func TestClaudeProvider_ConvertToProviderRequest_InjectsCachedThinkingForDeepSeek(t *testing.T) {
	gin.SetMode(gin.TestMode)
	thinkingcache.ResetForTest()

	content := []interface{}{map[string]interface{}{
		"type":  "tool_use",
		"id":    "toolu_123",
		"name":  "Bash",
		"input": map[string]interface{}{"command": "ls"},
	}}
	if !thinkingcache.StoreClaudeThinkingForContent("session-1", content, "cached reasoning") {
		t.Fatal("expected thinking cache store to succeed")
	}

	body := []byte(`{
		"model": "deepseek-v4-pro",
		"thinking": {"type": "adaptive"},
		"messages": [
			{"role": "assistant", "content": [
				{"type": "tool_use", "id": "toolu_123", "name": "Bash", "input": {"command": "ls"}}
			]}
		]
	}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	c.Request.Header.Set("X-Claude-Code-Session-Id", "session-1")
	upstream := &config.UpstreamConfig{
		BaseURL:                "https://api.deepseek.com",
		ServiceType:            "claude",
		PassbackThinkingBlocks: true,
	}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}
	if !bytes.Contains(reqBody, []byte(`"type":"thinking"`)) || !bytes.Contains(reqBody, []byte(`"thinking":"cached reasoning"`)) {
		t.Fatalf("request body missing cached thinking block: %s", string(reqBody))
	}
}

func TestClaudeProvider_ConvertToProviderRequest_PreservesEmptyDeepSeekThinking(t *testing.T) {
	body := []byte(`{"model":"deepseek-v4-pro","thinking":{"type":"adaptive"},"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":""},{"type":"tool_use","id":"toolu_empty","name":"Bash","input":{}}]}]}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{
		BaseURL: "https://api.deepseek.com", ServiceType: "claude",
		StripEmptyTextBlocks: true,
	}
	_, reqBody, err := (&ClaudeProvider{}).ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(reqBody, []byte(`"type":"thinking"`)) || !bytes.Contains(reqBody, []byte(`"thinking":""`)) {
		t.Fatalf("DeepSeek requires the original empty thinking block: %s", reqBody)
	}
}

func TestClaudeProvider_ConvertToProviderRequest_StripsDeepSeekClearThinkingContextManagement(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := []byte(`{
		"model": "deepseek-v4-pro",
		"thinking": {"type": "adaptive"},
		"context_management": {"edits": [{"keep": "all", "type": "clear_thinking_20251015"}]},
		"messages": [{"role": "user", "content": [{"type": "text", "text": "hello"}]}]
	}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	c.Request.Header.Set("Anthropic-Beta", "claude-code-20250219,context-management-2025-06-27,effort-2025-11-24")
	upstream := &config.UpstreamConfig{
		BaseURL:                "https://api.deepseek.com/anthropic",
		ServiceType:            "claude",
		PassbackThinkingBlocks: true,
	}

	p := &ClaudeProvider{}
	req, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}
	if bytes.Contains(reqBody, []byte(`clear_thinking_20251015`)) {
		t.Fatalf("request body should strip unsupported clear_thinking edit: %s", string(reqBody))
	}
	if bytes.Contains(reqBody, []byte(`context_management`)) {
		t.Fatalf("empty context_management should be removed: %s", string(reqBody))
	}
	if !bytes.Contains(reqBody, []byte(`"thinking":{"type":"adaptive"}`)) {
		t.Fatalf("request body should keep thinking request: %s", string(reqBody))
	}
	if got := req.Header.Get("Anthropic-Beta"); strings.Contains(got, "context-management-2025-06-27") {
		t.Fatalf("Anthropic-Beta should strip unsupported context-management token, got %q", got)
	}
	if got := req.Header.Get("Anthropic-Beta"); !strings.Contains(got, "claude-code-20250219") || !strings.Contains(got, "effort-2025-11-24") {
		t.Fatalf("Anthropic-Beta should keep other tokens, got %q", got)
	}
}

func TestClaudeProvider_InjectsReasoningEffortForRedirectedModel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := []byte(`{
		"model": "claude-opus-4-xhigh",
		"messages": [{"role": "user", "content": "hi"}],
		"thinking": {"type": "enabled", "effort": "xhigh", "budget_tokens": 32000},
		"output_config": {"effort": "xhigh", "foo": "bar"},
		"reasoning": {"effort": "xhigh"},
		"reasoning_effort": "xhigh"
	}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{
		BaseURL:     "https://api.example.com",
		ServiceType: "claude",
		ModelMapping: map[string]string{
			"claude-opus-4": "claude-sonnet-4",
		},
		ReasoningMapping: map[string]string{
			"claude-opus-4": "max",
		},
	}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}

	var got map[string]interface{}
	if err := json.Unmarshal(reqBody, &got); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	if got["model"] != "claude-sonnet-4" {
		t.Fatalf("model = %v, want claude-sonnet-4; body=%s", got["model"], string(reqBody))
	}
	thinking, ok := got["thinking"].(map[string]interface{})
	if !ok {
		t.Fatalf("thinking = %#v, want object; body=%s", got["thinking"], string(reqBody))
	}
	if thinking["type"] != "enabled" || thinking["effort"] != "max" {
		t.Fatalf("thinking = %#v, want type=enabled effort=max", thinking)
	}
	if _, exists := thinking["budget_tokens"]; exists {
		t.Fatalf("thinking should not keep budget_tokens when effort is mapped: %#v", thinking)
	}
	if _, exists := got["reasoning"]; exists {
		t.Fatalf("reasoning should be removed from Claude passthrough body: %#v", got["reasoning"])
	}
	if _, exists := got["reasoning_effort"]; exists {
		t.Fatalf("reasoning_effort should be removed from Claude passthrough body: %#v", got["reasoning_effort"])
	}
	outputConfig, ok := got["output_config"].(map[string]interface{})
	if !ok {
		t.Fatalf("output_config = %#v, want object; body=%s", got["output_config"], string(reqBody))
	}
	if _, exists := outputConfig["effort"]; exists {
		t.Fatalf("output_config.effort should be removed when thinking.effort is used: %#v", outputConfig)
	}
	if outputConfig["foo"] != "bar" {
		t.Fatalf("output_config should keep unrelated fields: %#v", outputConfig)
	}
}

func TestClaudeProvider_AdaptiveThinkingUsesOutputConfigEffort(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := []byte(`{
		"model": "claude-opus-4",
		"messages": [{"role": "user", "content": "hi"}],
		"thinking": {"type": "enabled", "budget_tokens": 32000},
		"output_config": {"effort": "low", "foo": "bar"}
	}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{
		BaseURL: "https://api.example.com",
		ModelMapping: map[string]string{
			"claude-opus-4": "claude-opus-5-5",
		},
		ReasoningMapping: map[string]string{
			"claude-opus-4": "high",
		},
	}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}

	var got map[string]interface{}
	if err := json.Unmarshal(reqBody, &got); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	if got["model"] != "claude-opus-5-5" {
		t.Fatalf("model = %v, want claude-opus-5-5; body=%s", got["model"], string(reqBody))
	}
	thinking, ok := got["thinking"].(map[string]interface{})
	if !ok || thinking["type"] != "adaptive" || len(thinking) != 1 {
		t.Fatalf("thinking = %#v, want only type=adaptive; body=%s", got["thinking"], string(reqBody))
	}
	outputConfig, ok := got["output_config"].(map[string]interface{})
	if !ok || outputConfig["effort"] != "high" || outputConfig["foo"] != "bar" {
		t.Fatalf("output_config = %#v, want effort=high and preserve foo; body=%s", got["output_config"], string(reqBody))
	}
}

func TestClaudeProvider_AdaptiveAlwaysOnDoesNotSendDisabledThinking(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := []byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}],"thinking":{"type":"adaptive"},"output_config":{"effort":"high","foo":"bar"}}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{
		BaseURL: "https://api.example.com",
		ReasoningMapping: map[string]string{
			"claude-opus-5-5": "off",
		},
	}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}

	var got map[string]interface{}
	if err := json.Unmarshal(reqBody, &got); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	thinking, ok := got["thinking"].(map[string]interface{})
	if !ok || thinking["type"] != "adaptive" {
		t.Fatalf("thinking = %#v, want adaptive; body=%s", got["thinking"], string(reqBody))
	}
	outputConfig, ok := got["output_config"].(map[string]interface{})
	if !ok || outputConfig["effort"] != "low" || outputConfig["foo"] != "bar" {
		t.Fatalf("output_config = %#v, want effort=low and preserve unrelated fields; body=%s", got["output_config"], string(reqBody))
	}
}

func TestClaudeProvider_UndeclaredThinkingModeInheritsBuiltin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const localModel = "local/qwen4-35b-a3b-q8"
	tests := []struct {
		name         string
		requestModel string
		actualModel  string
		capability   config.UpstreamModelCapability
		effort       string
		thinking     string
		wantThinking map[string]interface{}
		wantEffort   interface{}
	}{
		{
			name:         "空条目按请求模型继承 adaptive",
			requestModel: "claude-opus-5-6",
			actualModel:  localModel,
			effort:       "xhigh",
			thinking:     `"thinking":{"type":"adaptive"},`,
			wantThinking: map[string]interface{}{"type": "adaptive"},
			wantEffort:   "xhigh",
		},
		{
			name:         "客户端未携带 thinking",
			requestModel: "claude-opus-5-6",
			actualModel:  localModel,
			effort:       "xhigh",
			wantThinking: map[string]interface{}{"type": "adaptive"},
			wantEffort:   "xhigh",
		},
		{
			name:         "仅声明上下文窗口的条目同样继承",
			requestModel: "claude-opus-5-6",
			actualModel:  localModel,
			capability:   config.UpstreamModelCapability{ContextWindowTokens: 1048576},
			effort:       "high",
			thinking:     `"thinking":{"type":"adaptive"},`,
			wantThinking: map[string]interface{}{"type": "adaptive"},
			wantEffort:   "high",
		},
		{
			name:         "条目显式声明的模式优先",
			requestModel: "claude-opus-5-6",
			actualModel:  localModel,
			capability:   config.UpstreamModelCapability{ThinkingMode: "thinking"},
			effort:       "high",
			thinking:     `"thinking":{"type":"adaptive"},`,
			wantThinking: map[string]interface{}{"type": "enabled", "effort": "high"},
		},
		{
			name:         "实际模型已登记时不回退到请求模型",
			requestModel: "claude-opus-5-6",
			actualModel:  "deepseek-flash",
			effort:       "max",
			thinking:     `"thinking":{"type":"adaptive"},`,
			wantThinking: map[string]interface{}{"type": "enabled", "effort": "max"},
		},
		{
			name:         "实际模型已登记但无模式时保持原格式",
			requestModel: "claude-opus-5-6",
			actualModel:  "mimo-v2.6-pro",
			effort:       "high",
			thinking:     `"thinking":{"type":"adaptive"},`,
			wantThinking: map[string]interface{}{"type": "enabled", "effort": "high"},
		},
		{
			name:         "off 映射仍可关闭思考",
			requestModel: "claude-opus-5-6",
			actualModel:  localModel,
			effort:       "off",
			thinking:     `"thinking":{"type":"adaptive"},`,
			wantThinking: map[string]interface{}{"type": "disabled"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`{"model":"` + tt.requestModel + `",` + tt.thinking +
				`"output_config":{"effort":"medium","foo":"bar"},"messages":[{"role":"user","content":"hi"}]}`)
			c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
			upstream := &config.UpstreamConfig{
				BaseURL:           "http://127.0.0.1:8000",
				ServiceType:       "claude",
				ModelMapping:      map[string]string{"opus": tt.actualModel},
				ModelCapabilities: map[string]config.UpstreamModelCapability{tt.actualModel: tt.capability},
				ReasoningMapping:  map[string]string{"opus": tt.effort},
			}

			_, reqBody, err := (&ClaudeProvider{}).ConvertToProviderRequest(c, upstream, "sk-ant-test")
			if err != nil {
				t.Fatalf("ConvertToProviderRequest() err = %v", err)
			}

			var got map[string]interface{}
			if err := json.Unmarshal(reqBody, &got); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
			if got["model"] != tt.actualModel {
				t.Fatalf("model = %v, want %s", got["model"], tt.actualModel)
			}
			if !reflect.DeepEqual(got["thinking"], interface{}(tt.wantThinking)) {
				t.Fatalf("thinking = %#v, want %#v; body=%s", got["thinking"], tt.wantThinking, reqBody)
			}
			outputConfig, _ := got["output_config"].(map[string]interface{})
			if outputConfig["effort"] != tt.wantEffort || outputConfig["foo"] != "bar" {
				t.Fatalf("output_config = %#v, want effort=%v and preserve foo; body=%s", outputConfig, tt.wantEffort, reqBody)
			}
		})
	}
}

func TestClaudeProvider_Sonnet55OffUsesBetweenTools(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := []byte(`{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}],"thinking":{"type":"adaptive"},"output_config":{"effort":"high","foo":"bar"}}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{
		BaseURL: "https://api.example.com",
		ReasoningMapping: map[string]string{
			"claude-sonnet-5-5": "off",
		},
	}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}

	var got map[string]interface{}
	if err := json.Unmarshal(reqBody, &got); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	thinking, ok := got["thinking"].(map[string]interface{})
	if !ok || thinking["type"] != "between_tools" || len(thinking) != 1 {
		t.Fatalf("thinking = %#v, want only type=between_tools; body=%s", got["thinking"], string(reqBody))
	}
	outputConfig, ok := got["output_config"].(map[string]interface{})
	if !ok || outputConfig["effort"] != "low" || outputConfig["foo"] != "bar" {
		t.Fatalf("output_config = %#v, want effort=low and preserve foo; body=%s", got["output_config"], string(reqBody))
	}
}

func TestClaudeProvider_AdaptiveThinkingDisablesAtLowEffort(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := []byte(`{"model":"custom-adaptive","messages":[{"role":"user","content":"hi"}],"thinking":{"type":"adaptive"},"output_config":{"effort":"high","foo":"bar"}}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{
		BaseURL: "https://api.example.com",
		ModelCapabilities: map[string]config.UpstreamModelCapability{
			"custom-adaptive": {ThinkingMode: "adaptive", ReasoningEfforts: []string{"low", "high"}},
		},
		ReasoningMapping: map[string]string{
			"custom-adaptive": "off",
		},
	}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}

	var got map[string]interface{}
	if err := json.Unmarshal(reqBody, &got); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	thinking, ok := got["thinking"].(map[string]interface{})
	if !ok || thinking["type"] != "disabled" || len(thinking) != 1 {
		t.Fatalf("thinking = %#v, want only type=disabled; body=%s", got["thinking"], string(reqBody))
	}
	outputConfig, ok := got["output_config"].(map[string]interface{})
	if !ok || outputConfig["effort"] != "low" || outputConfig["foo"] != "bar" {
		t.Fatalf("output_config = %#v, want effort=low and preserve foo; body=%s", got["output_config"], string(reqBody))
	}
}

func TestClaudeProvider_DisablesThinkingForNoneReasoningEffort(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := []byte(`{
		"model": "claude-sonnet-4",
		"messages": [{"role": "user", "content": "hi"}],
		"thinking": {"type": "enabled", "effort": "xhigh", "budget_tokens": 32000},
		"output_config": {"effort": "xhigh", "foo": "bar"}
	}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{
		BaseURL:     "https://api.example.com",
		ServiceType: "claude",
		ReasoningMapping: map[string]string{
			"claude-sonnet-4": "none",
		},
	}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}

	var got map[string]interface{}
	if err := json.Unmarshal(reqBody, &got); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	thinking, ok := got["thinking"].(map[string]interface{})
	if !ok {
		t.Fatalf("thinking = %#v, want object; body=%s", got["thinking"], string(reqBody))
	}
	if thinking["type"] != "disabled" {
		t.Fatalf("thinking = %#v, want type=disabled", thinking)
	}
	if _, exists := thinking["effort"]; exists {
		t.Fatalf("disabled thinking should not keep effort: %#v", thinking)
	}
	if _, exists := thinking["budget_tokens"]; exists {
		t.Fatalf("disabled thinking should not keep budget_tokens: %#v", thinking)
	}
	outputConfig, ok := got["output_config"].(map[string]interface{})
	if !ok {
		t.Fatalf("output_config = %#v, want object; body=%s", got["output_config"], string(reqBody))
	}
	if _, exists := outputConfig["effort"]; exists {
		t.Fatalf("disabled output_config should not keep effort: %#v", outputConfig)
	}
	if outputConfig["foo"] != "bar" {
		t.Fatalf("output_config should keep unrelated fields: %#v", outputConfig)
	}
}

func TestConvertToProviderRequest_PropagatesContext(t *testing.T) {
	gin.SetMode(gin.TestMode)

	key := testContextKey("test-key")
	ctx := context.WithValue(context.Background(), key, "ok")

	t.Run("claude", func(t *testing.T) {
		c := newGinContext(http.MethodPost, "/v1/messages", []byte(`{"model":"claude-3","messages":[]}`), ctx)
		upstream := &config.UpstreamConfig{BaseURL: "https://api.example.com", ServiceType: "claude"}

		p := &ClaudeProvider{}
		req, _, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
		if err != nil {
			t.Fatalf("ConvertToProviderRequest() err = %v", err)
		}
		if got := req.Context().Value(key); got != "ok" {
			t.Fatalf("req.Context().Value(key) = %v, want %v", got, "ok")
		}
	})

	t.Run("openai", func(t *testing.T) {
		c := newGinContext(http.MethodPost, "/v1/messages", []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`), ctx)
		upstream := &config.UpstreamConfig{BaseURL: "https://api.example.com", ServiceType: "openai"}

		p := &OpenAIProvider{}
		req, _, err := p.ConvertToProviderRequest(c, upstream, "sk-test")
		if err != nil {
			t.Fatalf("ConvertToProviderRequest() err = %v", err)
		}
		if got := req.Context().Value(key); got != "ok" {
			t.Fatalf("req.Context().Value(key) = %v, want %v", got, "ok")
		}
	})

	t.Run("gemini", func(t *testing.T) {
		c := newGinContext(http.MethodPost, "/v1/messages", []byte(`{"model":"gemini-2.0-flash","messages":[{"role":"user","content":"hi"}]}`), ctx)
		upstream := &config.UpstreamConfig{BaseURL: "https://api.example.com", ServiceType: "gemini"}

		p := &GeminiProvider{}
		req, _, err := p.ConvertToProviderRequest(c, upstream, "AIza-test")
		if err != nil {
			t.Fatalf("ConvertToProviderRequest() err = %v", err)
		}
		if got := req.Context().Value(key); got != "ok" {
			t.Fatalf("req.Context().Value(key) = %v, want %v", got, "ok")
		}
	})

	t.Run("responses", func(t *testing.T) {
		c := newGinContext(http.MethodPost, "/v1/responses", []byte(`{"model":"gpt-4o","input":"hi"}`), ctx)
		upstream := &config.UpstreamConfig{BaseURL: "https://api.example.com", ServiceType: "responses"}

		p := &ResponsesProvider{}
		req, _, err := p.ConvertToProviderRequest(c, upstream, "sk-test")
		if err != nil {
			t.Fatalf("ConvertToProviderRequest() err = %v", err)
		}
		if got := req.Context().Value(key); got != "ok" {
			t.Fatalf("req.Context().Value(key) = %v, want %v", got, "ok")
		}
	})
}

func TestConvertToProviderRequest_UsesUpdatedRequestBodyBytesContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{"model":"claude-3","messages":[],"metadata":{"user_id":"{\"device_id\":\"abc\"}"}}`)
	normalized := []byte(`{"model":"claude-3","messages":[],"metadata":{"user_id":"user_abc"}}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	c.Set("requestBodyBytes", normalized)
	upstream := &config.UpstreamConfig{BaseURL: "https://api.example.com", ServiceType: "claude"}

	p := &ClaudeProvider{}
	_, reqBody, err := p.ConvertToProviderRequest(c, upstream, "sk-ant-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}
	if string(reqBody) != string(normalized) {
		t.Fatalf("request body = %s, want %s", string(reqBody), string(normalized))
	}
}

func TestOpenAIProvider_ConvertToProviderRequest_MapsMetadataUserID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{"model":"gpt-4o","metadata":{"user_id":"deepseek_user_123"},"messages":[{"role":"user","content":"hi"}]}`)
	c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
	upstream := &config.UpstreamConfig{BaseURL: "https://api.example.com", ServiceType: "openai"}

	p := &OpenAIProvider{}
	req, _, err := p.ConvertToProviderRequest(c, upstream, "sk-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}

	var got map[string]interface{}
	if err := json.NewDecoder(req.Body).Decode(&got); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	if got["user_id"] != "deepseek_user_123" {
		t.Fatalf("user_id = %v, want deepseek_user_123", got["user_id"])
	}
}
