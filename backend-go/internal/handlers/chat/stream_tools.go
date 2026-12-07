package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/types"
	"github.com/gin-gonic/gin"
)

func chatStreamHasDataActivity(lines []string) bool {
	for _, line := range lines {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		jsonData := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if jsonData != "" && jsonData != "[DONE]" {
			return true
		}
	}
	return false
}

// streamPassthrough 直接透传 SSE 流（用于 OpenAI 兼容上游）
func streamPassthrough(
	c *gin.Context,
	resp *http.Response,
	flusher http.Flusher,
	logBuffer *common.LimitedLogBuffer,
	loggingEnabled bool,
	prefetched []byte,
	timeouts common.StreamPreflightTimeouts,
	progress *common.StreamProgressLogger,
) (*types.Usage, error) {
	var totalUsage *types.Usage
	buf := make([]byte, 32*1024)
	var remainder string
	var writtenTail string
	eventHasData := false
	pending := prefetched
	inactivityTimeout := time.Duration(timeouts.InactivityTimeoutMs) * time.Millisecond
	lastActivity := time.Now()

	for {
		var chunk []byte
		var readErr error
		if len(pending) > 0 {
			chunk = pending
			pending = nil
		} else {
			remaining := inactivityTimeout - time.Since(lastActivity)
			if remaining <= 0 {
				return nil, chatStreamStallError(c, progress)
			}
			n, err, timedOut := readChunkWithTimeout(resp, buf, remaining)
			if timedOut {
				return nil, chatStreamStallError(c, progress)
			}
			readErr = err
			if n > 0 {
				chunk = buf[:n]
				lastActivity = time.Now()
			}
		}

		if len(chunk) > 0 {
			common.MarkStreamActivity(c)
			progress.AddBytes(len(chunk))
			progress.Tick()
			if loggingEnabled {
				logBuffer.Write(chunk)
			}
			// 使用行缓冲机制避免跨 chunk 截断
			data := remainder + string(chunk)
			lines := strings.Split(data, "\n")
			remainder = lines[len(lines)-1]
			completeLines := lines[:len(lines)-1]

			// 尝试从完整行中提取 usage
			for _, line := range completeLines {
				if strings.TrimSuffix(line, "\r") == "" {
					eventHasData = false
				} else if strings.HasPrefix(line, "data:") {
					eventHasData = true
				}
				if !strings.HasPrefix(line, "data: ") {
					continue
				}
				jsonData := strings.TrimPrefix(line, "data: ")
				if jsonData == "[DONE]" {
					continue
				}
				var parsed map[string]interface{}
				if json.Unmarshal([]byte(jsonData), &parsed) == nil {
					if u, ok := parsed["usage"].(map[string]interface{}); ok {
						promptTokens, _ := u["prompt_tokens"].(float64)
						completionTokens, _ := u["completion_tokens"].(float64)
						totalUsage = &types.Usage{
							InputTokens:  int(promptTokens),
							OutputTokens: int(completionTokens),
						}
					}
				}
			}

			if _, writeErr := c.Writer.Write(chunk); writeErr != nil {
				// 客户端断开或写回失败：停止读取上游，不补写 SSE 终止符，按取消记录
				progress.Finish("canceled")
				return nil, chatClientAbortError(c, writeErr)
			}
			writtenTail = lastBytes(writtenTail+string(chunk), 2)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			// 真实读错误（非 io.EOF）：上游流被截断，不补终止符、不记成功
			if !errors.Is(readErr, io.EOF) {
				progress.Finish("error")
				return nil, chatStreamReadError(c, readErr)
			}
			// 正常 EOF：客户端已断开则按取消返回，否则只补齐 SSE 终止空行
			if ctxErr := chatClientAbortError(c, nil); ctxErr != nil {
				progress.Finish("canceled")
				return nil, ctxErr
			}
			flushCompletePassthroughRemainder(c, flusher, remainder, writtenTail, eventHasData)
			break
		}
	}

	progress.Finish("completed")
	return totalUsage, nil
}

