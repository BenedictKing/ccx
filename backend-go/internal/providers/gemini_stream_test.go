package providers

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func collectStreamEvents(ch <-chan string) []string {
	events := make([]string, 0, 8)
	for event := range ch {
		events = append(events, event)
	}
	return events
}

func extractMessageDelta(t *testing.T, events []string) map[string]interface{} {
	t.Helper()
	for _, event := range events {
		for _, line := range strings.Split(event, "\n") {
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			jsonStr := strings.TrimPrefix(line, "data: ")

			var data map[string]interface{}
			if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
				continue
			}
			if data["type"] == "message_delta" {
				return data
			}
		}
	}

	t.Fatalf("message_delta not found, events=%v", events)
	return nil
}

func extractContentBlockStart(t *testing.T, events []string, blockType string) map[string]interface{} {
	t.Helper()
	for _, event := range events {
		for _, line := range strings.Split(event, "\n") {
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			jsonStr := strings.TrimPrefix(line, "data: ")

			var data map[string]interface{}
			if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
				continue
			}
			if data["type"] != "content_block_start" {
				continue
			}
			contentBlock, ok := data["content_block"].(map[string]interface{})
			if !ok || contentBlock["type"] != blockType {
				continue
			}
			return data
		}
	}

	t.Fatalf("content_block_start(%s) not found, events=%v", blockType, events)
	return nil
}

func TestGeminiHandleStreamResponse_UsageOnlyChunkStillAffectsMessageDeltaUsage(t *testing.T) {
	body := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"text":"OK"}]},"finishReason":"STOP"}]}`,
		`data: {"usageMetadata":{"promptTokenCount":123,"candidatesTokenCount":8}}`,
		"",
	}, "\n")

	provider := &GeminiProvider{}
	eventChan, errChan, err := provider.HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}

	events := collectStreamEvents(eventChan)
	select {
	case streamErr := <-errChan:
		if streamErr != nil {
			t.Fatalf("unexpected stream error: %v", streamErr)
		}
	default:
	}

	messageDelta := extractMessageDelta(t, events)
	usage, ok := messageDelta["usage"].(map[string]interface{})
	if !ok {
		t.Fatalf("usage field missing in message_delta: %v", messageDelta)
	}

	inputTokens, _ := usage["input_tokens"].(float64)
	outputTokens, _ := usage["output_tokens"].(float64)
	if int(inputTokens) != 123 || int(outputTokens) != 8 {
		t.Fatalf("unexpected usage in message_delta, want input=123 output=8, got input=%v output=%v", usage["input_tokens"], usage["output_tokens"])
	}
}

func TestGeminiHandleStreamResponse_MessageDeltaAlwaysContainsUsage(t *testing.T) {
	body := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"text":"hello"}]},"finishReason":"STOP"}]}`,
		"",
	}, "\n")

	provider := &GeminiProvider{}
	eventChan, errChan, err := provider.HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}

	events := collectStreamEvents(eventChan)
	select {
	case streamErr := <-errChan:
		if streamErr != nil {
			t.Fatalf("unexpected stream error: %v", streamErr)
		}
	default:
	}

	messageDelta := extractMessageDelta(t, events)
	usage, ok := messageDelta["usage"].(map[string]interface{})
	if !ok {
		t.Fatalf("usage field missing in message_delta: %v", messageDelta)
	}

	inputTokens, _ := usage["input_tokens"].(float64)
	outputTokens, _ := usage["output_tokens"].(float64)
	if int(inputTokens) != 0 || int(outputTokens) != 0 {
		t.Fatalf("expected fallback usage 0/0 when upstream usage absent, got input=%v output=%v", usage["input_tokens"], usage["output_tokens"])
	}
}

// TestGeminiHandleStreamResponse_CachedContentTokenCountReducesInputTokens 验证当 cachedContentTokenCount
// 出现在后续 chunk 时，input_tokens 应该正确减少（而不是保持之前较大的值）
func TestGeminiHandleStreamResponse_CachedContentTokenCountReducesInputTokens(t *testing.T) {
	// 模拟场景：先收到 promptTokenCount=100，后收到 promptTokenCount=100 + cachedContentTokenCount=80
	// 期望最终 input_tokens = 100 - 80 = 20
	body := strings.Join([]string{
		`data: {"usageMetadata":{"promptTokenCount":100}}`,
		`data: {"candidates":[{"content":{"parts":[{"text":"OK"}]},"finishReason":"STOP"}]}`,
		`data: {"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":80,"candidatesTokenCount":5}}`,
		"",
	}, "\n")

	provider := &GeminiProvider{}
	eventChan, errChan, err := provider.HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}

	events := collectStreamEvents(eventChan)
	select {
	case streamErr := <-errChan:
		if streamErr != nil {
			t.Fatalf("unexpected stream error: %v", streamErr)
		}
	default:
	}

	messageDelta := extractMessageDelta(t, events)
	usage, ok := messageDelta["usage"].(map[string]interface{})
	if !ok {
		t.Fatalf("usage field missing in message_delta: %v", messageDelta)
	}

	inputTokens, _ := usage["input_tokens"].(float64)
	outputTokens, _ := usage["output_tokens"].(float64)

	// 关键断言：input_tokens 应该是 100 - 80 = 20，而不是 100
	if int(inputTokens) != 20 {
		t.Fatalf("expected input_tokens=20 (100-80 cached), got %v", inputTokens)
	}
	if int(outputTokens) != 5 {
		t.Fatalf("expected output_tokens=5, got %v", outputTokens)
	}
}

