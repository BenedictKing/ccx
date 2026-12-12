package messages

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

// invalidBodyText 是响应体夹具中的中文部分：每个汉字 3 字节，共 600 字节。
func invalidBodyText() []rune {
	return []rune(strings.Repeat("余额不足请充值后重试", 20))
}

// invalidBodyFixture 构造非 JSON 的上游响应体，使各预览切点都落在多字节字符中间：
// "<script>" 占 8 字节，其后第 100、300 字节都切在汉字内；
// "¥" 占 2 字节且其后恰好 299 字节，后 300 字节的起点落在 "¥" 中间。
func invalidBodyFixture() string {
	return "<script>" + string(invalidBodyText()) + "¥" + invalidBodySuffix()
}

// invalidBodySuffix 是后 300 字节预览的期望值：从 "¥" 之后开始的 299 字节。
func invalidBodySuffix() string {
	return strings.Repeat("文", 99) + "ab"
}

// invalidBodyPrefix 是前 limit 字节预览的期望值：ASCII 头部加上完整汉字。
func invalidBodyPrefix(limit int) string {
	return "<script>" + string(invalidBodyText()[:(limit-len("<script>"))/3])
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

func TestMessagesInvalidBodyLogKeepsWholeCharacters(t *testing.T) {
	logs := captureInvalidBodyLogs(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(invalidBodyFixture()))
	}))
	defer upstream.Close()

	router := newMessagesTestRouter(t, config.UpstreamConfig{
		Name:        "invalid-body",
		BaseURL:     upstream.URL,
		APIKeys:     []string{"sk-test"},
		ServiceType: "claude",
		Status:      "active",
	})
	performMessagesHandlerRequest(t, router, `{"model":"claude-3-5-sonnet","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)

	line := invalidBodyLogLine(t, logs, "[Messages-InvalidBody]")
	if !utf8.ValidString(line) {
		t.Fatalf("[Messages-InvalidBody] 日志含被切断的 UTF-8 字符: %q", line)
	}
	if want := fmt.Sprintf("body前100字节=%q", invalidBodyPrefix(100)); !strings.Contains(line, want) {
		t.Fatalf("[Messages-InvalidBody] 日志前缀预览不符，want %s, 日志: %s", want, line)
	}
	if want := fmt.Sprintf("body后300字节=%q", invalidBodySuffix()); !strings.Contains(line, want) {
		t.Fatalf("[Messages-InvalidBody] 日志后缀预览不符，want %s, 日志: %s", want, line)
	}
}

func TestMessagesProtocolDebugLogKeepsWholeCharacters(t *testing.T) {
	logs := captureInvalidBodyLogs(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
	envCfg := &config.EnvConfig{Env: "development", LogLevel: "debug", EnableResponseLogs: true}

	logNormalProtocolDebug(c, resp, []byte(invalidBodyFixture()), envCfg)

	line := invalidBodyLogLine(t, logs, "[Messages-Protocol-Debug] stream=false")
	if !utf8.ValidString(line) {
		t.Fatalf("[Messages-Protocol-Debug] 日志含被切断的 UTF-8 字符: %q", line)
	}
	if want := fmt.Sprintf("body前300字节=%q", invalidBodyPrefix(300)); !strings.Contains(line, want) {
		t.Fatalf("[Messages-Protocol-Debug] 日志前缀预览不符，want %s, 日志: %s", want, line)
	}
	if want := fmt.Sprintf("body后300字节=%q", invalidBodySuffix()); !strings.Contains(line, want) {
		t.Fatalf("[Messages-Protocol-Debug] 日志后缀预览不符，want %s, 日志: %s", want, line)
	}
}
