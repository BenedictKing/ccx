package chat

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

// Chat 原生入口的 stream_options 属于客户端：不添加，被上游拒绝时也不去掉重发。
func TestChatNativeStreamOptionsUntouched(t *testing.T) {
	for _, body := range []string{
		`{"model":"m","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"m","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`,
	} {
		var received []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			received = append(received, string(raw))
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"Unknown parameter: stream_options","type":"invalid_request_error"}}`)
		}))
		router := newChatTestRouter(t, config.UpstreamConfig{Name: "native", BaseURL: server.URL, APIKeys: []string{"key"}, ServiceType: "openai", Status: "active"})
		w := performChatHandlerRequest(t, router, body)
		server.Close()
		if w.Code != http.StatusBadRequest || len(received) != 1 || received[0] != body {
			t.Fatalf("status=%d upstream=%q client=%s", w.Code, received, w.Body)
		}
	}
}
