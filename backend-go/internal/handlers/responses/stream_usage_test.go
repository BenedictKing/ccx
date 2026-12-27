package responses

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestResponsesChatUpstreamStreamUsage(t *testing.T) {
	const request = `{"model":"qwen","stream":true,"store":false,"input":"hi"}`
	for _, reject := range []bool{false, true} {
		t.Run(fmt.Sprintf("reject=%t", reject), func(t *testing.T) {
			calls := 0
			server := newStreamUsageUpstream(t, reject, &calls)
			router := newResponsesTestRouter(t, config.UpstreamConfig{BaseURL: server.URL, APIKeys: []string{"key"}, ServiceType: "openai"}, nil)
			w := performResponsesHandlerRequest(t, router, request)
			wantCalls := 1
			if reject {
				wantCalls = 2
			}
			if w.Code != http.StatusOK || calls != wantCalls || !strings.Contains(w.Body.String(), "hello there") {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, calls, w.Body)
			}
			for _, line := range strings.Split(w.Body.String(), "\n") {
				event := gjson.Parse(strings.TrimPrefix(line, "data: "))
				if event.Get("type").String() != "response.completed" {
					continue
				}
				usage := event.Get("response.usage")
				if !reject && (usage.Get("input_tokens").Int() != 64256 || usage.Get("input_tokens_details.cached_tokens").Int() != 46000 || usage.Get("total_tokens").Int() != 64356) {
					t.Fatalf("usage = %s", usage.Raw)
				}
				return
			}
			t.Fatalf("response.completed missing: %s", w.Body)
		})
	}
}
