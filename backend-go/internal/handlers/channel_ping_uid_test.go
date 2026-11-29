package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/chat"
	"github.com/BenedictKing/ccx/internal/handlers/gemini"
	"github.com/BenedictKing/ccx/internal/handlers/images"
	"github.com/BenedictKing/ccx/internal/handlers/messages"
	"github.com/BenedictKing/ccx/internal/handlers/responses"
	"github.com/BenedictKing/ccx/internal/handlers/vectors"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChannelPingReturnsMeasuredUID(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	for _, tc := range []struct {
		protocol, field string
		single, batch   func(*config.ConfigManager) gin.HandlerFunc
		wrapped         bool
	}{
		{"messages", "upstream", messages.PingChannel, messages.PingAllChannels, false},
		{"responses", "responsesUpstream", responses.PingChannel, responses.PingAllChannels, false},
		{"chat", "chatUpstream", chat.PingChannel, chat.PingAllChannels, true},
		{"gemini", "geminiUpstream", gemini.PingChannel, gemini.PingAllChannels, true},
		{"images", "imagesUpstream", images.PingChannel, images.PingAllChannels, true},
		{"vectors", "vectorsUpstream", vectors.PingChannel, vectors.PingAllChannels, true},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			channels := []config.UpstreamConfig{
				{Name: "same", ChannelUID: "missing-url"},
				{Name: "same", ChannelUID: "reachable", BaseURLs: []string{upstream.URL + "/a", upstream.URL + "/b"}},
			}
			data, err := json.Marshal(map[string][]config.UpstreamConfig{tc.field: channels})
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "config.json")
			require.NoError(t, os.WriteFile(path, data, 0o600))
			cm, err := config.NewConfigManager(path, "")
			require.NoError(t, err)
			t.Cleanup(func() { _ = cm.Close() })
			router := gin.New()
			route := "/api/" + tc.protocol + "/ping"
			router.GET(route+"/:id", tc.single(cm))
			router.GET(route, tc.batch(cm))
			get := func(path string, dst any) {
				t.Helper()
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
				require.Equal(t, http.StatusOK, w.Code, "GET %s: %s", path, w.Body)
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), dst))
			}
			type result struct {
				ID         int    `json:"id"`
				ChannelUID string `json:"channelUid"`
				Success    bool   `json:"success"`
			}
			want := []result{{ID: 0, ChannelUID: "missing-url"}, {ID: 1, ChannelUID: "reachable", Success: true}}
			for _, expected := range want {
				var row result
				get(route+"/"+strconv.Itoa(expected.ID), &row)
				require.Equal(t, expected.ChannelUID, row.ChannelUID)
				require.Equal(t, expected.Success, row.Success)
			}
			var rows []result
			if tc.wrapped {
				var batch struct{ Channels []result }
				get(route, &batch)
				rows = batch.Channels
			} else {
				get(route, &rows)
			}
			require.ElementsMatch(t, want, rows)
		})
	}
}
