package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/types"
)

const testLargeJSONInteger = "9007199254740993"

func assertLargeJSONInteger(t *testing.T, data []byte) {
	t.Helper()
	if !strings.Contains(string(data), testLargeJSONInteger) || strings.Contains(string(data), "9007199254740992") {
		t.Fatalf("大整数未原样保留: %s", data)
	}
}

func TestMessagesCrossProtocolRequestsPreserveLargeToolInteger(t *testing.T) {
	body := []byte(`{
		"model":"gpt-5",
		"max_tokens":321,
		"temperature":0.25,
		"messages":[
			{"role":"user","content":"hi"},
			{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"emit","input":{"id":9007199254740993,"nested":{"big":9007199254740993}}}]}
		]
	}`)

	for _, serviceType := range []string{"openai", "gemini"} {
		t.Run(serviceType, func(t *testing.T) {
			c := newGinContext(http.MethodPost, "/v1/messages", body, context.Background())
			upstream := &config.UpstreamConfig{BaseURL: "https://api.example.com", ServiceType: serviceType}
			var req *http.Request
			var err error
			if serviceType == "openai" {
				req, _, err = (&OpenAIProvider{}).ConvertToProviderRequest(c, upstream, "sk-test")
			} else {
				req, _, err = (&GeminiProvider{}).ConvertToProviderRequest(c, upstream, "sk-test")
			}
			if err != nil {
				t.Fatalf("ConvertToProviderRequest() err = %v", err)
			}
			encoded, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("读取上游请求失败: %v", err)
			}
			assertLargeJSONInteger(t, encoded)
		})
	}
}

func TestResponsesCrossProtocolRoundTripPreservesLargeNumbers(t *testing.T) {
	body := []byte(`{
		"model":"gpt-5",
		"input":[
			{"type":"function_call","call_id":"call_1","name":"emit","arguments":"{\"id\":9007199254740993}"},
			{"type":"function_call_output","call_id":"call_1","output":{"result":9007199254740993}}
		],
		"tools":[{"type":"function","name":"emit","parameters":{"type":"object","properties":{"id":{"type":"integer","x-max":9007199254740993}}}}]
	}`)
	rawTools := extractRawToolsFromRequest(body)
	parameters := rawTools[0].(map[string]interface{})["parameters"].(map[string]interface{})
	properties := parameters["properties"].(map[string]interface{})
	idSchema := properties["id"].(map[string]interface{})
	if number, ok := idSchema["x-max"].(json.Number); !ok || number.String() != testLargeJSONInteger {
		t.Fatalf("原始工具 schema 解码后精度丢失: %#v", idSchema["x-max"])
	}

	c := newGinContext(http.MethodPost, "/v1/responses", body, context.Background())
	provider := &ResponsesProvider{}
	req, _, err := provider.ConvertToProviderRequest(c, &config.UpstreamConfig{
		BaseURL: "https://api.example.com", ServiceType: "openai",
	}, "sk-test")
	if err != nil {
		t.Fatalf("ConvertToProviderRequest() err = %v", err)
	}
	encoded, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("读取上游请求失败: %v", err)
	}
	assertLargeJSONInteger(t, encoded)

	converted, err := provider.ConvertToResponsesResponse(&types.ProviderResponse{Body: []byte(`{
		"choices":[{"message":{"tool_calls":[{"id":"call_1","function":{"name":"emit","arguments":"{\"id\":9007199254740993}"}}]}}],
		"usage":{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":80}}
	}`)}, "openai", "")
	if err != nil {
		t.Fatalf("ConvertToResponsesResponse() err = %v", err)
	}
	if converted.Output[0].Arguments != `{"id":9007199254740993}` {
		t.Fatalf("工具参数往返后改变: %s", converted.Output[0].Arguments)
	}
	if converted.Usage.InputTokens != 20 || converted.Usage.OutputTokens != 5 || converted.Usage.InputTokensDetails.CachedTokens != 80 {
		t.Fatalf("UseNumber 后 usage 读取错误: %+v", converted.Usage)
	}
}

