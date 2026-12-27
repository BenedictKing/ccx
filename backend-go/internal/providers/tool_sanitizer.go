package providers

import (
	"encoding/json"
	"strings"

	"github.com/BenedictKing/ccx/internal/converters"
)

// sanitizeClaudeToolInput 用于修复上游模型偶发输出的“可选字段空字符串”问题。
// 目前已知 Read 工具的 pages 字段为空字符串会导致 Claude Code 工具执行器报错：
// <tool_use_error>Invalid pages parameter: ""</tool_use_error>
func sanitizeClaudeToolInput(toolName string, input interface{}) interface{} {
	if toolName != "Read" {
		return input
	}

	inputMap, ok := input.(map[string]interface{})
	if !ok {
		return input
	}

	if pages, ok := inputMap["pages"].(string); ok && strings.TrimSpace(pages) == "" {
		delete(inputMap, "pages")
	}

	return inputMap
}

// parseClaudeToolInput 将上游的工具参数字符串转换为 Claude tool_use 的 input。
// 无参工具的 arguments 可能是空串或 null，按空对象处理；解析失败时保留原始字符串，
// 避免静默丢失，便于下游客户端或日志看到上游返回的原文以便排查。
func parseClaudeToolInput(toolName string, argsJSON string) interface{} {
	if strings.TrimSpace(argsJSON) == "" {
		return map[string]interface{}{}
	}

	var input interface{}
	if err := converters.UnmarshalJSONPreserveNumbers([]byte(argsJSON), &input); err != nil {
		return argsJSON
	}
	if input == nil {
		return map[string]interface{}{}
	}
	return sanitizeClaudeToolInput(toolName, input)
}

func sanitizeClaudeToolArgsJSON(toolName string, argsJSON string) string {
	if strings.TrimSpace(argsJSON) == "" {
		return argsJSON
	}

	var input interface{}
	if err := converters.UnmarshalJSONPreserveNumbers([]byte(argsJSON), &input); err != nil {
		return argsJSON
	}

	sanitized := sanitizeClaudeToolInput(toolName, input)
	out, err := json.Marshal(sanitized)
	if err != nil {
		return argsJSON
	}
	return string(out)
}
