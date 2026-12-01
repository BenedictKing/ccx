package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

// 紧凑形态，便于断言上游正文中 schema 字节原样出现；大整数用于检查精度不丢失。
const testStructuredSchema = `{"type":"object","properties":{"title":{"type":"string","format":"date"},"n":{"type":"integer","maximum":9007199254740993}},"required":["title"],"additionalProperties":false}`

func TestMessagesStructuredOutput_ConvertedForAllUpstreams(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreams := []struct {
		name        string
		serviceType string
		provider    Provider
		// extract 返回上游正文中承载结构化输出的对象，缺失时返回 nil
		extract func(body map[string]interface{}) map[string]interface{}
		// verify 校验除 schema 以外的类型字段
		verify func(t *testing.T, carrier map[string]interface{})
	}{
		{
			name:        "chat",
			serviceType: "openai",
			provider:    &OpenAIProvider{},
			extract: func(body map[string]interface{}) map[string]interface{} {
				rf, _ := body["response_format"].(map[string]interface{})
				return rf
			},
			verify: func(t *testing.T, rf map[string]interface{}) {
				js, _ := rf["json_schema"].(map[string]interface{})
				if rf["type"] != "json_schema" || js["name"] != structuredOutputName || js["schema"] == nil {
					t.Fatalf("response_format = %#v", rf)
				}
				if _, ok := js["strict"]; ok {
					t.Fatalf("strict 不应设置: %#v", js)
				}
			},
		},
		{
			name:        "responses",
			serviceType: "responses",
			provider:    &ResponsesProvider{},
			extract: func(body map[string]interface{}) map[string]interface{} {
				text, _ := body["text"].(map[string]interface{})
				format, _ := text["format"].(map[string]interface{})
				return format
			},
			verify: func(t *testing.T, format map[string]interface{}) {
				if format["type"] != "json_schema" || format["name"] != structuredOutputName || format["schema"] == nil {
					t.Fatalf("text.format = %#v", format)
				}
			},
		},
		{
			name:        "gemini",
			serviceType: "gemini",
			provider:    &GeminiProvider{},
			extract: func(body map[string]interface{}) map[string]interface{} {
				gen, _ := body["generationConfig"].(map[string]interface{})
				if gen == nil || gen["responseJsonSchema"] == nil {
					return nil
				}
				return gen
			},
			verify: func(t *testing.T, gen map[string]interface{}) {
				if gen["responseMimeType"] != "application/json" {
					t.Fatalf("responseMimeType = %v", gen["responseMimeType"])
				}
				if _, ok := gen["responseSchema"]; ok {
					t.Fatalf("不应写入 OpenAPI 子集 responseSchema: %#v", gen)
				}
			},
		},
	}

	const otherSchema = `{"type":"object","properties":{"legacy":{"type":"string"}}}`
	cases := []struct {
		name       string
		extra      string
		wantSchema string // 空表示不应产生结构化输出字段
	}{
		{name: "ga_output_config", extra: `"output_config":{"effort":"high","format":{"type":"json_schema","schema":` + testStructuredSchema + `}}`, wantSchema: testStructuredSchema},
		{name: "legacy_output_format", extra: `"output_format":{"type":"json_schema","schema":` + testStructuredSchema + `}`, wantSchema: testStructuredSchema},
		{name: "ga_wins_over_legacy", extra: `"output_config":{"format":{"type":"json_schema","schema":` + testStructuredSchema + `}},"output_format":{"type":"json_schema","schema":` + otherSchema + `}`, wantSchema: testStructuredSchema},
		{name: "null_ga_falls_back_to_legacy", extra: `"output_config":{"format":null},"output_format":{"type":"json_schema","schema":` + testStructuredSchema + `}`, wantSchema: testStructuredSchema},
		{name: "effort_only", extra: `"output_config":{"effort":"high"}`},
		{name: "unsupported_type", extra: `"output_config":{"format":{"type":"text"}}`},
		{name: "schema_not_object", extra: `"output_format":{"type":"json_schema","schema":"oops"}`},
		{name: "malformed_format_not_fatal", extra: `"output_config":{"format":"json"}`},
	}

	for _, up := range upstreams {
		for _, tc := range cases {
			for _, stream := range []bool{false, true} {
				name := up.name + "/" + tc.name
				if stream {
					name += "/stream"
				}
				t.Run(name, func(t *testing.T) {
					streamJSON := "false"
					if stream {
						streamJSON = "true"
					}
					body := `{"model":"m","max_tokens":64,"stream":` + streamJSON + `,"messages":[{"role":"user","content":"hi"}],` + tc.extra + `}`
					c := newGinContext(http.MethodPost, "/v1/messages", []byte(body), context.Background())
					upstream := &config.UpstreamConfig{BaseURL: "https://api.example.com", ServiceType: up.serviceType}

					req, _, err := up.provider.ConvertToProviderRequest(c, upstream, "sk-test")
					if err != nil {
						t.Fatalf("ConvertToProviderRequest() err = %v", err)
					}
					raw, err := io.ReadAll(req.Body)
					if err != nil {
						t.Fatalf("read body: %v", err)
					}
					var got map[string]interface{}
					if err := json.Unmarshal(raw, &got); err != nil {
						t.Fatalf("decode body: %v", err)
					}

					carrier := up.extract(got)
					if tc.wantSchema == "" {
						if carrier != nil {
							t.Fatalf("不应产生结构化输出字段: %s", raw)
						}
						return
					}
					if carrier == nil {
						t.Fatalf("缺少结构化输出字段: %s", raw)
					}
					up.verify(t, carrier)
					if !bytes.Contains(raw, []byte(tc.wantSchema)) {
						t.Fatalf("schema 未原样保留:\nwant %s\ngot  %s", tc.wantSchema, raw)
					}
				})
			}
		}
	}
}