// flushCompletePassthroughRemainder 只补终止空行，正文已随原始 chunk 写出。
func flushCompletePassthroughRemainder(c *gin.Context, flusher http.Flusher, remainder string, writtenTail string, eventHasData bool) {
	if writtenTail == "" {
		// 从未写入任何内容：没有需要终结的事件
		return
	}

	terminator := ""
	trimmed := strings.TrimSpace(remainder)
	if trimmed != "" {
		if strings.HasPrefix(trimmed, "data:") {
			jsonData := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if jsonData != "[DONE]" && !json.Valid([]byte(jsonData)) {
				return
			}
		} else if !eventHasData {
			return
		}
		terminator = "\n\n"
	} else if !eventHasData || strings.HasSuffix(writtenTail, "\n\n") {
		return
	} else {
		terminator = "\n"
	}

	_, _ = fmt.Fprint(c.Writer, terminator)
	if flusher != nil {
		flusher.Flush()
	}
}

func lastBytes(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// chatClientAbortError 判断客户端是否已断开/写回失败，并返回可被 failover 层识别为“取消”的错误：
//   - 请求上下文已取消（客户端断开时 net/http 会取消它）：直接返回 context.Canceled；
//   - 仅写客户端失败（对端已关闭但服务端尚未感知）：返回原始写错误，
//     failover 层通过 isClientWriteDisconnect（write EPIPE/ECONNRESET）识别为取消。
//
// 两者都不计入渠道失败，也不补写 [DONE]。客户端仍在线时返回 nil。
func chatClientAbortError(c *gin.Context, writeErr error) error {
	if c != nil && c.Request != nil {
		if ctxErr := c.Request.Context().Err(); ctxErr != nil {
			return ctxErr
		}
	}
	return writeErr
}

// chatStreamReadError 归类提交后的上游读错误：客户端已断开时按取消返回，
// 否则原样返回，由 failover 层按渠道故障记录（不透明重放另一上游，也不补写终态）。
func chatStreamReadError(c *gin.Context, readErr error) error {
	if ctxErr := chatClientAbortError(c, nil); ctxErr != nil {
		return ctxErr
	}
	return readErr
}

// chatStreamStallError 提交后断流：客户端已断开时按取消返回，否则返回 ErrStreamPostCommitStalled。
func chatStreamStallError(c *gin.Context, progress *common.StreamProgressLogger) error {
	if ctxErr := chatClientAbortError(c, nil); ctxErr != nil {
		progress.Finish("canceled")
		return ctxErr
	}
	progress.Finish("stalled")
	return common.ErrStreamPostCommitStalled
}

// chatUsageFromResponsesEvent 从 Responses 事件（如 response.completed）的 response.usage 提取用量。
// Responses 的用量嵌在 response 对象内，而不是事件顶层。
func chatUsageFromResponsesEvent(event map[string]interface{}) *types.Usage {
	response, ok := event["response"].(map[string]interface{})
	if !ok {
		return nil
	}
	usage, ok := response["usage"].(map[string]interface{})
	if !ok {
		return nil
	}
	inputTokens, _ := usage["input_tokens"].(float64)
	outputTokens, _ := usage["output_tokens"].(float64)
	return &types.Usage{
		InputTokens:  int(inputTokens),
		OutputTokens: int(outputTokens),
	}
}

func readChunkWithTimeout(resp *http.Response, buf []byte, timeout time.Duration) (int, error, bool) {
	type timeoutReader interface {
		ReadWithTimeout(p []byte, timeout time.Duration) (int, error, bool)
	}
	if tr, ok := resp.Body.(timeoutReader); ok {
		return tr.ReadWithTimeout(buf, timeout)
	}
	n, err := resp.Body.Read(buf)
	return n, err, false
}

// streamClaudeToChat Claude 流式响应转换为 OpenAI Chat 格式
func streamClaudeToChat(
	c *gin.Context,
	resp *http.Response,
	flusher http.Flusher,
	model string,
	logBuffer *common.LimitedLogBuffer,
	loggingEnabled bool,
	prefetched []byte,
	timeouts common.StreamPreflightTimeouts,
	progress *common.StreamProgressLogger,
) (*types.Usage, error) {
	var totalUsage *types.Usage
	var doneSent bool
	buf := make([]byte, 32*1024)
	var remainder string
	pending := prefetched
	inactivityTimeout := time.Duration(timeouts.InactivityTimeoutMs) * time.Millisecond
	lastActivity := time.Now()

	for {
		var chunk []byte
		var readErr error
		if len(pending) > 0 {
			chunk = pending
			pending = nil
		} else {
			remaining := inactivityTimeout - time.Since(lastActivity)
			if remaining <= 0 {
				return nil, chatStreamStallError(c, progress)
			}
			n, err, timedOut := readChunkWithTimeout(resp, buf, remaining)
			if timedOut {
				return nil, chatStreamStallError(c, progress)
			}
			readErr = err
			if n > 0 {
				chunk = buf[:n]
				lastActivity = time.Now()
			}
		}

		if len(chunk) > 0 {
			common.MarkStreamActivity(c)
			progress.AddBytes(len(chunk))
			progress.Tick()
			if loggingEnabled {
				logBuffer.Write(chunk)
			}
			data := remainder + string(chunk)
			lines := strings.Split(data, "\n")
			remainder = lines[len(lines)-1]
			lines = lines[:len(lines)-1]
			for _, line := range lines {
				if writeErr := processClaudeChatStreamLine(c, flusher, model, line, &totalUsage, &doneSent); writeErr != nil {
					// 客户端断开或写回失败：停止读取上游，不补 [DONE]，按取消记录
					progress.Finish("canceled")
					return nil, chatClientAbortError(c, writeErr)
				}
			}
		}

		if readErr != nil {
			// 真实读错误（非 io.EOF）：上游流被截断，不补 [DONE]、不记成功
			if !errors.Is(readErr, io.EOF) {
				progress.Finish("error")
				return nil, chatStreamReadError(c, readErr)
			}
			if remainder != "" {
				if writeErr := processClaudeChatStreamLine(c, flusher, model, remainder, &totalUsage, &doneSent); writeErr != nil {
					progress.Finish("canceled")
					return nil, chatClientAbortError(c, writeErr)
				}
				remainder = ""
			}
			if ctxErr := chatClientAbortError(c, nil); ctxErr != nil {
				progress.Finish("canceled")
				return nil, ctxErr
			}
			break
		}
	}

	if !doneSent {
		fmt.Fprintf(c.Writer, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}

	progress.Finish("completed")
	return totalUsage, nil
}

// flushResponsesSSEEvent 处理缓存的 Responses SSE data 行，生成对应的 Chat chunk。
func flushResponsesSSEEvent(
	c *gin.Context,
	flusher http.Flusher,
	model string,
	chunkID string,
	dataLines []string,
	roleSent *bool,
	currentToolIndex *int,
	currentToolCallID *string,
	currentToolName *string,
	totalUsage **types.Usage,
	doneSent *bool,
	currentToolSeq *int,
) {
	jsonData := strings.Join(dataLines, "\n")
	if jsonData == "[DONE]" {
		return
	}

	var event map[string]interface{}
	if err := json.Unmarshal([]byte(jsonData), &event); err != nil {
		return
	}

	evtType, _ := event["type"].(string)

	switch evtType {
	case "response.output_text.delta":
		if !*roleSent {
			roleChunk := map[string]interface{}{
				"id":      chunkID,
				"object":  "chat.completion.chunk",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]interface{}{{
					"index":         0,
					"delta":         map[string]interface{}{"role": "assistant"},
					"finish_reason": nil,
				}},
			}
			writeChatSSEChunk(c, flusher, roleChunk)
			*roleSent = true
		}
		text, _ := event["delta"].(string)
		if text == "" {
			return
		}
		chatChunk := map[string]interface{}{
			"id":      chunkID,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]interface{}{{
				"index":         0,
				"delta":         map[string]interface{}{"content": text},
				"finish_reason": nil,
			}},
		}
		writeChatSSEChunk(c, flusher, chatChunk)

	case "response.output_item.added":
		item, _ := event["item"].(map[string]interface{})
		if item == nil {
			return
		}
		if item["type"] == "function_call" {
			*currentToolCallID, _ = item["call_id"].(string)
			*currentToolName, _ = item["name"].(string)
			*currentToolIndex = *currentToolSeq
			*currentToolSeq++
			toolChunk := map[string]interface{}{
				"id":      chunkID,
				"object":  "chat.completion.chunk",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]interface{}{{
					"index": 0,
					"delta": map[string]interface{}{
						"tool_calls": []map[string]interface{}{{
							"index": *currentToolIndex,
							"id":    *currentToolCallID,
							"type":  "function",
							"function": map[string]interface{}{
								"name":      *currentToolName,
								"arguments": "",
							},
						}},
					},
					"finish_reason": nil,
				}},
			}
			writeChatSSEChunk(c, flusher, toolChunk)
		}

	case "response.function_call_arguments.delta":
		argsDelta, _ := event["delta"].(string)
		if argsDelta == "" {
			return
		}
		var arguments interface{} = argsDelta
		if json.Valid([]byte(argsDelta)) {
			var parsed interface{}
			if err := json.Unmarshal([]byte(argsDelta), &parsed); err == nil {
				arguments = parsed
			}
		}
		toolChunk := map[string]interface{}{
			"id":      chunkID,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]interface{}{{
				"index": 0,
				"delta": map[string]interface{}{
					"tool_calls": []map[string]interface{}{{
						"index": *currentToolIndex,
						"id":    *currentToolCallID,
						"function": map[string]interface{}{
							"arguments": arguments,
						},
					}},
				},
				"finish_reason": nil,
			}},
		}
		writeChatSSEChunk(c, flusher, toolChunk)

	case "response.completed":
		// 提取 usage：Responses 用量在 response.usage，不在事件顶层
		if usage := chatUsageFromResponsesEvent(event); usage != nil {
			*totalUsage = usage
		}
		finishReason := "stop"
		if *currentToolCallID != "" {
			finishReason = "tool_calls"
		}
		if respObj, ok := event["response"].(map[string]interface{}); ok {
			if status, _ := respObj["status"].(string); status == "incomplete" {
				finishReason = "length"
			}
		}
		finalChunk := map[string]interface{}{
			"id":      chunkID,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]interface{}{{
				"index":         0,
				"delta":         map[string]interface{}{},
				"finish_reason": finishReason,
			}},
		}
		writeChatSSEChunk(c, flusher, finalChunk)
		fmt.Fprintf(c.Writer, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		*doneSent = true
	}
}

