package common

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/providers"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/tidwall/gjson"
)

func TestSendRequestStreamUsageFallback(t *testing.T) {
	const unsupported = `{"error":{"message":"Unrecognized request argument supplied: stream_options"}}`
	const unrelated = `{"error":{"message":"context length exceeded"}}`
	rejectOptions := func(body string) (int, string) {
		if gjson.Get(body, "stream_options").Exists() {
			return http.StatusBadRequest, unsupported
		}
		return http.StatusOK, "ok"
	}
	for _, tc := range []struct {
		name       string
		path       string
		gzip       bool
		respond    func(body string) (int, string)
		models     []string
		wantStatus int
		wantBody   string
		wantSent   []bool // 每次上游调用是否带 stream_options
	}{
		{"resend once then remember", "/v1/chat/completions", false, rejectOptions, []string{"a", "a"}, 200, "ok", []bool{true, false, false}},
		{"compressed error", "/v1/chat/completions", true, rejectOptions, []string{"a"}, 200, "ok", []bool{true, false}},
		{"remembered per model", "/v1/chat/completions", false, rejectOptions, []string{"a", "b"}, 200, "ok", []bool{true, false, true, false}},
		{"unrelated error is not resent", "/v1/chat/completions", false, func(string) (int, string) { return 400, unrelated }, []string{"a"}, 400, unrelated, []bool{true}},
		{"failed resend is not remembered", "/v1/chat/completions", false, func(string) (int, string) { return 400, unsupported }, []string{"a", "a"}, 400, unsupported, []bool{true, false, true, false}},
		{"other endpoints untouched", "/v1/responses", false, func(string) (int, string) { return 400, unsupported }, []string{"a"}, 400, unsupported, []bool{true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent []bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				body := string(raw)
				sent = append(sent, gjson.Get(body, "stream_options").Exists())
				if r.Header.Get("Authorization") != "Bearer key" || gjson.Get(body, "seed").Raw != "9007199254740993" {
					t.Errorf("request changed: auth=%q body=%s", r.Header.Get("Authorization"), body)
				}
				status, text := tc.respond(body)
				if tc.gzip && status != http.StatusOK {
					var buf bytes.Buffer
					zw := gzip.NewWriter(&buf)
					_, _ = zw.Write([]byte(text))
					_ = zw.Close()
					w.Header().Set("Content-Encoding", "gzip")
					text = buf.String()
				}
				w.WriteHeader(status)
				_, _ = io.WriteString(w, text)
			}))
			defer server.Close()
			for _, model := range tc.models {
				body := `{"model":"` + model + `","seed":9007199254740993,"stream":true,"stream_options":{"include_usage":true}}`
				req, err := http.NewRequest(http.MethodPost, server.URL+tc.path, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer key")
				resp, err := SendRequest(req, &config.UpstreamConfig{BaseURL: server.URL}, config.NewEnvConfig(), true, "Messages")
				if err != nil {
					t.Fatal(err)
				}
				got, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != tc.wantStatus || string(got) != tc.wantBody {
					t.Fatalf("status=%d body=%s", resp.StatusCode, got)
				}
			}
			if !reflect.DeepEqual(sent, tc.wantSent) {
				t.Fatalf("stream_options per call = %v, want %v", sent, tc.wantSent)
			}
		})
	}
}

// 客户端口径改为不含缓存后，内部统计的输入与缓存计数保持不变，不得重复扣除。
func TestOpenAIProviderUsageMetricsExcludeCacheOnce(t *testing.T) {
	usage := annotatePromptTokensTotalForProvider(&providers.OpenAIProvider{}, &types.Usage{InputTokens: 18256, OutputTokens: 100, CacheReadInputTokens: 46000})
	if got := metrics.ExtractUsageTokens(usage); got.Input != 18256 || got.CacheRead != 46000 || got.Output != 100 {
		t.Fatalf("usage tokens = %+v", got)
	}
}
