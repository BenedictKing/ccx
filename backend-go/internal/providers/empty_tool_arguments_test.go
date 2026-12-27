package providers

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/types"
)

func TestOpenAIProvider_HandleStreamResponse_PendingToolCalls(t *testing.T) {
	chunk := func(toolCalls, finishReason string) string {
		return `data: {"id":"c","model":"m","choices":[{"index":0,"delta":{"tool_calls":[` + toolCalls + `]},"finish_reason":` + finishReason + `}]}`
	}
	arguments := func(value string) string {
		encoded, _ := json.Marshal(value)
		return `{"index":0,"function":{"arguments":` + string(encoded) + `}}`
	}
	const start = `{"index":0,"id":"call_1","type":"function","function":{"name":"list_files","arguments":""}}`
	const withoutIDs = `{"index":0,"function":{"name":"first","arguments":""}},{"index":1,"function":{"name":"second","arguments":""}}`

	tests := []struct {
		name       string
		chunks     []string
		wantTools  []string
		wantInputs []string
		wantStop   string
	}{
		{"空参数以 tool_calls 结束", []string{chunk(start, "null"), chunk("", `"tool_calls"`)}, []string{"list_files"}, []string{"{}"}, "tool_use"},
		{"空参数以 stop 结束", []string{chunk(start, "null"), chunk("", `"stop"`)}, []string{"list_files"}, []string{"{}"}, "tool_use"},
		{"空白参数", []string{chunk(start, "null"), chunk(arguments("  "), "null"), chunk("", `"tool_calls"`)}, []string{"list_files"}, []string{"{}"}, "tool_use"},
		{"null 参数", []string{chunk(start, "null"), chunk(arguments("null"), "null"), chunk("", `"tool_calls"`)}, []string{"list_files"}, []string{"{}"}, "tool_use"},
		{"空字符串 finish_reason 不提前补发", []string{chunk(start, `""`), chunk(arguments(`{"path":`), `""`), chunk(arguments(`"a"}`), `""`), chunk("", `"tool_calls"`)}, []string{"list_files"}, []string{`{"path":"a"}`}, "tool_use"},
		{"多个调用缺少 id", []string{chunk(withoutIDs, "null"), chunk("", `"tool_calls"`)}, []string{"first", "second"}, []string{"{}", "{}"}, "tool_use"},
		{"不合法参数原样下发", []string{chunk(start, "null"), chunk(arguments(`{"path":a}`), "null"), chunk("", `"tool_calls"`)}, []string{"list_files"}, []string{`{"path":a}`}, "tool_use"},
		{"长度截断不补发", []string{chunk(start, "null"), chunk(arguments(`{"path":"a`), "null"), chunk("", `"length"`)}, nil, nil, "max_tokens"},
		{"内容过滤不补发", []string{chunk(start, "null"), chunk("", `"content_filter"`)}, nil, nil, "refusal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := strings.Join(append(tt.chunks, "data: [DONE]", ""), "\n")
			eventChan, _, err := (&OpenAIProvider{}).HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
			if err != nil {
				t.Fatalf("HandleStreamResponse returned error: %v", err)
			}

			var tools, inputs []string
			stop, ids, nextIndex := "", map[string]bool{}, 0
			for _, event := range collectStreamEvents(eventChan) {
				_, data, _ := strings.Cut(event, "data: ")
				var payload struct {
					Type         string `json:"type"`
					Index        int    `json:"index"`
					ContentBlock struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"content_block"`
					Delta struct {
						PartialJSON string `json:"partial_json"`
						StopReason  string `json:"stop_reason"`
					} `json:"delta"`
				}
				if err := json.Unmarshal([]byte(data), &payload); err != nil {
					t.Fatalf("invalid event %q: %v", event, err)
				}
				switch payload.Type {
				case "content_block_start":
					if payload.Index != nextIndex {
						t.Fatalf("block index = %d, want %d", payload.Index, nextIndex)
					}
					nextIndex++
					if id := payload.ContentBlock.ID; id == "" || ids[id] {
						t.Fatalf("tool id %q is empty or duplicated", id)
					}
					ids[payload.ContentBlock.ID] = true
					tools = append(tools, payload.ContentBlock.Name)
				case "content_block_delta":
					inputs = append(inputs, payload.Delta.PartialJSON)
				case "message_delta":
					stop = payload.Delta.StopReason
				}
			}
			if !reflect.DeepEqual(tools, tt.wantTools) || !reflect.DeepEqual(inputs, tt.wantInputs) || stop != tt.wantStop {
				t.Fatalf("tools=%q inputs=%q stop=%q, want tools=%q inputs=%q stop=%q", tools, inputs, stop, tt.wantTools, tt.wantInputs, tt.wantStop)
			}
		})
	}
}

func TestConvertToClaudeResponse_ToolArguments(t *testing.T) {
	providers := []struct {
		name     string
		provider Provider
		body     string
	}{
		{"chat", &OpenAIProvider{}, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"list_files","arguments":%s}}]},"finish_reason":"tool_calls"}]}`},
		{"responses", &ResponsesProvider{}, `{"status":"completed","output":[{"type":"function_call","call_id":"call_1","name":"list_files","arguments":%s}]}`},
	}
	tests := []struct {
		name, arguments, want string
	}{
		{"空字符串", ``, `{}`},
		{"空白", `  `, `{}`},
		{"null", `null`, `{}`},
		{"空对象", `{}`, `{}`},
		{"普通参数", `{"path":"a"}`, `{"path":"a"}`},
		{"不合法参数保留原文", `{"path":a}`, `"{\"path\":a}"`},
	}
	for _, p := range providers {
		for _, tt := range tests {
			t.Run(p.name+"/"+tt.name, func(t *testing.T) {
				encoded, _ := json.Marshal(tt.arguments)
				resp, err := p.provider.ConvertToClaudeResponse(&types.ProviderResponse{StatusCode: 200, Body: []byte(fmt.Sprintf(p.body, encoded))})
				if err != nil {
					t.Fatalf("ConvertToClaudeResponse returned error: %v", err)
				}
				if len(resp.Content) != 1 || resp.Content[0].Type != "tool_use" {
					t.Fatalf("unexpected content: %+v", resp.Content)
				}
				got, _ := json.Marshal(resp.Content[0].Input)
				if string(got) != tt.want {
					t.Fatalf("input = %s, want %s", got, tt.want)
				}
			})
		}
	}
}
