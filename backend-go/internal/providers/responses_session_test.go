package providers

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/types"
)

func convertSessionRequest(t *testing.T, provider *ResponsesProvider, upstreamType, raw string) (string, error) {
	t.Helper()
	body := []byte(raw)
	c := newGinContext(http.MethodPost, "/v1/responses", body, t.Context())
	upstream := &config.UpstreamConfig{ServiceType: upstreamType, BaseURL: "http://example.invalid"}
	req, _, err := provider.ConvertBodyToProviderRequest(c, upstream, "test", body, c.Request.URL.Path)
	if err != nil {
		return "", err
	}
	defer req.Body.Close()
	data, err := io.ReadAll(req.Body)
	return string(data), err
}

func TestResponsesProviderStatelessRequests(t *testing.T) {
	for _, kind := range []string{"responses", "copilot"} {
		if p := GetProvider(kind).(*ResponsesProvider); p.SessionManager != nil {
			t.Errorf("GetProvider(%q) 创建了私有会话管理器", kind)
		}
	}
	p := &ResponsesProvider{}
	const next = `{ "model":"m", "previous_response_id":"resp_other", "store":false, "input":"next" }`
	if body, err := convertSessionRequest(t, p, "responses", next); err != nil || body != next {
		t.Fatalf("原生续轮 body=%q err=%v", body, err)
	}
	if body, err := convertSessionRequest(t, p, "openai", `{"model":"m","input":"first turn"}`); err != nil || !strings.Contains(body, "first turn") {
		t.Fatalf("无状态转换 body=%q err=%v", body, err)
	}
	const missing = "get session failed: 未找到 responseID 对应的会话: resp_other"
	empty := &ResponsesProvider{SessionManager: session.NewSessionManager(time.Hour, 100, 100000)}
	for _, provider := range []*ResponsesProvider{p, empty} {
		if _, err := convertSessionRequest(t, provider, "openai", next); err == nil || err.Error() != missing {
			t.Fatalf("未知 ID 的跨协议续轮 err=%v, want %q", err, missing)
		}
	}
	if p.SessionManager != nil {
		t.Fatal("转换请求时创建了私有会话管理器")
	}
}

func TestResponsesProviderUsesOnlyInjectedHistory(t *testing.T) {
	const next = `{"model":"m","previous_response_id":"same-id","input":"new turn","store":false}`
	owners := map[string]*session.SessionManager{
		"first owner history":  session.NewSessionManager(time.Hour, 100, 100000),
		"second owner history": session.NewSessionManager(time.Hour, 100, 100000),
	}
	for history, sm := range owners {
		sm.CreateCompactedSession("same-id", []types.ResponsesItem{{Type: "message", Role: "user", Content: history}}, 1)
	}
	for history, sm := range owners {
		body, err := convertSessionRequest(t, &ResponsesProvider{SessionManager: sm}, "openai", next)
		if err != nil || !strings.Contains(body, history) || !strings.Contains(body, "new turn") {
			t.Fatalf("未使用注入的历史 %q: body=%q err=%v", history, body, err)
		}
		saved, err := sm.GetSessionByResponseID("same-id")
		if err != nil || len(saved.Messages) != 1 || saved.Messages[0].Content != history {
			t.Fatalf("转换改变了历史: session=%+v err=%v", saved, err)
		}
	}
	if _, err := convertSessionRequest(t, &ResponsesProvider{}, "openai", next); err == nil {
		t.Fatal("无管理器的 provider 读取到了其他所有者的历史")
	}
}

func TestResponsesProvider_BuildProviderRequestBody_DoesNotCreateSessionWithoutPreviousResponseID(t *testing.T) {
	manager := session.NewSessionManager(time.Hour, 100, 100000)
	provider := &ResponsesProvider{SessionManager: manager}
	upstream := &config.UpstreamConfig{ServiceType: "openai"}

	_, _, err := provider.buildProviderRequestBody(nil, "/v1/responses", []byte(`{"model":"gpt-5","input":"hello"}`), upstream)
	if err != nil {
		t.Fatalf("buildProviderRequestBody() err = %v", err)
	}

	stats := manager.GetStats()
	if got := stats["total_sessions"]; got != 0 {
		t.Fatalf("total_sessions = %v, want 0", got)
	}
}