func TestGeminiHandleStreamResponse_SafetyFinishReasonMapsToEndTurn(t *testing.T) {
	body := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"text":"blocked"}]},"finishReason":"SAFETY"}]}`,
		"",
	}, "\n")

	provider := &GeminiProvider{}
	eventChan, errChan, err := provider.HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}

	events := collectStreamEvents(eventChan)
	select {
	case streamErr := <-errChan:
		if streamErr != nil {
			t.Fatalf("unexpected stream error: %v", streamErr)
		}
	default:
	}

	messageDelta := extractMessageDelta(t, events)
	delta, ok := messageDelta["delta"].(map[string]interface{})
	if !ok {
		t.Fatalf("delta field missing in message_delta: %v", messageDelta)
	}

	stopReason, _ := delta["stop_reason"].(string)
	if stopReason != "end_turn" {
		t.Fatalf("expected stop_reason=end_turn for SAFETY finishReason, got %q", stopReason)
	}
}

func TestGeminiHandleStreamResponse_FunctionCallMapsStopReasonToToolUse(t *testing.T) {
	body := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"functionCall":{"name":"mcp__serena__check_onboarding_performed","args":{}}}]},"finishReason":"STOP"}]}`,
	}, "\n")

	provider := &GeminiProvider{}
	eventChan, errChan, err := provider.HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}

	events := collectStreamEvents(eventChan)
	select {
	case streamErr := <-errChan:
		if streamErr != nil {
			t.Fatalf("unexpected stream error: %v", streamErr)
		}
	default:
	}

	messageDelta := extractMessageDelta(t, events)
	delta, ok := messageDelta["delta"].(map[string]interface{})
	if !ok {
		t.Fatalf("delta field missing in message_delta: %v", messageDelta)
	}

	stopReason, _ := delta["stop_reason"].(string)
	if stopReason != "tool_use" {
		t.Fatalf("expected stop_reason=tool_use for functionCall stream, got %q", stopReason)
	}

	toolUseStart := extractContentBlockStart(t, events, "tool_use")
	contentBlock, ok := toolUseStart["content_block"].(map[string]interface{})
	if !ok {
		t.Fatalf("content_block missing in tool_use start event: %v", toolUseStart)
	}

	toolUseID, _ := contentBlock["id"].(string)
	if !strings.HasPrefix(toolUseID, "call_") {
		t.Fatalf("expected Gemini functionCall tool_use id to use call_ prefix, got %q", toolUseID)
	}
	if strings.HasPrefix(toolUseID, "toolu_") {
		t.Fatalf("expected Gemini functionCall tool_use id not to use toolu_ prefix, got %q", toolUseID)
	}
}

// 回归：Gemini 上游在 HTTP 200 的 SSE 流内返回 {"error":{...}} 时，
// 改前被当作没有 candidates 的普通 chunk 跳过：预检判成空响应，
// 或在首块内容之后被当作正常结束并合成 message_stop。
func TestGeminiHandleStreamResponse_InBandErrorObject(t *testing.T) {
	cases := []struct {
		name      string
		errorJSON string
	}{
		{
			name:      "认证错误",
			errorJSON: `{"error":{"code":401,"message":"API key not valid. Please pass a valid API key.","status":"UNAUTHENTICATED"}}`,
		},
		{
			name:      "配额错误",
			errorJSON: `{"error":{"code":429,"message":"You exceeded your current quota, please check your plan and billing details.","status":"RESOURCE_EXHAUSTED"}}`,
		},
		{
			name:      "普通 5xx",
			errorJSON: `{"error":{"code":503,"message":"The service is currently unavailable.","status":"UNAVAILABLE"}}`,
		},
	}
	prefixes := []struct {
		name  string
		chunk string
	}{
		{name: "首块之前出错", chunk: ""},
		{name: "首块内容之后出错", chunk: `data: {"candidates":[{"content":{"parts":[{"text":"partial answer"}]}}]}` + "\n\n"},
	}
	for _, tc := range cases {
		for _, prefix := range prefixes {
			t.Run(tc.name+"/"+prefix.name, func(t *testing.T) {
				body := prefix.chunk + "data: " + tc.errorJSON + "\n\n"
				provider := &GeminiProvider{}
				eventChan, errChan, err := provider.HandleStreamResponse(io.NopCloser(strings.NewReader(body)))
				if err != nil {
					t.Fatalf("HandleStreamResponse returned error: %v", err)
				}

				events := collectStreamEvents(eventChan)
				var streamErr error
				select {
				case streamErr = <-errChan:
				case <-time.After(2 * time.Second):
					t.Fatalf("流内错误对象必须经 errChan 上报, events=%v", events)
				}
				var inBand *UpstreamStreamError
				if !errors.As(streamErr, &inBand) {
					t.Fatalf("错误类型 = %T (%v)，期望 *UpstreamStreamError", streamErr, streamErr)
				}
				if inBand.RawJSON != tc.errorJSON {
					t.Fatalf("RawJSON = %q，期望保留原始 data JSON %q", inBand.RawJSON, tc.errorJSON)
				}

				joined := strings.Join(events, "")
				if strings.Contains(joined, "message_stop") || strings.Contains(joined, "message_delta") {
					t.Fatalf("流内错误之后不得合成正常结束事件, events=%v", events)
				}
				if prefix.chunk == "" && len(events) != 0 {
					t.Fatalf("首块之前出错时不应产生任何事件, events=%v", events)
				}
				if prefix.chunk != "" && !strings.Contains(joined, "partial answer") {
					t.Fatalf("出错前已收到的内容必须保留, events=%v", events)
				}
			})
		}
	}
}
