package common

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/providers"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/gin-gonic/gin"
)

const inBandLongText = "The quick brown fox jumps over the lazy dog while the server keeps streaming a fairly long answer to the client."

func openAIChatDelta(text string) string {
	return "data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"created\":0,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"" + text + "\"}}]}\n\n"
}

// 流内错误对象按与非流式上游错误相同的词汇表分类，且三类都保留原始 JSON/原文。
func TestClassifyUpstreamStreamDataError(t *testing.T) {
	tests := []struct {
		name      string
		rawJSON   string
		wantBlack string
		wantCode  string
		wantRaw   bool
	}{
		{
			name:      "OpenAI 认证码拉黑",
			rawJSON:   `{"error":{"message":"Incorrect API key provided: sk-wrong","type":"invalid_request_error","code":"invalid_api_key"}}`,
			wantBlack: "authentication_error",
		},
		{
			name:      "余额不足拉黑",
			rawJSON:   `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota"}}`,
			wantBlack: "insufficient_balance",
		},
		{
			name:     "请求侧确定性错误终态",
			rawJSON:  `{"error":{"message":"This model's maximum context length is 8192 tokens","type":"invalid_request_error","code":"context_length_exceeded"}}`,
			wantCode: "context_length_exceeded",
		},
		{
			name:     "其余上游错误可 failover 并保留原文",
			rawJSON:  `{"error":{"message":"The upstream service exploded mid-flight","type":"server_error","code":null}}`,
			wantCode: "",
			wantRaw:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClassifyUpstreamStreamDataError(providers.NewUpstreamStreamError(tt.rawJSON))
			switch {
			case tt.wantBlack != "":
				var blErr *ErrBlacklistKey
				if !errors.As(got, &blErr) || blErr.Reason != tt.wantBlack {
					t.Fatalf("got %#v, want ErrBlacklistKey(%s)", got, tt.wantBlack)
				}
			case tt.wantCode != "":
				var rejected *UpstreamRequestRejectedError
				if !errors.As(got, &rejected) || rejected.Code != tt.wantCode {
					t.Fatalf("got %#v, want UpstreamRequestRejectedError(%s)", got, tt.wantCode)
				}
				if !strings.Contains(rejected.Message, "maximum context length is 8192 tokens") {
					t.Fatalf("请求侧错误应保留原文, message = %q", rejected.Message)
				}
				if errors.Is(got, ErrEmptyStreamResponse) {
					t.Fatal("请求侧确定性错误不得进入 failover 家族")
				}
			default:
				var dataErr *UpstreamStreamDataError
				if !errors.As(got, &dataErr) {
					t.Fatalf("got %#v, want UpstreamStreamDataError", got)
				}
				if !errors.Is(got, ErrEmptyStreamResponse) {
					t.Fatal("普通流内错误应匹配 ErrEmptyStreamResponse 以便 failover")
				}
				if dataErr.RawJSON != tt.rawJSON {
					t.Fatalf("RawJSON = %q, want 原始 JSON %q", dataErr.RawJSON, tt.rawJSON)
				}
			}
		})
	}

	// 非流内错误原样返回
	plain := errors.New("read: connection reset by peer")
	if got := ClassifyUpstreamStreamDataError(plain); got != plain {
		t.Fatalf("非流内错误应原样返回, got %v", got)
	}
}

// 普通流内错误不做“短空响应”同 Key 重试：上游已明确返回错误对象，重试只会得到同样结果。
func TestShortEmptyResponseRetrySkipsStreamDataError(t *testing.T) {
	dataErr := &UpstreamStreamDataError{RawJSON: `{"error":{"message":"boom","type":"server_error"}}`}
	if shouldRetryShortEmptyResponse(scheduler.ChannelKindMessages, dataErr) {
		t.Fatal("流内错误对象不应触发短空响应同 Key 重试")
	}
	if !shouldRetryShortEmptyResponse(scheduler.ChannelKindMessages, ErrEmptyStreamResponse) {
		t.Fatal("真正的空响应应保留既有短空响应重试")
	}
}

