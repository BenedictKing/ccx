package responses

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/converters"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/providers"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/BenedictKing/ccx/internal/warmup"
	"github.com/gin-gonic/gin"
)

const nativeStreamContent = "event: response.created\n" +
	"data: {\"type\":\"response.created\",\"sequence_number\":0,\"response\":{\"id\":\"resp_outcome\",\"object\":\"response\",\"created_at\":0,\"status\":\"in_progress\",\"background\":false,\"error\":null}}\n\n" +
	"event: response.output_text.delta\n" +
	"data: {\"type\":\"response.output_text.delta\",\"sequence_number\":1,\"output_index\":0,\"content_index\":0,\"delta\":\"hello world\"}\n\n" +
	"event: response.output_text.delta\n" +
	"data: {\"type\":\"response.output_text.delta\",\"sequence_number\":2,\"output_index\":0,\"content_index\":0,\"delta\":\"more text\"}\n\n"

const chatStreamContent = "data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"created\":0,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello world\"}}]}\n\n" +
	"data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"created\":0,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"more text\"}}]}\n\n"

// runStreamOutcome 用 io.Pipe 模拟上游流，驱动 handleStreamSuccess。
func runStreamOutcome(t *testing.T, upstreamType string, ctx context.Context, streamFn func(w *io.PipeWriter)) (string, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5","stream":true}`)).WithContext(ctx)

	reader, writer := io.Pipe()
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       reader,
	}
	go func() { streamFn(writer) }()

	originalReq := &types.ResponsesRequest{Model: "gpt-5", Input: "hello", Stream: true}
	_, err := handleStreamSuccess(
		c, resp, upstreamType,
		&config.EnvConfig{LogLevel: "info"},
		nil,
		time.Now(),
		originalReq,
		[]byte(`{"model":"gpt-5","stream":true}`),
		common.StreamPreflightTimeouts{FirstContentTimeoutMs: 5000, InactivityTimeoutMs: 3000},
		false,
	)
	return w.Body.String(), err
}

func TestHandleStreamSuccess_MidStreamFailureOutcomes(t *testing.T) {
	tests := []struct {
		name            string
		upstreamType    string
		streamFn        func(w *io.PipeWriter)
		wantFailedCount int
		wantContains    []string
		wantNotContains []string
	}{
		{
			name:            "上游 response.failed 事件不补终态",
			upstreamType:    "responses",
			wantFailedCount: 1,
			streamFn: func(w *io.PipeWriter) {
				_, _ = io.WriteString(w, nativeStreamContent)
				_, _ = io.WriteString(w, "event: response.failed\ndata: {\"type\":\"response.failed\",\"sequence_number\":3,\"response\":{\"id\":\"resp_outcome\",\"status\":\"failed\",\"error\":{\"code\":\"server_error\",\"message\":\"upstream broke\"}}}\n\n")
				_ = w.Close()
			},
			wantContains:    []string{"upstream broke"},
			wantNotContains: []string{"response.completed"},
		},
		{
			name:            "上游 error 事件后补一个 response.failed",
			upstreamType:    "responses",
			wantFailedCount: 1,
			streamFn: func(w *io.PipeWriter) {
				_, _ = io.WriteString(w, nativeStreamContent)
				_, _ = io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"server_error\",\"message\":\"upstream error event\"}}\n\n")
				_ = w.Close()
			},
			wantContains:    []string{"response.failed", "upstream error event"},
			wantNotContains: []string{"response.completed"},
		},
		{
			name:            "读流出错中断不补发 completed",
			upstreamType:    "responses",
			wantFailedCount: 1,
			streamFn: func(w *io.PipeWriter) {
				_, _ = io.WriteString(w, nativeStreamContent)
				_ = w.CloseWithError(errors.New("unexpected EOF"))
			},
			wantContains:    []string{"response.failed", "unexpected EOF"},
			wantNotContains: []string{"response.completed"},
		},
		{
			name:            "原生透传正常 EOF 但缺少终态按失败处理",
			upstreamType:    "responses",
			wantFailedCount: 1,
			streamFn: func(w *io.PipeWriter) {
				_, _ = io.WriteString(w, nativeStreamContent)
				_ = w.Close()
			},
			wantContains:    []string{"response.failed", "ended without a terminal event"},
			wantNotContains: []string{"response.completed"},
		},
		{
			name:            "转换路径上游错误对象后不再因 [DONE] 合成 completed",
			upstreamType:    "openai",
			wantFailedCount: 1,
			streamFn: func(w *io.PipeWriter) {
				_, _ = io.WriteString(w, chatStreamContent)
				_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"quota exhausted for this stream\",\"type\":\"server_error\",\"code\":\"server_error\"}}\n\n")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
				_ = w.Close()
			},
			wantContains:    []string{"response.failed", "quota exhausted for this stream"},
			wantNotContains: []string{"response.completed"},
		},
		{
			name:            "转换路径正常 EOF 缺 [DONE] 仍补发 completed",
			upstreamType:    "openai",
			wantFailedCount: 0,
			streamFn: func(w *io.PipeWriter) {
				_, _ = io.WriteString(w, chatStreamContent)
				_ = w.Close()
			},
			wantContains: []string{"response.completed"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := runStreamOutcome(t, tt.upstreamType, context.Background(), tt.streamFn)
			if tt.wantFailedCount > 0 {
				if err == nil {
					t.Fatalf("失败流必须返回错误给调用方（避免记为成功），实际输出:\n%s", body)
				}
			} else if err != nil {
				t.Fatalf("正常结束的流不应报错, err = %v, 输出:\n%s", err, body)
			}
			if got := strings.Count(body, `"type":"response.failed"`); got != tt.wantFailedCount {
				t.Fatalf("response.failed 事件数 = %d, want %d, 输出:\n%s", got, tt.wantFailedCount, body)
			}
			for _, part := range tt.wantContains {
				if !strings.Contains(body, part) {
					t.Fatalf("输出应包含 %q, 实际:\n%s", part, body)
				}
			}
			for _, part := range tt.wantNotContains {
				if strings.Contains(body, part) {
					t.Fatalf("输出不应包含 %q, 实际:\n%s", part, body)
				}
			}
		})
	}
}