// streamResponsesToChat 将 Responses SSE 流转换为 OpenAI Chat SSE 格式。
// 处理的 Responses 事件: response.output_text.delta, response.output_item.added,
// response.function_call_arguments.delta, response.completed 等。
func streamResponsesToChat(
	c *gin.Context,
	resp *http.Response,
	flusher http.Flusher,
	model string,
	logBuffer *common.LimitedLogBuffer,
	loggingEnabled bool,
	prefetched []byte,
	timeouts common.StreamPreflightTimeouts,
	progress *common.StreamProgressLogger,
) (*types.Usage, error) {
	var totalUsage *types.Usage
	var doneSent bool
	var roleSent bool
	buf := make([]byte, 32*1024)
	var remainder string
	pending := prefetched
	inactivityTimeout := time.Duration(timeouts.InactivityTimeoutMs) * time.Millisecond
	lastActivity := time.Now()
	// 工具调用状态追踪
	var currentToolIndex int
	var currentToolCallID string
	var currentToolSeq int
	var currentToolName string
	chunkID := fmt.Sprintf("chatcmpl-resp-%d", time.Now().UnixNano())

	for {
		var chunk []byte
		var readErr error
		if len(pending) > 0 {
			chunk = pending
			pending = nil
		} else {
			remaining := inactivityTimeout - time.Since(lastActivity)
			if remaining <= 0 {
				return nil, chatStreamStallError(c, progress)
			}
			n, err, timedOut := readChunkWithTimeout(resp, buf, remaining)
			if timedOut {
				return nil, chatStreamStallError(c, progress)
			}
			readErr = err
			if n > 0 {
				chunk = buf[:n]
				lastActivity = time.Now()
			}
		}

		if len(chunk) > 0 {
			common.MarkStreamActivity(c)
			progress.AddBytes(len(chunk))
			progress.Tick()
			if loggingEnabled {
				logBuffer.Write(chunk)
			}
			data := remainder + string(chunk)
			lines := strings.Split(data, "\n")
			remainder = lines[len(lines)-1]
			lines = lines[:len(lines)-1]

			var currentEventType string
			for _, line := range lines {
				// 记录 event: 行
				if strings.HasPrefix(line, "event: ") {
					currentEventType = strings.TrimPrefix(line, "event: ")
					continue
				}
				if !strings.HasPrefix(line, "data: ") {
					continue
				}
				jsonData := strings.TrimPrefix(line, "data: ")
				if jsonData == "[DONE]" {
					continue
				}

				var event map[string]interface{}
				if err := json.Unmarshal([]byte(jsonData), &event); err != nil {
					continue
				}

				// 从 data JSON 的 type 字段推断事件类型（兼容无 event: 行的格式）
				evtType := currentEventType
				if evtType == "" {
					evtType, _ = event["type"].(string)
				}
				currentEventType = ""

				switch evtType {
				case "response.output_text.delta":
					// 首次文本输出前发送 role delta
					if !roleSent {
						roleChunk := map[string]interface{}{
							"id":      chunkID,
							"object":  "chat.completion.chunk",
							"created": time.Now().Unix(),
							"model":   model,
							"choices": []map[string]interface{}{{
								"index":         0,
								"delta":         map[string]interface{}{"role": "assistant"},
								"finish_reason": nil,
							}},
						}
						writeChatSSEChunk(c, flusher, roleChunk)
						roleSent = true
					}
					text, _ := event["delta"].(string)
					if text == "" {
						continue
					}
					chatChunk := map[string]interface{}{
						"id":      chunkID,
						"object":  "chat.completion.chunk",
						"created": time.Now().Unix(),
						"model":   model,
						"choices": []map[string]interface{}{{
							"index":         0,
							"delta":         map[string]interface{}{"content": text},
							"finish_reason": nil,
						}},
					}
					writeChatSSEChunk(c, flusher, chatChunk)

				case "response.output_item.added":
					item, _ := event["item"].(map[string]interface{})
					if item == nil {
						continue
					}
					itemType, _ := item["type"].(string)
					if itemType == "function_call" {
						currentToolCallID, _ = item["call_id"].(string)
						currentToolName, _ = item["name"].(string)
						currentToolIndex = currentToolSeq
						currentToolSeq++
						toolChunk := map[string]interface{}{
							"id":      chunkID,
							"object":  "chat.completion.chunk",
							"created": time.Now().Unix(),
							"model":   model,
							"choices": []map[string]interface{}{{
								"index": 0,
								"delta": map[string]interface{}{
									"tool_calls": []map[string]interface{}{{
										"index": currentToolIndex,
										"id":    currentToolCallID,
										"type":  "function",
										"function": map[string]interface{}{
											"name":      currentToolName,
											"arguments": "",
										},
									}},
								},
								"finish_reason": nil,
							}},
						}
						writeChatSSEChunk(c, flusher, toolChunk)
					}

				case "response.function_call_arguments.delta":
					argsDelta, _ := event["delta"].(string)
					if argsDelta == "" {
						continue
					}
					toolChunk := map[string]interface{}{
						"id":      chunkID,
						"object":  "chat.completion.chunk",
						"created": time.Now().Unix(),
						"model":   model,
						"choices": []map[string]interface{}{{
							"index": 0,
							"delta": map[string]interface{}{
								"tool_calls": []map[string]interface{}{{
									"index": currentToolIndex,
									"function": map[string]interface{}{
										"arguments": argsDelta,
									},
								}},
							},
							"finish_reason": nil,
						}},
					}
					writeChatSSEChunk(c, flusher, toolChunk)

				case "response.completed":
					// 提取 usage：Responses 用量在 response.usage，不在事件顶层
					if usage := chatUsageFromResponsesEvent(event); usage != nil {
						totalUsage = usage
					}
					// 最终 chunk: 设置 finish_reason
					finishReason := "stop"
					if currentToolCallID != "" {
						finishReason = "tool_calls"
					}
					// 检查 incomplete 状态
					if respObj, ok := event["response"].(map[string]interface{}); ok {
						if status, _ := respObj["status"].(string); status == "incomplete" {
							finishReason = "length"
						}
					}
					finalChunk := map[string]interface{}{
						"id":      chunkID,
						"object":  "chat.completion.chunk",
						"created": time.Now().Unix(),
						"model":   model,
						"choices": []map[string]interface{}{{
							"index":         0,
							"delta":         map[string]interface{}{},
							"finish_reason": finishReason,
						}},
					}
					if err := writeChatSSEChunk(c, flusher, finalChunk); err != nil {
						progress.Finish("canceled")
						return nil, chatClientAbortError(c, err)
					}
					// 发送 [DONE]
					if _, err := fmt.Fprintf(c.Writer, "data: [DONE]\n\n"); err != nil {
						progress.Finish("canceled")
						return nil, chatClientAbortError(c, err)
					}
					if flusher != nil {
						flusher.Flush()
					}
					doneSent = true
				}
			}
		}

		if readErr != nil {
			// 真实读错误（非 io.EOF）：上游流被截断，不补 [DONE]、不记成功
			if !errors.Is(readErr, io.EOF) {
				progress.Finish("error")
				return nil, chatStreamReadError(c, readErr)
			}
			// 正常 EOF：客户端已断开则按取消返回，不补 [DONE]
			if ctxErr := chatClientAbortError(c, nil); ctxErr != nil {
				progress.Finish("canceled")
				return nil, ctxErr
			}
			break
		}
	}

	if !doneSent {
		fmt.Fprintf(c.Writer, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}

	progress.Finish("completed")
	return totalUsage, nil
}

// writeChatSSEChunk 将 Chat chunk 写为 SSE 格式并 flush，返回写给客户端的错误。
func writeChatSSEChunk(c *gin.Context, flusher http.Flusher, chunk map[string]interface{}) error {
	chunkBytes, _ := json.Marshal(chunk)
	if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", string(chunkBytes)); err != nil {
		return err
	}
	if flusher != nil {
		flusher.Flush()
	}
	return nil
}