// eventChan 关闭与 errChan 错误同时就绪时，预检必须取回流内错误，不能判成空响应。
func TestPreflightStreamEventsRecoversInBandErrorOnChannelClose(t *testing.T) {
	raw := `{"error":{"message":"Invalid API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`
	for i := 0; i < 200; i++ {
		eventChan := make(chan string)
		errChan := make(chan error, 1)
		errChan <- providers.NewUpstreamStreamError(raw)
		close(eventChan)

		result := PreflightStreamEvents(eventChan, errChan, StreamPreflightTimeouts{})
		if result.IsEmpty || !result.HasError {
			t.Fatalf("第 %d 次：流内错误被当成空响应 (isEmpty=%t hasError=%t)", i, result.IsEmpty, result.HasError)
		}
		var streamErr *providers.UpstreamStreamError
		if !errors.As(result.Error, &streamErr) || streamErr.RawJSON != raw {
			t.Fatalf("第 %d 次：预检错误应保留原始流内错误, got %v", i, result.Error)
		}
	}
}

// commitSignalWriter 在首次写客户端时发信号，用于确定性地构造“提交后上游才返回错误对象”。
type commitSignalWriter struct {
	gin.ResponseWriter
	once   sync.Once
	commit chan struct{}
}

func (w *commitSignalWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.commit) })
	return w.ResponseWriter.Write(p)
}