// 客户端在终态事件写出前断开：按取消返回，不记成功，也不补写终态。
func TestHandleStreamSuccess_ClientDisconnectBeforeTerminalIsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body, err := runStreamOutcome(t, "responses", ctx, func(w *io.PipeWriter) {
		_, _ = io.WriteString(w, nativeStreamContent)
		// 客户端在终态前断开：net/http 取消请求上下文，上游随后正常结束
		cancel()
		_ = w.Close()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("客户端断开应返回 context.Canceled, got %v, 输出:\n%s", err, body)
	}
	if strings.Contains(body, "response.completed") {
		t.Fatalf("客户端已断开不应再补发 completed, 输出:\n%s", body)
	}
	if strings.Contains(body, `"type":"response.failed"`) {
		t.Fatalf("客户端已断开不应再补写终态, 输出:\n%s", body)
	}
}

// 终态已完整交付后客户端断开（读流以 context canceled 结束）仍记成功。
func TestHandleStreamSuccess_ClientDisconnectAfterTerminalKeepsSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5","stream":true}`)).WithContext(ctx)

	reader, writer := io.Pipe()
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}
	go func() {
		_, _ = io.WriteString(writer, nativeStreamContent)
		_, _ = io.WriteString(writer, "event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":3,\"response\":{\"id\":\"resp_outcome\",\"status\":\"completed\",\"output\":[]},\"usage\":{\"input_tokens\":3,\"output_tokens\":4}}\n\n")
		cancel()
		_ = writer.Close()
	}()

	_, err := handleStreamSuccess(
		c, resp, "responses", &config.EnvConfig{LogLevel: "info"}, nil, time.Now(),
		&types.ResponsesRequest{Model: "gpt-5", Input: "hello", Stream: true},
		[]byte(`{"model":"gpt-5","stream":true}`),
		common.StreamPreflightTimeouts{FirstContentTimeoutMs: 5000, InactivityTimeoutMs: 3000}, false,
	)
	if err != nil {
		t.Fatalf("终态已交付后客户端断开不应记失败, err = %v, 输出:\n%s", err, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "response.completed") {
		t.Fatalf("应包含上游 completed 事件, 输出:\n%s", w.Body.String())
	}
}

