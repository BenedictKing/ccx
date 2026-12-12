package gemini

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/BenedictKing/ccx/internal/config"
)

// invalidBodyFixture 构造非 JSON 的上游响应体，使前 100 字节的切点落在多字节字符中间：
// "<script>" 占 8 字节，其后每个汉字 3 字节，第 100 字节切在第 31 个汉字内。
func invalidBodyFixture() string {
	return "<script>" + strings.Repeat("余额不足请充值后重试", 20)
}

// invalidBodyPrefix 是前 100 字节预览的期望值：ASCII 头部加上 30 个完整汉字。
func invalidBodyPrefix() string {
	return "<script>" + string([]rune(strings.Repeat("余额不足请充值后重试", 20))[:30])
}

// captureInvalidBodyLogs 把标准日志重定向到缓冲区，供断言响应体预览日志。
func captureInvalidBodyLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	oldWriter := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() {
		log.SetOutput(oldWriter)
	})
	return &buf
}

// invalidBodyLogLine 返回首条包含 tag 的日志行。
func invalidBodyLogLine(t *testing.T, logs *bytes.Buffer, tag string) string {
	t.Helper()
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, tag) {
			return line
		}
	}
	t.Fatalf("未找到包含 %s 的日志行，日志输出：\n%s", tag, logs.String())
	return ""
}

// TestGeminiInvalidBodyLogKeepsWholeCharacters 覆盖四种上游类型的响应体解析失败分支。
func TestGeminiInvalidBodyLogKeepsWholeCharacters(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(invalidBodyFixture()))
	}))
	defer upstream.Close()

	for _, serviceType := range []string{"gemini", "claude", "openai", "responses"} {
		t.Run(serviceType, func(t *testing.T) {
			logs := captureInvalidBodyLogs(t)
			router := newGeminiTestRouter(t, config.UpstreamConfig{
				Name:        serviceType,
				BaseURL:     upstream.URL,
				APIKeys:     []string{"sk-test"},
				ServiceType: serviceType,
				Status:      "active",
			})
			performGeminiHandlerRequest(t, router, "gemini-2.0-flash", `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`)

			line := invalidBodyLogLine(t, logs, "[Gemini-InvalidBody]")
			if !utf8.ValidString(line) {
				t.Fatalf("[Gemini-InvalidBody] 日志含被切断的 UTF-8 字符: %q", line)
			}
			if want := "body前100字节: " + invalidBodyPrefix(); !strings.HasSuffix(line, want) {
				t.Fatalf("[Gemini-InvalidBody] 日志预览不符，want %s, 日志: %s", want, line)
			}
		})
	}
}
