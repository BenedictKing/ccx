package chat

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/handlers/common"
)

// Chat→Claude 上游：thinking 增量会被转换为 reasoning_content 交付，必须计为首内容。
// 首字超时（10ms）过去后预检不得以 ErrStreamFirstContentTimeout 返回。
func TestPreflightChatStream_ClaudeThinkingDeltaAvoidsFirstContentTimeout(t *testing.T) {
	tests := []struct {
		name          string
		firstDelta    string
		secondDelta   string
		wantReasoning string
	}{
		{
			name:          "thinking_delta",
			firstDelta:    `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"let me think"}}`,
			secondDelta:   `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":" more"}}`,
			wantReasoning: `"thinking_delta"`,
		},
		{
			name:          "redacted_thinking_delta",
			firstDelta:    `{"type":"content_block_delta","index":0,"delta":{"type":"redacted_thinking_delta","data":"EncryptedBlob=="}}`,
			secondDelta:   `{"type":"content_block_delta","index":0,"delta":{"type":"redacted_thinking_delta","data":"More"}}`,
			wantReasoning: `"redacted_thinking_delta"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writer, resultCh := newPreflightPipe(t, "claude")

			writeSSELine(t, writer, `{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"output_tokens":1}}}`)
			writeSSELine(t, writer, `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`)
			writeSSELine(t, writer, tt.firstDelta)
			// 首字超时为 10ms：改前 thinking 不算首内容，这里会返回首字超时
			assertPreflightNotDone(t, resultCh, 60*time.Millisecond)

			writeSSELine(t, writer, tt.secondDelta)
			result := waitForPreflight(t, resultCh, 300*time.Millisecond)
			assertNoFirstContentTimeout(t, result)
			if !strings.Contains(string(result.preflight.buffered), tt.wantReasoning) {
				t.Fatalf("expected buffered %s stream, got %q", tt.wantReasoning, string(result.preflight.buffered))
			}
		})
	}
}

// 空 thinking 增量不是内容：首字超时保护保持不变。
func TestPreflightChatStream_ClaudeEmptyThinkingDeltaStillTimesOut(t *testing.T) {
	writer, resultCh := newPreflightPipe(t, "claude")

	writeSSELine(t, writer, `{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"output_tokens":1}}}`)
	writeSSELine(t, writer, `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`)
	writeSSELine(t, writer, `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":""}}`)

	result := waitForPreflight(t, resultCh, 300*time.Millisecond)
	if !errors.Is(result.err, common.ErrStreamFirstContentTimeout) {
		t.Fatalf("空 thinking 不应结束首字等待，got %v", result.err)
	}
}
