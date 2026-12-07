package common

import (
	"errors"
	"testing"
	"time"
)

// Claude 原生 SSE 事件片段（thinking → text → message_stop）。
const (
	thinkingTestMessageStart = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_test\",\"type\":\"message\",\"role\":\"assistant\",\"usage\":{\"input_tokens\":100,\"output_tokens\":1}}}\n\n"
	thinkingTestBlockStart   = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n"
	thinkingTestDelta        = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"analysis of the request\"}}\n\n"
	thinkingTestEmptyDelta   = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"\"}}\n\n"
	thinkingTestRedacted     = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"redacted_thinking_delta\",\"data\":\"EncryptedBlob==\"}}\n\n"
	thinkingTestBlockStop    = "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"
	thinkingTestTextStart    = "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"
	thinkingTestTextDelta    = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"final answer for the user\"}}\n\n"
	thinkingTestMessageStop  = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
)

// 长思考：thinking 增量持续的时间超过首字超时，期间没有文本。
// thinking 增量必须计为首内容（结束阶段A），否则会被误判为首字超时并逐渠道重放。
func TestPreflightStreamEvents_ThinkingDeltaEndsFirstContentStage(t *testing.T) {
	eventChan := make(chan string, 16)
	errChan := make(chan error)

	go func() {
		defer close(eventChan)
		defer close(errChan)
		eventChan <- thinkingTestMessageStart
		eventChan <- thinkingTestBlockStart
		eventChan <- thinkingTestDelta
		// 远超 30ms 首字超时：改前这里会触发 ErrStreamFirstContentTimeout
		time.Sleep(150 * time.Millisecond)
		eventChan <- thinkingTestDelta
		eventChan <- thinkingTestBlockStop
		eventChan <- thinkingTestTextStart
		eventChan <- thinkingTestTextDelta
		eventChan <- thinkingTestMessageStop
	}()

	result := PreflightStreamEvents(eventChan, errChan, StreamPreflightTimeouts{
		FirstContentTimeoutMs: 30,
		InactivityTimeoutMs:   3000,
	})

	if result.HasError {
		t.Fatalf("thinking 增量应计为首内容，不应触发首字超时，got %v", result.Error)
	}
	if result.IsEmpty {
		t.Fatalf("thinking + 文本流不应判空, diagnostic=%q", result.Diagnostic)
	}
	if got, want := len(result.BufferedEvents), 8; got != want {
		t.Fatalf("BufferedEvents = %d, want %d（事件不得丢失）", got, want)
	}
}

// redacted_thinking 增量只有加密 data 字段，同样是模型已开始输出的首内容。
func TestPreflightStreamEvents_RedactedThinkingDeltaEndsFirstContentStage(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first string
	}{
		{name: "redacted_thinking_delta 带加密 data", first: thinkingTestRedacted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eventChan := make(chan string, 16)
			errChan := make(chan error)

			go func() {
				defer close(eventChan)
				defer close(errChan)
				eventChan <- thinkingTestMessageStart
				eventChan <- thinkingTestBlockStart
				eventChan <- tc.first
				time.Sleep(150 * time.Millisecond)
				eventChan <- thinkingTestBlockStop
				eventChan <- thinkingTestTextStart
				eventChan <- thinkingTestTextDelta
				eventChan <- thinkingTestMessageStop
			}()

			result := PreflightStreamEvents(eventChan, errChan, StreamPreflightTimeouts{
				FirstContentTimeoutMs: 30,
				InactivityTimeoutMs:   3000,
			})

			if result.HasError {
				t.Fatalf("redacted_thinking 增量应计为首内容，got %v", result.Error)
			}
			if result.IsEmpty {
				t.Fatalf("redacted_thinking + 文本流不应判空, diagnostic=%q", result.Diagnostic)
			}
		})
	}
}

// 空 thinking（空字符串增量）不是内容：首字超时保护保持不变。
func TestPreflightStreamEvents_EmptyThinkingDeltaDoesNotEndFirstContentStage(t *testing.T) {
	eventChan := make(chan string, 16)
	errChan := make(chan error)
	eventChan <- thinkingTestMessageStart
	eventChan <- thinkingTestBlockStart
	eventChan <- thinkingTestEmptyDelta

	result := PreflightStreamEvents(eventChan, errChan, StreamPreflightTimeouts{
		FirstContentTimeoutMs: 30,
		InactivityTimeoutMs:   3000,
	})

	if !errors.Is(result.Error, ErrStreamFirstContentTimeout) {
		t.Fatalf("空 thinking 不应结束首字等待，got %v", result.Error)
	}
	close(eventChan)
	close(errChan)
}