type streamOutcomeMetrics struct {
	requests int64
	success  int64
	failure  int64
}

// commitSignalWriter 在首次写客户端（SSE Header 之后的第一个事件）时发信号。
type commitSignalWriter struct {
	gin.ResponseWriter
	once   sync.Once
	commit chan struct{}
}

func (w *commitSignalWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.commit) })
	return w.ResponseWriter.Write(p)
}

// 端到端：经 failover 执行器验证失败/取消的记账口径，而非只看 handler 返回值。
// cancelOnCommit=true 时，在首个事件写给客户端之后才取消请求上下文，确保取消发生在提交后。
func runResponsesStreamViaFailover(t *testing.T, upstreamHandler http.HandlerFunc, cancelOnCommit bool) (*httptest.ResponseRecorder, error, streamOutcomeMetrics, *config.ConfigManager) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	upstream := httptest.NewServer(upstreamHandler)
	t.Cleanup(upstream.Close)

	cfgManager := setupResponsesTestConfigManager(t, []config.UpstreamConfig{{
		Name: "outcome", BaseURL: upstream.URL, ServiceType: "responses", Status: "active",
		APIKeys: []string{"sk-outcome"},
	}})
	responsesMetrics := metrics.NewMetricsManager()
	t.Cleanup(responsesMetrics.Stop)
	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager, metrics.NewMetricsManager(), responsesMetrics, metrics.NewMetricsManager(),
		metrics.NewMetricsManager(), metrics.NewMetricsManager(), session.NewTraceAffinityManager(), nil,
	)
	envCfg := &config.EnvConfig{LogLevel: "info"}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	ctx := context.Background()
	if cancelOnCommit {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		t.Cleanup(cancel)
		signalWriter := &commitSignalWriter{ResponseWriter: c.Writer, commit: make(chan struct{})}
		c.Writer = signalWriter
		go func() {
			<-signalWriter.commit
			cancel()
		}()
	}
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5","stream":true}`)).WithContext(ctx)

	reqBody := []byte(`{"model":"gpt-5","input":"hello","stream":true}`)
	cfg := cfgManager.GetConfig()
	upstreamCfg := &cfg.ResponsesUpstream[0]
	metricsManager := channelScheduler.GetResponsesMetricsManager()
	sessionManager := session.NewSessionManager(time.Hour, 10, 1000)

	handled, _, _, _, _, lastErr := common.TryUpstreamWithAllKeys(
		c, envCfg, cfgManager, channelScheduler, scheduler.ChannelKindResponses, "Responses", metricsManager,
		upstreamCfg,
		[]warmup.URLLatencyResult{{URL: upstream.URL, OriginalIdx: 0}},
		reqBody, nil, true,
		cfgManager.GetNextResponsesAPIKey,
		func(c *gin.Context, upstreamCopy *config.UpstreamConfig, apiKey string) (*http.Request, error) {
			req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstreamCopy.BaseURL, strings.NewReader(string(reqBody)))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+apiKey)
			return req, nil
		},
		nil, nil, nil,
		func(c *gin.Context, resp *http.Response, upstreamCopy *config.UpstreamConfig, apiKey string, actualRequestBody []byte) (*types.Usage, error) {
			timeouts := common.ResolveStreamPreflightTimeouts(upstreamCopy, metricsManager.GetCircuitBreakerConfig())
			return handleSuccess(c, resp, &providers.ResponsesProvider{SessionManager: sessionManager}, upstreamCopy, apiKey,
				upstreamCopy.ServiceType, envCfg, sessionManager, time.Now(), &types.ResponsesRequest{Model: "gpt-5", Input: "hello", Stream: true},
				actualRequestBody, cfgManager.GetFuzzyModeEnabled(), timeouts)
		},
		"gpt-5", "", 0, channelScheduler.GetChannelLogStore(scheduler.ChannelKindResponses),
	)
	if !handled {
		t.Fatalf("提交后失败应就地处理（不透明重放另一上游）, lastErr = %v", lastErr)
	}
	serviceType := scheduler.NormalizedMetricsServiceType(scheduler.ChannelKindResponses, upstreamCfg.ServiceType)
	w := recorder
	keyMetrics := metricsManager.GetKeyMetrics(upstream.URL, "sk-outcome", serviceType)
	got := streamOutcomeMetrics{}
	if keyMetrics != nil {
		got = streamOutcomeMetrics{requests: keyMetrics.RequestCount, success: keyMetrics.SuccessCount, failure: keyMetrics.FailureCount}
	}
	return w, lastErr, got, cfgManager
}