// processClaudeChatStreamLine 处理单行 Claude SSE 并写出对应的 Chat chunk，
// 返回写给客户端的错误（客户端断开/写回失败）。
func processClaudeChatStreamLine(c *gin.Context, flusher http.Flusher, model string, line string, totalUsage **types.Usage, doneSent *bool) error {
	if !strings.HasPrefix(line, "data: ") {
		return nil
	}
	jsonData := strings.TrimPrefix(line, "data: ")
	if jsonData == "[DONE]" {
		if _, err := fmt.Fprintf(c.Writer, "data: [DONE]\n\n"); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		*doneSent = true
		return nil
	}

	var event map[string]interface{}
	if err := json.Unmarshal([]byte(jsonData), &event); err != nil {
		return nil
	}

	eventType, _ := event["type"].(string)
	switch eventType {
	case "content_block_delta":
		delta, ok := event["delta"].(map[string]interface{})
		if !ok {
			return nil
		}
		deltaType, _ := delta["type"].(string)
		switch deltaType {
		case "thinking_delta":
			thinking, _ := delta["thinking"].(string)
			if thinking == "" {
				return nil
			}
			return writeChatSSEChunk(c, flusher, map[string]interface{}{
				"id":      "chatcmpl-claude",
				"object":  "chat.completion.chunk",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]interface{}{{
					"index": 0,
					"delta": map[string]interface{}{
						"reasoning_content": thinking,
					},
					"finish_reason": nil,
				}},
			})
		case "text_delta":
			text, _ := delta["text"].(string)
			return writeChatSSEChunk(c, flusher, map[string]interface{}{
				"id":      "chatcmpl-claude",
				"object":  "chat.completion.chunk",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]interface{}{{
					"index": 0,
					"delta": map[string]interface{}{
						"content": text,
					},
					"finish_reason": nil,
				}},
			})
		}
	case "message_delta":
		stopChunk := map[string]interface{}{
			"id":      "chatcmpl-claude",
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]interface{}{{
				"index":         0,
				"delta":         map[string]interface{}{},
				"finish_reason": "stop",
			}},
		}
		if usage, ok := event["usage"].(map[string]interface{}); ok {
			inputTokens, _ := usage["input_tokens"].(float64)
			outputTokens, _ := usage["output_tokens"].(float64)
			*totalUsage = &types.Usage{InputTokens: int(inputTokens), OutputTokens: int(outputTokens)}
			stopChunk["usage"] = map[string]interface{}{
				"prompt_tokens":     int(inputTokens),
				"completion_tokens": int(outputTokens),
				"total_tokens":      int(inputTokens + outputTokens),
			}
		}
		return writeChatSSEChunk(c, flusher, stopChunk)
	case "message_start":
		if msg, ok := event["message"].(map[string]interface{}); ok {
			if usage, ok := msg["usage"].(map[string]interface{}); ok {
				inputTokens, _ := usage["input_tokens"].(float64)
				*totalUsage = &types.Usage{InputTokens: int(inputTokens), OutputTokens: 0}
			}
		}
	}
	return nil
}