// 提交后上游返回错误对象：客户端收到保留原文的 Claude 风格 error 事件，请求按失败返回。
func TestHandleStreamResponseInBandErrorAfterCommitKeepsOriginalError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"m","stream":true}`))
	signalWriter := &commitSignalWriter{ResponseWriter: c.Writer, commit: make(chan struct{})}
	c.Writer = signalWriter

	reader, pipeWriter := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       reader,
	}
	go func() {
		defer pipeWriter.Close()
		_, _ = io.WriteString(pipeWriter, openAIChatDelta(inBandLongText))
		_, _ = io.WriteString(pipeWriter, openAIChatDelta(" second part of the answer"))
		// 等到客户端确实已收到内容（Header 已提交）再返回错误对象
		<-signalWriter.commit
		_, _ = io.WriteString(pipeWriter, "data: {\"error\":{\"message\":\"upstream failed after partial output\",\"type\":\"server_error\"}}\n\n")
	}()

	_, err := HandleStreamResponse(c, resp, &providers.OpenAIProvider{}, &config.EnvConfig{}, time.Now(),
		// 预检需两个内容事件才放行：保证两段正文都在提交前交付，错误对象确定性地发生在提交后。
		&config.UpstreamConfig{ServiceType: "openai"}, []byte(`{"model":"m","stream":true}`), "m",
		StreamPreflightTimeouts{FirstContentTimeoutMs: 5000, InactivityTimeoutMs: 2000})
	if err == nil {
		t.Fatal("提交后的流内错误必须作为失败返回，不能记为成功")
	}
	var streamErr *providers.UpstreamStreamError
	if !errors.As(err, &streamErr) {
		t.Fatalf("应返回携带原文的流内错误, got %v", err)
	}

	body := recorder.Body.String()
	if !strings.Contains(body, "second part of the answer") {
		t.Fatalf("已收到的内容应原样保留, body = %s", body)
	}
	if strings.Contains(body, "message_stop") {
		t.Fatalf("上游失败后不应补正常终态, body = %s", body)
	}
	if !strings.Contains(body, `"type":"server_error"`) || !strings.Contains(body, "upstream failed after partial output") {
		t.Fatalf("error 事件应透传上游原始 type/message, body = %s", body)
	}
	if strings.Count(body, `"type":"error"`) != 1 {
		t.Fatalf("应写出且只写出一个 error 事件, body = %s", body)
	}
}

// Messages 入口所有候选都因流内错误失败：最终错误体为 Claude 风格并保留原文。
func TestAllKeysFailedRendersMessagesStreamErrorInClaudeStyle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	lastErr := &UpstreamStreamDataError{RawJSON: `{"error":{"message":"The upstream service exploded mid-flight","type":"server_error"}}`}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	HandleAllKeysFailed(c, false, nil, lastErr, "Messages")
	var payload struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("错误体应为 JSON: %v, body = %s", err, w.Body.String())
	}
	if w.Code < 500 || payload.Type != "error" || payload.Error.Type != "server_error" || payload.Error.Message != "The upstream service exploded mid-flight" {
		t.Fatalf("应返回 Claude 风格且保留原文的错误体: status=%d payload=%+v", w.Code, payload)
	}

	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	HandleAllChannelsFailed(c2, false, nil, &ErrBlacklistKey{Reason: "authentication_error", Message: "Invalid API key provided"}, "Messages")
	if w2.Code < 500 || !strings.Contains(w2.Body.String(), `"type":"authentication_error"`) || !strings.Contains(w2.Body.String(), "Invalid API key provided") {
		t.Fatalf("拉黑类流内错误同样保留原文: status=%d body=%s", w2.Code, w2.Body.String())
	}

	// 非流内错误与模糊模式保持既有错误体
	w3 := httptest.NewRecorder()
	c3, _ := gin.CreateTestContext(w3)
	HandleAllKeysFailed(c3, false, nil, errors.New("dial tcp: connection refused"), "Messages")
	if !strings.Contains(w3.Body.String(), "API密钥都不可用") {
		t.Fatalf("非流内错误应沿用既有错误体, body = %s", w3.Body.String())
	}
	w4 := httptest.NewRecorder()
	c4, _ := gin.CreateTestContext(w4)
	HandleAllKeysFailed(c4, true, nil, lastErr, "Messages")
	if strings.Contains(w4.Body.String(), "exploded mid-flight") {
		t.Fatalf("模糊模式不应透传上游原文, body = %s", w4.Body.String())
	}
}

func TestBuildStreamErrorEventKeepsUpstreamDetail(t *testing.T) {
	event := BuildStreamErrorEvent(providers.NewUpstreamStreamError(`{"error":{"message":"quota exhausted for this stream","type":"insufficient_quota"}}`))
	if !strings.Contains(event, `"type":"insufficient_quota"`) || !strings.Contains(event, "quota exhausted for this stream") {
		t.Fatalf("error 事件应透传上游 type/message, got %s", event)
	}
	if strings.Contains(event, "Stream processing error") {
		t.Fatalf("不应再把上游原文包装成通用流处理错误, got %s", event)
	}
	// 非流内错误沿用既有文案
	if got := BuildStreamErrorEvent(ErrStreamPostCommitStalled); !strings.Contains(got, "stream_error") {
		t.Fatalf("断流错误应保持 stream_error 类型, got %s", got)
	}
}

// Gemini 错误对象没有 type 字段，只有数值 code 与 status：按 status 归入同一词汇表。
// 改前 UNAUTHENTICATED / PERMISSION_DENIED 在文案未命中时不会拉黑 Key，最终错误体 type 退化为数值 code。
func TestClassifyUpstreamStreamDataError_GeminiStatus(t *testing.T) {
	tests := []struct {
		name      string
		rawJSON   string
		wantBlack string
		wantType  string
	}{
		{
			name:      "UNAUTHENTICATED 按认证类拉黑",
			rawJSON:   `{"error":{"code":401,"message":"Request had invalid authentication credentials.","status":"UNAUTHENTICATED"}}`,
			wantBlack: "authentication_error",
			wantType:  "authentication_error",
		},
		{
			name:      "PERMISSION_DENIED 按权限类拉黑",
			rawJSON:   `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`,
			wantBlack: "permission_error",
			wantType:  "permission_error",
		},
		{
			name:      "RESOURCE_EXHAUSTED 的配额文案按余额类拉黑",
			rawJSON:   `{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing details.","status":"RESOURCE_EXHAUSTED"}}`,
			wantBlack: "insufficient_balance",
			wantType:  "insufficient_balance",
		},
		{
			name:     "INVALID_ARGUMENT 不按状态名终态，仍可 failover",
			rawJSON:  `{"error":{"code":400,"message":"Request contains an invalid argument.","status":"INVALID_ARGUMENT"}}`,
			wantType: "INVALID_ARGUMENT",
		},
		{
			name:     "UNAVAILABLE 可 failover，错误体 type 使用 status",
			rawJSON:  `{"error":{"code":503,"message":"The service is currently unavailable.","status":"UNAVAILABLE"}}`,
			wantType: "UNAVAILABLE",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClassifyUpstreamStreamDataError(providers.NewUpstreamStreamError(tt.rawJSON))
			if tt.wantBlack != "" {
				var blErr *ErrBlacklistKey
				if !errors.As(got, &blErr) || blErr.Reason != tt.wantBlack {
					t.Fatalf("got %#v, want ErrBlacklistKey(%s)", got, tt.wantBlack)
				}
			} else {
				var dataErr *UpstreamStreamDataError
				if !errors.As(got, &dataErr) || !errors.Is(got, ErrEmptyStreamResponse) {
					t.Fatalf("got %#v, want 可 failover 的 UpstreamStreamDataError", got)
				}
			}
			errType, message, ok := upstreamStreamErrorDetail(got)
			if !ok || errType != tt.wantType {
				t.Fatalf("upstreamStreamErrorDetail type = %q (ok=%v)，期望 %q", errType, ok, tt.wantType)
			}
			if message == "" || strings.HasPrefix(message, "{") {
				t.Fatalf("错误体 message 应为上游原始 message，got %q", message)
			}
		})
	}
}
