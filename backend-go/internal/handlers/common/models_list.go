package common

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// ModelListItem 是从上游 /models 响应中识别出的单个模型。
type ModelListItem struct {
	ID          string
	DisplayName string
}

// ParseModelsListItems 识别上游 /models 响应中的模型列表。
// 支持 OpenAI 兼容 data[].id、Codex 模型目录 models[].slug 与 Gemini models[].name。
// 响应无法识别为模型列表时返回错误，错误信息优先使用上游给出的错误文本。
func ParseModelsListItems(body []byte) ([]ModelListItem, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, errors.New("上游返回的不是有效 JSON")
	}

	for _, field := range []string{"data", "models"} {
		var entries []json.RawMessage
		if json.Unmarshal(raw[field], &entries) != nil || entries == nil {
			continue
		}
		items := make([]ModelListItem, 0, len(entries))
		for _, entry := range entries {
			if item, ok := parseModelListEntry(entry); ok {
				items = append(items, item)
			}
		}
		return items, nil
	}

	if msg := upstreamErrorMessage(raw); msg != "" {
		return nil, errors.New("上游返回错误: " + msg)
	}
	// Gemini 无模型时可能返回空对象 {}
	if len(raw) == 0 {
		return []ModelListItem{}, nil
	}
	return nil, errors.New("上游响应中没有模型列表")
}

func parseModelListEntry(entry json.RawMessage) (ModelListItem, bool) {
	var name string
	if json.Unmarshal(entry, &name) == nil {
		name = normalizeModelID(name)
		return ModelListItem{ID: name}, name != ""
	}

	var fields struct {
		ID          string `json:"id"`
		Slug        string `json:"slug"`
		Name        string `json:"name"`
		Model       string `json:"model"`
		DisplayName string `json:"display_name"`
	}
	if json.Unmarshal(entry, &fields) != nil {
		return ModelListItem{}, false
	}
	for _, candidate := range []string{fields.ID, fields.Slug, fields.Name, fields.Model} {
		if id := normalizeModelID(candidate); id != "" {
			return ModelListItem{ID: id, DisplayName: strings.TrimSpace(fields.DisplayName)}, true
		}
	}
	return ModelListItem{}, false
}

func normalizeModelID(value string) string {
	return strings.TrimPrefix(strings.TrimSpace(value), "models/")
}

// upstreamErrorMessage 提取 2xx 错误体中的错误文本，兼容 msg、message、error.message 与字符串 error。
func upstreamErrorMessage(raw map[string]json.RawMessage) string {
	for _, field := range []string{"msg", "message", "error"} {
		var text string
		if json.Unmarshal(raw[field], &text) == nil && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	var nested struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw["error"], &nested) == nil {
		return strings.TrimSpace(nested.Message)
	}
	return ""
}

// NormalizeModelsListBody 将上游 2xx /models 响应统一为 OpenAI 兼容格式。
// 已是 data 数组时原样返回，以保留上游附带的元数据。
func NormalizeModelsListBody(body []byte) ([]byte, error) {
	items, err := ParseModelsListItems(body)
	if err != nil {
		return nil, err
	}

	var probe struct {
		Data []json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &probe) == nil && probe.Data != nil {
		return body, nil
	}

	type modelEntry struct {
		ID          string `json:"id"`
		Object      string `json:"object"`
		DisplayName string `json:"display_name,omitempty"`
	}
	entries := make([]modelEntry, 0, len(items))
	for _, item := range items {
		entries = append(entries, modelEntry{ID: item.ID, Object: "model", DisplayName: item.DisplayName})
	}
	return json.Marshal(map[string]any{"object": "list", "data": entries})
}

// ModelsListErrorPayload 构造无法识别模型列表时的管理端错误响应体。
func ModelsListErrorPayload(err error, body []byte) gin.H {
	return gin.H{"error": err.Error(), "details": string(body)}
}

// WriteModelsListResponse 写出管理端模型列表响应：2xx 统一为 OpenAI 兼容格式，
// 无法识别时返回 502；非 2xx 原样透传。
func WriteModelsListResponse(c *gin.Context, statusCode int, body []byte) {
	if statusCode < 200 || statusCode >= 300 {
		c.Data(statusCode, "application/json", body)
		return
	}
	normalized, err := NormalizeModelsListBody(body)
	if err != nil {
		c.JSON(http.StatusBadGateway, ModelsListErrorPayload(err, body))
		return
	}
	c.Data(http.StatusOK, "application/json", normalized)
}