func TestResponsesStreamReadErrorRecordedAsChannelFailure(t *testing.T) {
	var calls atomic.Int32
	w, lastErr, got, cfgManager := runResponsesStreamViaFailover(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, nativeStreamContent)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// 上游中途断连：客户端读流得到 unexpected EOF，而不是正常结束
		panic(http.ErrAbortHandler)
	}, false)

	if lastErr == nil {
		t.Fatal("读流中断必须作为失败返回，不能被记为成功")
	}
	if got.success != 0 || got.failure != 1 {
		t.Fatalf("metrics = %+v, want success=0 failure=1", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("提交后不得重放上游, 调用次数 = %d", calls.Load())
	}
	if !cfgManager.IsKeyFailed("sk-outcome", "Responses") {
		t.Fatal("上游中途失败应标记 Key 失败")
	}
	body := w.Body.String()
	if strings.Contains(body, "response.completed") {
		t.Fatalf("不应合成 response.completed, 输出:\n%s", body)
	}
	if !strings.Contains(body, "response.failed") {
		t.Fatalf("已写出数据时应补 response.failed, 输出:\n%s", body)
	}
}

func TestResponsesStreamClientCancelRecordedAsCancel(t *testing.T) {
	w, lastErr, got, cfgManager := runResponsesStreamViaFailover(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, nativeStreamContent)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		// 客户端取消后连接关闭，上游请求上下文结束，处理函数返回
		<-r.Context().Done()
	}, true)

	if !errors.Is(lastErr, context.Canceled) {
		t.Fatalf("客户端断开应返回 context.Canceled, got %v", lastErr)
	}
	if got.success != 0 || got.failure != 0 {
		t.Fatalf("客户端取消不计成功也不计失败, metrics = %+v", got)
	}
	if cfgManager.IsKeyFailed("sk-outcome", "Responses") {
		t.Fatal("客户端取消不应标记 Key 失败")
	}
	if strings.Contains(w.Body.String(), "response.completed") {
		t.Fatalf("客户端断开不应补发 completed, 输出:\n%s", w.Body.String())
	}
}