// thinking 首内容之后进入阶段B：后续长时间无任何事件按断流处理，而不是首字超时。
func TestPreflightStreamEvents_ThinkingThenSilenceIsStall(t *testing.T) {
	eventChan := make(chan string, 16)
	errChan := make(chan error)
	eventChan <- thinkingTestMessageStart
	eventChan <- thinkingTestBlockStart
	eventChan <- thinkingTestDelta

	result := PreflightStreamEvents(eventChan, errChan, StreamPreflightTimeouts{
		FirstContentTimeoutMs: 5000,
		InactivityTimeoutMs:   50,
	})

	if !errors.Is(result.Error, ErrStreamStalled) {
		t.Fatalf("thinking 后的静默应按阶段B断流处理，got %v", result.Error)
	}
	close(eventChan)
	close(errChan)
}

// 判空口径保持不变：默认 options 下，thinking-only 完整流（无文本、无工具调用）仍判空并触发 failover
// （MiMo thinking-only 保护，见提交 1ff4d40d）；显式 TreatThinkingAsContent 时仍按有效内容放行。
func TestPreflightStreamEvents_ThinkingOnlyEmptinessUnchanged(t *testing.T) {
	tests := []struct {
		name        string
		options     StreamPreflightOptions
		wantIsEmpty bool
	}{
		{name: "默认：thinking-only 仍判空", options: StreamPreflightOptions{}, wantIsEmpty: true},
		{name: "TreatThinkingAsContent：thinking-only 放行", options: StreamPreflightOptions{TreatThinkingAsContent: true}, wantIsEmpty: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, zeroTimeouts := range []bool{true, false} {
				eventChan := make(chan string, 16)
				errChan := make(chan error)
				for _, event := range []string{thinkingTestMessageStart, thinkingTestBlockStart, thinkingTestDelta, thinkingTestBlockStop, thinkingTestMessageStop} {
					eventChan <- event
				}
				close(eventChan)
				close(errChan)

				timeouts := StreamPreflightTimeouts{}
				if !zeroTimeouts {
					timeouts = StreamPreflightTimeouts{FirstContentTimeoutMs: 5000, InactivityTimeoutMs: 5000}
				}
				result := PreflightStreamEventsWithOptions(eventChan, errChan, timeouts, tt.options)

				if result.HasError {
					t.Fatalf("thinking-only 完整流不应报错, got %v", result.Error)
				}
				if result.IsEmpty != tt.wantIsEmpty {
					t.Fatalf("IsEmpty = %v, want %v (zeroTimeouts=%t, diagnostic=%q)", result.IsEmpty, tt.wantIsEmpty, zeroTimeouts, result.Diagnostic)
				}
			}
		})
	}
}

func TestHasClaudeThinkingDelta(t *testing.T) {
	tests := []struct {
		name  string
		event string
		want  bool
	}{
		{name: "非空 thinking_delta", event: thinkingTestDelta, want: true},
		{name: "空 thinking_delta", event: thinkingTestEmptyDelta, want: false},
		{name: "redacted_thinking_delta 带加密 data", event: thinkingTestRedacted, want: true},
		{name: "redacted_thinking_delta 空 data", event: "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"redacted_thinking_delta\",\"data\":\"\"}}\n\n", want: false},
		{name: "text_delta 不算 thinking", event: thinkingTestTextDelta, want: false},
		{name: "thinking 的 content_block_start 没有增量", event: thinkingTestBlockStart, want: false},
		{name: "缺少 data.type 不算", event: "data: {\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"x\"}}\n\n", want: false},
		{name: "非 JSON 行", event: "event: content_block_delta\ndata: not-json\n\n", want: false},
		{name: "空事件", event: "", want: false},
		{name: "无 event 行但有 data.type", event: "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"x\"}}\n\n", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasClaudeThinkingDelta(tt.event); got != tt.want {
				t.Fatalf("HasClaudeThinkingDelta() = %v, want %v", got, tt.want)
			}
		})
	}
}
