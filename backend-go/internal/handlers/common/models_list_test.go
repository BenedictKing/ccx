package common

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestParseModelsListItems(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantIDs []string
		wantErr string
	}{
		{name: "OpenAI data", body: `{"object":"list","data":[{"id":"gpt-5"},{"id":"gpt-5-mini"}]}`, wantIDs: []string{"gpt-5", "gpt-5-mini"}},
		{name: "空 data", body: `{"object":"list","data":[]}`, wantIDs: []string{}},
		{name: "Codex slug", body: `{"models":[{"slug":"glm-5.4","display_name":"glm-5.4"},{"slug":"glm-5-turbo"}]}`, wantIDs: []string{"glm-5.4", "glm-5-turbo"}},
		{name: "Gemini name", body: `{"models":[{"name":"models/gemini-2.5-pro"}]}`, wantIDs: []string{"gemini-2.5-pro"}},
		{name: "Gemini 空对象", body: `{}`, wantIDs: []string{}},
		{name: "data 为 null 时回退 models", body: `{"data":null,"models":[{"slug":"glm-5.3"}]}`, wantIDs: []string{"glm-5.3"}},
		{name: "智谱 200 错误体", body: `{"code":1000,"msg":"身份验证失败。","success":false}`, wantErr: "身份验证失败。"},
		{name: "OpenAI error.message", body: `{"error":{"message":"quota exceeded"}}`, wantErr: "quota exceeded"},
		{name: "字符串 error", body: `{"error":"bad key"}`, wantErr: "bad key"},
		{name: "无列表无错误", body: `{"foo":"bar"}`, wantErr: "没有模型列表"},
		{name: "非 JSON", body: `<html>`, wantErr: "不是有效 JSON"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := ParseModelsListItems([]byte(tt.body))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want contains %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			ids := make([]string, 0, len(items))
			for _, item := range items {
				ids = append(ids, item.ID)
			}
			if strings.Join(ids, ",") != strings.Join(tt.wantIDs, ",") {
				t.Fatalf("ids = %v, want %v", ids, tt.wantIDs)
			}
		})
	}
}

func TestNormalizeModelsListBody(t *testing.T) {
	openAI := `{"object":"list","data":[{"id":"gpt-5","owned_by":"openai"}]}`
	got, err := NormalizeModelsListBody([]byte(openAI))
	if err != nil || string(got) != openAI {
		t.Fatalf("OpenAI 格式应原样返回, got=%s err=%v", got, err)
	}

	got, err = NormalizeModelsListBody([]byte(`{"models":[{"slug":"glm-5.4","display_name":"GLM 5.4"}]}`))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	var resp struct {
		Object string `json:"object"`
		Data   []struct {
			ID          string `json:"id"`
			Object      string `json:"object"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(got, &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Object != "list" || len(resp.Data) != 1 || resp.Data[0].ID != "glm-5.4" || resp.Data[0].Object != "model" || resp.Data[0].DisplayName != "GLM 5.4" {
		t.Fatalf("unexpected normalized body: %s", got)
	}
}

func TestWriteModelsListResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantBody   string
	}{
		{name: "Codex 转换", status: http.StatusOK, body: `{"models":[{"slug":"glm-5.4"}]}`, wantStatus: http.StatusOK, wantBody: `"id":"glm-5.4"`},
		{name: "200 错误体转 502", status: http.StatusOK, body: `{"code":1000,"msg":"身份验证失败。","success":false}`, wantStatus: http.StatusBadGateway, wantBody: "身份验证失败。"},
		{name: "非 2xx 透传", status: http.StatusTooManyRequests, body: `{"error":"rate"}`, wantStatus: http.StatusTooManyRequests, wantBody: `{"error":"rate"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			WriteModelsListResponse(c, tt.status, []byte(tt.body))
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d, body=%s", w.Code, tt.wantStatus, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), tt.wantBody) {
				t.Fatalf("body = %s, want contains %s", w.Body.String(), tt.wantBody)
			}
		})
	}
}
