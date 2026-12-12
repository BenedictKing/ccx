package messages

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/types"
)

func TestMessagesRefusalDoesNotRetry(t *testing.T) {
	const item = `{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"fixture refusal"}]}`
	const response = `{"status":"completed","output":[` + item + `]}`
	const completed = `data: {"type":"response.completed","response":` + response + "}\n\n"
	const filtered = `{"status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[]}`
	for _, tc := range []struct {
		name, service string
		stream        bool
		body, want    string
	}{
		{"chat", "openai", false, `{"choices":[{"message":{"role":"assistant","content":null,"refusal":"fixture refusal"},"finish_reason":"stop"}]}`, "fixture refusal"},
		{"chat stream", "openai", true, `data: {"choices":[{"delta":{"refusal":"fixture "}}]}

data: {"choices":[{"delta":{"refusal":"refusal"}}]}

data: {"choices":[{"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`, "fixture refusal"},
		{"responses", "responses", false, response, "fixture refusal"},
		{"responses stream", "responses", true, `data: {"type":"response.refusal.delta","delta":"fixture ","output_index":0,"content_index":0}

data: {"type":"response.refusal.done","refusal":"fixture refusal","output_index":0,"content_index":0}

data: {"type":"response.output_item.done","output_index":0,"item":` + item + "}\n\n" + completed, "fixture refusal"},
		{"responses snapshot", "responses", true, completed, "fixture refusal"},
		{"responses distinct parts", "responses", true, `data: {"type":"response.output_item.done","output_index":1,"item":` + item + `}

data: {"type":"response.refusal.done","output_index":1,"content_index":1,"refusal":" again"}

data: {"type":"response.completed","response":{"status":"completed"}}

`, "fixture refusal again"},
		{"chat filtered", "openai", false, `{"choices":[{"message":{"content":null},"finish_reason":"content_filter"}]}`, ""},
		{"chat filtered stream", "openai", true, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"content_filter\"}]}\n\n", ""},
		{"responses filtered", "responses", false, filtered, ""},
		{"responses filtered stream", "responses", true, `data: {"type":"response.incomplete","response":` + filtered + "}\n\n", ""},
	} {
		for _, fuzzy := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/fuzzy=%t", tc.name, fuzzy), func(t *testing.T) {
				var calls atomic.Int32
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					if tc.stream {
						w.Header().Set("Content-Type", "text/event-stream")
					}
					fmt.Fprint(w, tc.body)
				}))
				defer upstream.Close()
				router, cm, _ := newMessagesStreamErrorRouter(t, config.UpstreamConfig{
					Name: "refusal", ServiceType: tc.service, BaseURL: upstream.URL, Status: "active",
					APIKeys: []string{"sk-test-a", "sk-test-b"},
				})
				if err := cm.SetFuzzyModeEnabled(fuzzy); err != nil {
					t.Fatal(err)
				}
				body := fmt.Sprintf(`{"model":"gpt-4o","stream":%t,"max_tokens":150,"messages":[{"role":"user","content":"Title"}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"title":{"type":"string"}},"required":["title"],"additionalProperties":false}}}}`, tc.stream)
				w := performMessagesHandlerRequest(t, router, body)
				if w.Code != http.StatusOK || calls.Load() != 1 {
					t.Fatalf("status=%d calls=%d body=%s", w.Code, calls.Load(), w.Body)
				}
				var text, reason string
				if tc.stream {
					for _, line := range strings.Split(w.Body.String(), "\n") {
						if data, ok := strings.CutPrefix(line, "data: "); ok {
							var event struct {
								Delta struct {
									Text       string
									StopReason string `json:"stop_reason"`
								}
							}
							if err := json.Unmarshal([]byte(data), &event); err != nil {
								t.Fatal(err)
							}
							text += event.Delta.Text
							reason += event.Delta.StopReason
						}
					}
					for _, name := range []string{"message_start", "message_stop"} {
						if strings.Count(w.Body.String(), "event: "+name) != 1 {
							t.Fatalf("expected one %s: %s", name, w.Body)
						}
					}
				} else {
					var message types.ClaudeResponse
					if err := json.Unmarshal(w.Body.Bytes(), &message); err != nil {
						t.Fatal(err)
					}
					for _, part := range message.Content {
						text += part.Text
					}
					reason = message.StopReason
				}
				if text != tc.want || reason != "refusal" {
					t.Fatalf("text=%q reason=%q body=%s", text, reason, w.Body)
				}
			})
		}
	}
}