func TestCrossProtocolResponsesPreserveLargeToolIntegerAndUsage(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		convert       func(*types.ProviderResponse) (*types.ClaudeResponse, error)
		wantInput     int
		wantOutput    int
		wantCacheRead int
	}{
		{
			name: "openai",
			body: `{"choices":[{"message":{"tool_calls":[{"id":"call_1","function":{"name":"emit","arguments":"{\"id\":9007199254740993}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":5,"prompt_cache_hit_tokens":80}}`,
			convert: func(resp *types.ProviderResponse) (*types.ClaudeResponse, error) {
				return (&OpenAIProvider{}).ConvertToClaudeResponse(resp)
			},
			wantInput: 100, wantOutput: 5, wantCacheRead: 80,
		},
		{
			name: "gemini",
			body: `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"emit","args":{"id":9007199254740993}}}]}}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":5}}`,
			convert: func(resp *types.ProviderResponse) (*types.ClaudeResponse, error) {
				return (&GeminiProvider{}).ConvertToClaudeResponse(resp)
			},
			wantInput: 100, wantOutput: 5,
		},
		{
			name: "responses",
			body: `{"output":[{"type":"function_call","call_id":"call_1","name":"emit","arguments":"{\"id\":9007199254740993}"}],"usage":{"input_tokens":100,"output_tokens":5,"cache_read_input_tokens":80}}`,
			convert: func(resp *types.ProviderResponse) (*types.ClaudeResponse, error) {
				return (&ResponsesProvider{}).ConvertToClaudeResponse(resp)
			},
			wantInput: 100, wantOutput: 5, wantCacheRead: 80,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, err := tt.convert(&types.ProviderResponse{Body: []byte(tt.body)})
			if err != nil {
				t.Fatalf("ConvertToClaudeResponse() err = %v", err)
			}
			if response.Usage == nil || response.Usage.InputTokens != tt.wantInput || response.Usage.OutputTokens != tt.wantOutput || response.Usage.CacheReadInputTokens != tt.wantCacheRead {
				t.Fatalf("UseNumber 后 usage 读取错误: %+v", response.Usage)
			}

			var input map[string]interface{}
			for _, block := range response.Content {
				if block.Type == "tool_use" {
					input, _ = block.Input.(map[string]interface{})
					break
				}
			}
			id, ok := input["id"].(json.Number)
			if !ok || id.String() != testLargeJSONInteger {
				t.Fatalf("工具参数大整数 = %#v，期望 json.Number(%s)", input["id"], testLargeJSONInteger)
			}
			encoded, err := json.Marshal(response)
			if err != nil {
				t.Fatalf("json.Marshal() err = %v", err)
			}
			assertLargeJSONInteger(t, encoded)
		})
	}
}

func TestCrossProtocolStreamPreservesLargeToolIntegerAndUsage(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		events     func(string) (<-chan string, <-chan error, error)
		wantInput  int
		wantOutput int
	}{
		{
			name: "openai",
			body: "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"name\":\"emit\",\"arguments\":\"{\\\"id\\\":9007199254740993}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":5,\"prompt_cache_hit_tokens\":80}}\n",
			events: func(body string) (<-chan string, <-chan error, error) {
				return (&OpenAIProvider{}).HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
			},
			wantInput: 100, wantOutput: 5,
		},
		{
			name: "gemini",
			body: "data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":{\"name\":\"emit\",\"args\":{\"id\":9007199254740993}}}]}}]}\n" +
				"data: {\"usageMetadata\":{\"promptTokenCount\":100,\"candidatesTokenCount\":5}}\n",
			events: func(body string) (<-chan string, <-chan error, error) {
				return (&GeminiProvider{}).HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
			},
			wantInput: 100, wantOutput: 5,
		},
		{
			name: "responses",
			body: "event: response.output_item.done\n" +
				"data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"emit\",\"arguments\":\"{\\\"id\\\":9007199254740993}\"}}\n\n" +
				"event: response.completed\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":100,\"output_tokens\":5}}}\n\n",
			events: func(body string) (<-chan string, <-chan error, error) {
				return (&ResponsesProvider{}).HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
			},
			wantInput: 100, wantOutput: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eventChan, errChan, err := tt.events(tt.body)
			if err != nil {
				t.Fatalf("HandleStreamResponse() err = %v", err)
			}
			events := collectStreamEvents(eventChan)
			select {
			case streamErr := <-errChan:
				if streamErr != nil {
					t.Fatalf("unexpected stream error: %v", streamErr)
				}
			default:
			}
			assertLargeJSONInteger(t, []byte(strings.Join(events, "\n")))
			usage := extractMessageDelta(t, events)["usage"].(map[string]interface{})
			if int(usage["input_tokens"].(float64)) != tt.wantInput || int(usage["output_tokens"].(float64)) != tt.wantOutput {
				t.Fatalf("UseNumber 后流式 usage 读取错误: %#v", usage)
			}
		})
	}
}

func TestResponsesCrossProtocolNumericFieldsRemainUnchanged(t *testing.T) {
	tests := []struct {
		name        string
		serviceType string
		maxKey      string
		topPKey     string
	}{
		{name: "openai", serviceType: "openai", maxKey: "max_tokens", topPKey: "top_p"},
		{name: "claude", serviceType: "claude", maxKey: "max_tokens", topPKey: "top_p"},
		{name: "gemini", serviceType: "gemini", maxKey: "maxOutputTokens", topPKey: "topP"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newGinContext(http.MethodPost, "/v1/responses", []byte(`{"model":"gpt-5","input":"hi","max_output_tokens":768,"temperature":0.35,"top_p":0.75}`), context.Background())
			req, _, err := (&ResponsesProvider{}).ConvertToProviderRequest(c, &config.UpstreamConfig{
				BaseURL: "https://api.example.com", ServiceType: tt.serviceType,
			}, "sk-test")
			if err != nil {
				t.Fatalf("ConvertToProviderRequest() err = %v", err)
			}
			var body map[string]interface{}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
			if tt.serviceType == "gemini" {
				body = body["generationConfig"].(map[string]interface{})
			}
			if body[tt.maxKey] != float64(768) || body["temperature"] != 0.35 || body[tt.topPKey] != 0.75 {
				t.Fatalf("数值字段转换结果变化: %#v", body)
			}
		})
	}
}
