package messages

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

// 无参工具调用不得被判成空响应重试，也不得在已有文本后静默丢失。
func TestMessagesToolCallWithEmptyArguments(t *testing.T) {
	const text = `data: {"choices":[{"delta":{"content":"Let me check the current project files for you now."}}]}` + "\n\n"
	const tool = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"list_files","arguments":""}}]}}]}` + "\n\n"
	const finish = `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\n"
	for _, tc := range []struct {
		name, service string
		stream        bool
		body, want    string
	}{
		{"chat stream", "openai", true, tool + finish, `"partial_json":"{}"`},
		{"chat stream after text", "openai", true, text + tool + finish, `"partial_json":"{}"`},
		{"chat", "openai", false, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"list_files","arguments":""}}]},"finish_reason":"tool_calls"}]}`, `"input":{}`},
		{"responses", "responses", false, `{"status":"completed","output":[{"type":"function_call","call_id":"call_1","name":"list_files","arguments":""}]}`, `"input":{}`},
	} {
		for _, fuzzy := range []bool{false, true} {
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
					Name: "empty-tool-arguments", ServiceType: tc.service, BaseURL: upstream.URL, Status: "active",
					APIKeys: []string{"sk-test-a", "sk-test-b"},
				})
				if err := cm.SetFuzzyModeEnabled(fuzzy); err != nil {
					t.Fatal(err)
				}
				w := performMessagesHandlerRequest(t, router, fmt.Sprintf(`{"model":"gpt-4o","stream":%t,"max_tokens":150,"messages":[{"role":"user","content":"List files"}],"tools":[{"name":"list_files","input_schema":{"type":"object"}}]}`, tc.stream))
				if w.Code != http.StatusOK || calls.Load() != 1 {
					t.Fatalf("status=%d calls=%d body=%s", w.Code, calls.Load(), w.Body)
				}
				for _, want := range []string{`"type":"tool_use"`, `"name":"list_files"`, `"stop_reason":"tool_use"`, tc.want} {
					if !strings.Contains(w.Body.String(), want) {
						t.Fatalf("missing %s: %s", want, w.Body)
					}
				}
			})
		}
	}
}
