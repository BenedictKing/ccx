package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/chat"
	"github.com/BenedictKing/ccx/internal/handlers/gemini"
	"github.com/BenedictKing/ccx/internal/handlers/images"
	"github.com/BenedictKing/ccx/internal/handlers/messages"
	"github.com/BenedictKing/ccx/internal/handlers/responses"
	"github.com/BenedictKing/ccx/internal/handlers/vectors"
	"github.com/gin-gonic/gin"
)

func TestManualAPIKeyRoutesRetry(t *testing.T) {
	type handler func(*config.ConfigManager) gin.HandlerFunc
	for _, e := range []struct {
		protocol                 string
		add, remove, top, bottom handler
	}{
		{"messages", messages.AddApiKey, messages.DeleteApiKey, messages.MoveApiKeyToTop, messages.MoveApiKeyToBottom},
		{"responses", responses.AddApiKey, responses.DeleteApiKey, responses.MoveApiKeyToTop, responses.MoveApiKeyToBottom},
		{"chat", chat.AddApiKey, chat.DeleteApiKey, chat.MoveApiKeyToTop, chat.MoveApiKeyToBottom},
		{"gemini", gemini.AddApiKey, gemini.DeleteApiKey, gemini.MoveApiKeyToTop, gemini.MoveApiKeyToBottom},
		{"images", images.AddApiKey, images.DeleteApiKey, images.MoveApiKeyToTop, images.MoveApiKeyToBottom},
		{"vectors", vectors.AddApiKey, vectors.DeleteApiKey, vectors.MoveApiKeyToTop, vectors.MoveApiKeyToBottom},
	} {
		t.Run(e.protocol, func(t *testing.T) {
			f := newChannelDeleteFixture(t)
			f.cm.CloseWatcher()
			group := f.router.Group("/api/" + e.protocol + "/channels/:id/keys")
			group.POST("", e.add(f.cm))
			group.DELETE("/:apiKey", e.remove(f.cm))
			group.POST("/:apiKey/top", e.top(f.cm))
			group.POST("/:apiKey/bottom", e.bottom(f.cm))

			originalKey := e.protocol + "-a"
			for _, tc := range []struct {
				method, suffix, body string
				failure              int
				keys                 []string
			}{
				{http.MethodPost, "", `{"apiKey":"new"}`, 500, []string{originalKey, "new"}},
				{http.MethodPost, "/new/top", "", 400, []string{"new", originalKey}},
				{http.MethodPost, "/new/bottom", "", 400, []string{originalKey, "new"}},
				{http.MethodDelete, "/new", "", 500, []string{originalKey}},
			} {
				send := func() *httptest.ResponseRecorder {
					req := httptest.NewRequest(tc.method, "/api/"+e.protocol+"/channels/0/keys"+tc.suffix, strings.NewReader(tc.body))
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					f.router.ServeHTTP(w, req)
					return w
				}
				before := f.cm.GetConfig()
				// 保管已保存文件，在原路径放置目录使写盘失败；恢复同一路径后重放请求。
				held := filepath.Join(t.TempDir(), "held.json")
				if err := os.Rename(f.path, held); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(f.path, 0700); err != nil {
					t.Fatal(err)
				}
				w := send()
				if w.Code != tc.failure || !reflect.DeepEqual(f.cm.GetConfig(), before) {
					t.Fatalf("%s %s 持久化失败: HTTP %d %s", tc.method, tc.suffix, w.Code, w.Body)
				}
				if err := os.Remove(f.path); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(held, f.path); err != nil {
					t.Fatal(err)
				}
				w = send()
				if w.Code != http.StatusOK {
					t.Fatalf("同一请求重试: HTTP %d %s", w.Code, w.Body)
				}
				data, err := os.ReadFile(f.path)
				if err != nil {
					t.Fatal(err)
				}
				var saved config.Config
				if err := json.Unmarshal(data, &saved); err != nil {
					t.Fatal(err)
				}
				for _, cfg := range []config.Config{saved, f.cm.GetConfig()} {
					if got := config.UpstreamsForProtocol(cfg, e.protocol)[0].APIKeys; !slices.Equal(got, tc.keys) {
						t.Fatalf("重试后的 Key = %v，期望 %v", got, tc.keys)
					}
				}
			}
		})
	}
}