// chatErrorResponse 返回 OpenAI 格式的错误响应
func chatErrorResponse(c *gin.Context, statusCode int, message string, code string) {
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"message": message,
			"type":    "server_error",
			"code":    code,
		},
	})
}

// handleAllChannelsFailed 处理所有渠道失败的情况
func handleAllChannelsFailed(c *gin.Context, failoverErr *common.FailoverError, lastError error) {
	if failoverErr != nil {
		// 跨协议上游：按入口协议包装错误体；原生路径原样透传上游正文
		if wrapped, ok := failoverErr.ClientBody(failoverErr.Status); ok {
			c.Data(failoverErr.Status, "application/json", wrapped)
			return
		}
		c.Data(failoverErr.Status, "application/json", failoverErr.Body)
		return
	}

	errMsg := "All channels failed"
	if lastError != nil {
		errMsg = lastError.Error()
	}

	chatErrorResponse(c, 503, errMsg, "service_unavailable")
}

// handleAllKeysFailed 处理所有 Key 失败的情况
func handleAllKeysFailed(c *gin.Context, failoverErr *common.FailoverError, lastError error) {
	if failoverErr != nil {
		// 跨协议上游：按入口协议包装错误体；原生路径原样透传上游正文
		if wrapped, ok := failoverErr.ClientBody(failoverErr.Status); ok {
			c.Data(failoverErr.Status, "application/json", wrapped)
			return
		}
		c.Data(failoverErr.Status, "application/json", failoverErr.Body)
		return
	}

	errMsg := "All API keys failed"
	if lastError != nil {
		errMsg = lastError.Error()
	}

	chatErrorResponse(c, 503, errMsg, "service_unavailable")
}