// 预检阶段（Header 未写）转换路径的上游原始错误对象：改前被转换器丢弃后判成空响应，
// 现在按流内错误词汇表分类（拉黑 / 请求侧终态 / 可 failover），并保留原文。
func TestHandleStreamSuccess_ConvertedUpstreamErrorBeforeCommitClassified(t *testing.T) {
	tests := []struct {
		name      string
		errorLine string
		assert    func(t *testing.T, err error)
	}{
		{
			name:      "OpenAI invalid_api_key 码拉黑",
			errorLine: "data: {\"error\":{\"message\":\"Incorrect API key provided: sk-wrong\",\"type\":\"invalid_request_error\",\"code\":\"invalid_api_key\"}}\n\n",
			assert: func(t *testing.T, err error) {
				var blErr *common.ErrBlacklistKey
				if !errors.As(err, &blErr) || blErr.Reason != "authentication_error" {
					t.Fatalf("got %#v, want ErrBlacklistKey(authentication_error)", err)
				}
			},
		},
		{
			name:      "Claude error 事件请求侧终态",
			errorLine: "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"prompt is too long: 300000 tokens\"}}\n\n",
			assert: func(t *testing.T, err error) {
				var rejected *common.UpstreamRequestRejectedError
				if !errors.As(err, &rejected) || !strings.Contains(rejected.Message, "prompt is too long") {
					t.Fatalf("got %#v, want UpstreamRequestRejectedError 保留原文", err)
				}
			},
		},
		{
			name:      "Gemini 数组形态过载错误可 failover",
			errorLine: "data: [{\"error\":{\"code\":503,\"message\":\"The model is overloaded. Please try again later.\",\"status\":\"UNAVAILABLE\"}}]\n\n",
			assert: func(t *testing.T, err error) {
				if !errors.Is(err, common.ErrEmptyStreamResponse) || !strings.Contains(err.Error(), "The model is overloaded") {
					t.Fatalf("got %v, want 可 failover 的空响应家族错误且诊断包含原文", err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runStreamOutcome(t, "openai", context.Background(), func(w *io.PipeWriter) {
				_, _ = io.WriteString(w, tt.errorLine)
				_ = w.Close()
			})
			tt.assert(t, err)
		})
	}
}

// 上游行级错误识别覆盖 Responses 事件、OpenAI/Gemini 顶层 error、Claude type=error 与数组形态。
func TestDetectResponsesUpstreamLineError(t *testing.T) {
	tests := []struct {
		name        string
		line        string
		sseEvent    string
		wantHit     bool
		wantCode    string
		wantMessage string
	}{
		{name: "原生 response.failed", line: `data: {"type":"response.failed","response":{"error":{"code":"server_error","message":"boom"}}}`, wantHit: true, wantCode: "server_error", wantMessage: "boom"},
		{name: "仅 event 名标注 error", line: `data: {"code":"rate_limit_exceeded","message":"slow down"}`, sseEvent: "error", wantHit: true, wantCode: "rate_limit_exceeded", wantMessage: "slow down"},
		{name: "OpenAI 顶层 error 且 code 为 null", line: `data: {"error":{"message":"bad gateway","type":"server_error","code":null}}`, wantHit: true, wantCode: "server_error", wantMessage: "bad gateway"},
		{name: "Gemini 数字 code 与 status", line: `data: {"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED"}}`, wantHit: true, wantCode: "429", wantMessage: "quota"},
		{name: "Gemini 数组形态", line: `data: [{"error":{"code":503,"message":"overloaded","status":"UNAVAILABLE"}}]`, wantHit: true, wantCode: "503", wantMessage: "overloaded"},
		{name: "error 为字符串时 code 兜底 server_error", line: `data: {"error":"something broke"}`, wantHit: true, wantCode: "server_error", wantMessage: "something broke"},
		{name: "error 为 null 的正常 chunk", line: `data: {"error":null,"choices":[{"delta":{"content":"hi"}}]}`, wantHit: false},
		{name: "工具参数里含 error 字样", line: `data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"error\":1}"}}]}}]}`, wantHit: false},
		{name: "DONE 哨兵", line: `data: [DONE]`, wantHit: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, ok := detectResponsesUpstreamLineError(tt.line, tt.sseEvent)
			if ok != tt.wantHit {
				t.Fatalf("hit = %v, want %v (info=%+v)", ok, tt.wantHit, info)
			}
			if !tt.wantHit {
				return
			}
			if info.Message != tt.wantMessage {
				t.Fatalf("info = %+v, want message=%q", info, tt.wantMessage)
			}
			if code := info.responsesFailureCode(); code != tt.wantCode {
				t.Fatalf("responsesFailureCode = %q, want %q (info=%+v)", code, tt.wantCode, info)
			}
		})
	}
}

// SynthesizeResponsesFailed 生成带 code/message 的 response.failed 终态，缺失字段有兜底。
func TestSynthesizeResponsesFailedEvent(t *testing.T) {
	event := converters.SynthesizeResponsesFailed(7, "resp_x", "server_error", "upstream broke")
	if !strings.HasPrefix(event, "event: response.failed\ndata: ") {
		t.Fatalf("事件格式错误: %s", event)
	}
	if !strings.Contains(event, `"type":"response.failed"`) || !strings.Contains(event, `"sequence_number":7`) ||
		!strings.Contains(event, `"id":"resp_x"`) || !strings.Contains(event, `"code":"server_error"`) || !strings.Contains(event, `"message":"upstream broke"`) {
		t.Fatalf("事件字段缺失: %s", event)
	}
	fallback := converters.SynthesizeResponsesFailed(1, "", "", "")
	if !strings.Contains(fallback, `"code":"server_error"`) || !strings.Contains(fallback, `"message":"upstream stream failed"`) || !strings.Contains(fallback, `"status":"failed"`) {
		t.Fatalf("兜底字段缺失: %s", fallback)
	}
}
