package messages

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/tidwall/gjson"
)

// newStreamUsageUpstream 模拟 llama-server：只有请求带 include_usage 才在流末尾返回用量；
// reject 为 true 时模拟不接受该参数的上游。
func newStreamUsageUpstream(t *testing.T, reject bool, calls *int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		body, _ := io.ReadAll(r.Body)
		options := gjson.GetBytes(body, "stream_options")
		if reject && options.Exists() {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"Unknown parameter: stream_options","type":"invalid_request_error"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello there\"},\"finish_reason\":null}],\"usage\":null}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":null}\n\n")
		if options.Get("include_usage").Bool() {
			fmt.Fprint(w, "data: {\"id\":\"c1\",\"choices\":[],\"usage\":{\"prompt_tokens\":64256,\"completion_tokens\":100,\"total_tokens\":64356,\"prompt_tokens_details\":{\"cached_tokens\":46000}}}\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)
	return server
}

func TestMessagesChatUpstreamStreamUsage(t *testing.T) {
	const request = `{"model":"qwen","stream":true,"max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`
	t.Run("real usage", func(t *testing.T) {
		calls := 0
		server := newStreamUsageUpstream(t, false, &calls)
		router, _, _ := newMessagesStreamErrorRouter(t, config.UpstreamConfig{Name: "usage", ServiceType: "openai", BaseURL: server.URL, Status: "active", APIKeys: []string{"sk-a"}})
		w := performMessagesHandlerRequest(t, router, request)
		if w.Code != http.StatusOK || calls != 1 {
			t.Fatalf("status=%d calls=%d body=%s", w.Code, calls, w.Body)
		}
		for _, line := range strings.Split(w.Body.String(), "\n") {
			event := gjson.Parse(strings.TrimPrefix(line, "data: "))
			if event.Get("type").String() != "message_delta" {
				continue
			}
			usage := event.Get("usage")
			if usage.Get("input_tokens").Int() != 18256 || usage.Get("cache_read_input_tokens").Int() != 46000 || usage.Get("output_tokens").Int() != 100 {
				t.Fatalf("usage = %s", usage.Raw)
			}
			return
		}
		t.Fatalf("message_delta missing: %s", w.Body)
	})
	t.Run("rejected parameter", func(t *testing.T) {
		calls := 0
		server := newStreamUsageUpstream(t, true, &calls)
		router, _, _ := newMessagesStreamErrorRouter(t, config.UpstreamConfig{Name: "usage", ServiceType: "openai", BaseURL: server.URL, Status: "active", APIKeys: []string{"sk-a"}})
		for _, wantCalls := range []int{2, 3} {
			w := performMessagesHandlerRequest(t, router, request)
			if w.Code != http.StatusOK || calls != wantCalls || !strings.Contains(w.Body.String(), "hello there") {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, calls, w.Body)
			}
		}
	})
}

// Chat 与 Responses 上游的输入总量包含缓存；Claude 客户端和内部统计都只能扣除一次。
func TestMessagesInputTokensExcludeCacheRead(t *testing.T) {
	bodies := map[string]string{
		"openai/false":    `{"choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":64256,"completion_tokens":100,"prompt_tokens_details":{"cached_tokens":46000}}}`,
		"openai/true":     "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":64256,\"completion_tokens\":100,\"prompt_tokens_details\":{\"cached_tokens\":46000}}}\n\ndata: [DONE]\n\n",
		"responses/false": `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":64256,"output_tokens":100,"input_tokens_details":{"cached_tokens":46000}}}`,
		"responses/true":  "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":64256,\"output_tokens\":100,\"input_tokens_details\":{\"cached_tokens\":46000}}}}\n\n",
	}
	for _, service := range []string{"openai", "responses"} {
		for _, stream := range []bool{false, true} {
			name := fmt.Sprintf("%s/%t", service, stream)
			t.Run(name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
					}
					fmt.Fprint(w, bodies[name])
				}))
				defer server.Close()
				router, _, sch := newMessagesStreamErrorRouter(t, config.UpstreamConfig{Name: "usage", ServiceType: service, BaseURL: server.URL, Status: "active", APIKeys: []string{"sk-a"}})
				w := performMessagesHandlerRequest(t, router, fmt.Sprintf(`{"model":"gpt-test","stream":%t,"max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`, stream))
				if w.Code != http.StatusOK {
					t.Fatalf("status=%d body=%s", w.Code, w.Body)
				}
				usage := gjson.Get(w.Body.String(), "usage")
				if stream {
					for _, line := range strings.Split(w.Body.String(), "\n") {
						if event := gjson.Parse(strings.TrimPrefix(line, "data: ")); event.Get("type").String() == "message_delta" {
							usage = event.Get("usage")
						}
					}
				}
				if usage.Get("input_tokens").Int() != 18256 || usage.Get("cache_read_input_tokens").Int() != 46000 || usage.Get("output_tokens").Int() != 100 {
					t.Fatalf("client usage = %s", usage.Raw)
				}
				var input, cacheRead int64
				for _, point := range sch.GetMessagesMetricsManager().GetKeyHistoricalStats(server.URL, "sk-a", service, time.Hour, time.Hour) {
					input += point.InputTokens
					cacheRead += point.CacheReadInputTokens
				}
				if input != 18256 || cacheRead != 46000 {
					t.Fatalf("metrics input=%d cacheRead=%d", input, cacheRead)
				}
			})
		}
	}
}
