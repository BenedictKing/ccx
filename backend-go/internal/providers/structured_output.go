package providers

import (
	"bytes"
	"encoding/json"

	"github.com/BenedictKing/ccx/internal/types"
)

// structuredOutputName 是 Chat/Responses 要求的 schema 名称；Messages 协议没有对应字段。
const structuredOutputName = "output"

// claudeStructuredOutputSchema 提取 Messages 结构化输出的 JSON Schema 原始字节。
// GA 字段 output_config.format 优先，缺失时兼容旧 beta 字段 output_format；
// 仅支持 type=json_schema 且 schema 为 JSON 对象，其余形态返回 nil。
func claudeStructuredOutputSchema(req *types.ClaudeRequest) json.RawMessage {
	format := req.OutputFormat
	var cfg struct {
		Format json.RawMessage `json:"format"`
	}
	if len(req.OutputConfig) > 0 && json.Unmarshal(req.OutputConfig, &cfg) == nil &&
		len(cfg.Format) > 0 && string(cfg.Format) != "null" {
		format = cfg.Format
	}
	if len(format) == 0 {
		return nil
	}

	var parsed struct {
		Type   string          `json:"type"`
		Schema json.RawMessage `json:"schema"`
	}
	if json.Unmarshal(format, &parsed) != nil || parsed.Type != "json_schema" {
		return nil
	}
	schema := bytes.TrimSpace(parsed.Schema)
	if len(schema) == 0 || schema[0] != '{' {
		return nil
	}
	return schema
}
