package converters

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/types"
)

func TestUnmarshalJSONPreserveNumbers(t *testing.T) {
	const raw = `{"tool":{"input":{"id":9007199254740993,"ratio":1.25}},"usage":{"input_tokens":17}}`
	var value map[string]interface{}
	if err := UnmarshalJSONPreserveNumbers([]byte(raw), &value); err != nil {
		t.Fatalf("UnmarshalJSONPreserveNumbers() err = %v", err)
	}

	tool := value["tool"].(map[string]interface{})
	input := tool["input"].(map[string]interface{})
	id, ok := input["id"].(json.Number)
	if !ok || id.String() != "9007199254740993" {
		t.Fatalf("id = %#v, want json.Number(9007199254740993)", input["id"])
	}
	ratio, ok := input["ratio"].(json.Number)
	if !ok || ratio.String() != "1.25" {
		t.Fatalf("ratio = %#v, want json.Number(1.25)", input["ratio"])
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal() err = %v", err)
	}
	if got := string(encoded); !strings.Contains(got, `"id":9007199254740993`) || strings.Contains(got, "9007199254740992") {
		t.Fatalf("large integer changed after round trip: %s", got)
	}
}

func TestUnmarshalJSONPreserveNumbersRejectsTrailingValues(t *testing.T) {
	for _, raw := range []string{`{"a":1} {"b":2}`, `{"a":1}x`, `{"a":1},`} {
		var value map[string]interface{}
		if err := UnmarshalJSONPreserveNumbers([]byte(raw), &value); err == nil {
			t.Fatalf("UnmarshalJSONPreserveNumbers(%q) err = nil, want trailing-value error", raw)
		}
	}
}

func TestJSONNumericReaders(t *testing.T) {
	tests := []struct {
		name      string
		value     interface{}
		wantInt   int
		wantFloat float64
	}{
		{name: "大整数", value: json.Number("9007199254740993"), wantInt: 9007199254740993},
		{name: "普通解码整数", value: float64(17), wantInt: 17, wantFloat: 17},
		{name: "小数取浮点", value: json.Number("1.25"), wantInt: 1, wantFloat: 1.25},
		{name: "指数取整数", value: json.Number("1e3"), wantInt: 1000, wantFloat: 1000},
		{name: "内部整数", value: int64(23), wantInt: 23, wantFloat: 23},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotInt, ok := JSONInt(tt.value)
			if !ok || gotInt != tt.wantInt {
				t.Fatalf("JSONInt(%#v) = %d, %v; want %d, true", tt.value, gotInt, ok, tt.wantInt)
			}
			if tt.wantFloat != 0 {
				gotFloat, ok := JSONFloat64(tt.value)
				if !ok || gotFloat != tt.wantFloat {
					t.Fatalf("JSONFloat64(%#v) = %v, %v; want %v, true", tt.value, gotFloat, ok, tt.wantFloat)
				}
			}
		})
	}

	for _, invalid := range []interface{}{"17", true, nil, json.Number("invalid")} {
		if got, ok := JSONInt(invalid); ok {
			t.Fatalf("JSONInt(%#v) = %d, true; want false", invalid, got)
		}
		if got, ok := JSONFloat64(invalid); ok {
			t.Fatalf("JSONFloat64(%#v) = %v, true; want false", invalid, got)
		}
	}
}

func TestGJSONCrossProtocolValuesPreserveLargeIntegers(t *testing.T) {
	tests := []struct {
		name string
		run  func() []byte
	}{
		{
			name: "Chat 转 Responses",
			run: func() []byte {
				return ConvertChatRequestToResponsesRequest([]byte(`{
					"model":"gpt-5",
					"messages":[{"role":"user","content":"hi"}],
					"tools":[{"type":"function","function":{"name":"emit","parameters":{"type":"object","properties":{"id":{"type":"integer","x-max":9007199254740993}}}}}],
					"reasoning":{"effort":"high","x-id":9007199254740993}
				}`))
			},
		},
		{
			name: "Responses 转 Chat",
			run: func() []byte {
				return ConvertResponsesToOpenAIChatRequest("gpt-5", []byte(`{
					"input":"hi",
					"tools":[{"type":"function","name":"emit","parameters":{"type":"object","properties":{"id":{"type":"integer","x-max":9007199254740993}}}}],
					"tool_choice":{"type":"function","x-id":9007199254740993}
				}`), false)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := string(tt.run())
			if !strings.Contains(got, "9007199254740993") || strings.Contains(got, "9007199254740992") {
				t.Fatalf("gjson 跨协议转换丢失大整数: %s", got)
			}
		})
	}
}

func TestJSONToMapKeepsUsageAndToolNumbersReadable(t *testing.T) {
	response, err := JSONToMap([]byte(`{
		"choices":[{"message":{"tool_calls":[{"id":"call_1","function":{"name":"emit","arguments":"{\"id\":9007199254740993}"}}]}}],
		"usage":{"prompt_tokens":100,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":80}}
	}`))
	if err != nil {
		t.Fatalf("JSONToMap() err = %v", err)
	}

	converted, err := OpenAIChatResponseToResponses(response, "")
	if err != nil {
		t.Fatalf("OpenAIChatResponseToResponses() err = %v", err)
	}
	if converted.Usage.InputTokens != 20 || converted.Usage.OutputTokens != 5 || converted.Usage.InputTokensDetails.CachedTokens != 80 {
		t.Fatalf("usage after UseNumber = %+v, want uncached input=20 output=5 cached=80", converted.Usage)
	}
	if converted.Output[0].Arguments != `{"id":9007199254740993}` {
		t.Fatalf("tool arguments = %q, want unchanged large integer", converted.Output[0].Arguments)
	}
}

func TestResponsesToClaudeToolArgumentsPreserveLargeInteger(t *testing.T) {
	messages, _, err := ResponsesToClaudeMessages(&session.Session{}, []interface{}{
		map[string]interface{}{
			"type":      "function_call",
			"call_id":   "call_1",
			"name":      "emit",
			"arguments": `{"id":9007199254740993}`,
		},
	}, "")
	if err != nil {
		t.Fatalf("ResponsesToClaudeMessages() err = %v", err)
	}

	content := messages[0].Content.([]types.ClaudeContent)
	input, ok := content[0].Input.(map[string]interface{})
	if !ok {
		t.Fatalf("tool input = %T, want map", content[0].Input)
	}
	id, ok := input["id"].(json.Number)
	if !ok || id.String() != "9007199254740993" {
		t.Fatalf("tool input id = %#v, want preserved json.Number", input["id"])
	}
}
