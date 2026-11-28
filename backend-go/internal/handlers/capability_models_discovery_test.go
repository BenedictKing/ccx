package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers"
	"github.com/BenedictKing/ccx/internal/handlers/messages"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestModelsHandlerUsesNativeResponsesCapabilitySnapshot(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const model = "native-verified-responses"
	var nativeRuns atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/responses":
			nativeRuns.Add(1)
			var request struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != model {
				t.Errorf("native probe model=%q, err=%v", request.Model, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n"))
			_, _ = w.Write([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"))
		default:
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)
	channel := config.UpstreamConfig{
		Name: "responses-only", RoutePrefix: "scoped", ServiceType: "responses",
		BaseURL: upstream.URL, APIKeys: []string{"upstream-key"},
	}
	data, err := json.Marshal(config.Config{ResponsesUpstream: []config.UpstreamConfig{channel}})
	require.NoError(t, err)
	configFile := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(configFile, data, 0o600))
	cfgManager, err := config.NewConfigManager(configFile, "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = cfgManager.Close() })

	router := gin.New()
	router.POST("/responses/channels/:id/capability-test", handlers.TestChannelCapability(cfgManager, nil, "responses"))
	handler := messages.ModelsHandler(&config.EnvConfig{ProxyAccessKey: "list-key"}, cfgManager, nil, handlers.NativeCapabilityModelIDs)
	router.GET("/v1/models", handler)
	router.GET("/:routePrefix/v1/models", handler)
	list := func(path, pin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer list-key")
		if pin != "" {
			req.Header.Set("X-Channel", pin)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, http.StatusServiceUnavailable, list("/scoped/v1/models", "").Code)

	probe := httptest.NewRequest(http.MethodPost, "/responses/channels/0/capability-test",
		strings.NewReader(`{"targetProtocols":["responses"],"sourceTab":"responses","models":["`+model+`"],"rpm":60}`))
	probe.Header.Set("Content-Type", "application/json")
	probeResponse := httptest.NewRecorder()
	router.ServeHTTP(probeResponse, probe)
	require.Equal(t, http.StatusOK, probeResponse.Code, probeResponse.Body.String())
	require.Eventually(t, func() bool {
		ids := handlers.NativeCapabilityModelIDs("responses", &channel)
		return len(ids) == 1 && ids[0] == model
	}, 3*time.Second, 10*time.Millisecond)

	result := list("/scoped/v1/models", channel.Name)
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	var models messages.ModelsResponse
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &models))
	require.Len(t, models.Data, 1)
	require.Equal(t, model, models.Data[0].ID)
	require.Equal(t, http.StatusNotFound, list("/v1/models", "").Code)
	require.Equal(t, http.StatusNotFound, list("/scoped/v1/models", "other").Code)

	require.EqualValues(t, 1, nativeRuns.Load())
}