// injectGeminiThoughtSignatures 为 Gemini 上游注入 thought_signature
// Gemini 3 模型要求 assistant message 中每个 step 的第一个 tool_call 必须包含 thought_signature，
// 否则返回 400。对于没有 thought_signature 的 tool_calls，注入 dummy 值跳过验证。
// 参考: https://ai.google.dev/gemini-api/docs/thought-signatures
func injectGeminiThoughtSignatures(body []byte) []byte {
	var reqMap map[string]interface{}
	if err := json.Unmarshal(body, &reqMap); err != nil {
		return body
	}

	messages, ok := reqMap["messages"].([]interface{})
	if !ok {
		return body
	}

	modified := false
	for _, msg := range messages {
		msgMap, ok := msg.(map[string]interface{})
		if !ok {
			continue
		}

		role, _ := msgMap["role"].(string)
		if role != "assistant" {
			continue
		}

		toolCalls, ok := msgMap["tool_calls"].([]interface{})
		if !ok || len(toolCalls) == 0 {
			continue
		}

		// 只需要为第一个 tool_call 注入（parallel FC 只有第一个需要 signature）
		firstTC, ok := toolCalls[0].(map[string]interface{})
		if !ok {
			continue
		}

		// 检查是否已有 extra_content.google.thought_signature
		if hasThoughtSignature(firstTC) {
			continue
		}

		// 注入 dummy thought_signature，保留已有的 extra_content 字段
		extraContent, ok := firstTC["extra_content"].(map[string]interface{})
		if !ok {
			extraContent = map[string]interface{}{}
		}
		google, ok := extraContent["google"].(map[string]interface{})
		if !ok {
			google = map[string]interface{}{}
		}
		google["thought_signature"] = types.DummyThoughtSignature
		extraContent["google"] = google
		firstTC["extra_content"] = extraContent
		modified = true
	}

	if !modified {
		return body
	}

	result, err := json.Marshal(reqMap)
	if err != nil {
		return body
	}
	return result
}

// hasThoughtSignature 检查 tool_call 是否已包含 thought_signature
func hasThoughtSignature(toolCall map[string]interface{}) bool {
	extraContent, ok := toolCall["extra_content"].(map[string]interface{})
	if !ok {
		return false
	}
	google, ok := extraContent["google"].(map[string]interface{})
	if !ok {
		return false
	}
	sig, ok := google["thought_signature"].(string)
	return ok && sig != ""
}
