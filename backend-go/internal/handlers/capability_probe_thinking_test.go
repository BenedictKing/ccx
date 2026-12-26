package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/gin-gonic/gin"
)

// decodeProbeThinking 解析 Messages 探测请求体，返回 thinking 与 output_config（缺失时为 nil）。
func decodeProbeThinking(t *testing.T, body []byte) (map[string]interface{}, map[string]interface{}) {
	t.Helper()
	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("unmarshal body failed: %v", err)
	}
	thinking, _ := req["thinking"].(map[string]interface{})
	outputConfig, _ := req["output_config"].(map[string]interface{})
	return thinking, outputConfig
}

func decodeBuiltProbeBody(t *testing.T, req *http.Request) []byte {
	t.Helper()
	defer req.Body.Close()
	body, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read request body failed: %v", err)
	}
	return body
}

func TestBuildMessagesProbeBody_ThinkingFollowsModelThinkingMode(t *testing.T) {
	adaptiveThinking := map[string]interface{}{"type": "adaptive"}
	disabledThinking := map[string]interface{}{"type": "disabled"}
	lowEffort := map[string]interface{}{"effort": "low"}

	tests := []struct {
		name             string
		model            string
		channel          *config.UpstreamConfig
		wantThinking     map[string]interface{}
		wantOutputConfig map[string]interface{}
	}{
		{
			name:             "adaptive_always_on uses adaptive with low effort",
			model:            "claude-opus-5-5",
			wantThinking:     adaptiveThinking,
			wantOutputConfig: lowEffort,
		},
		{
			name:             "adaptive_only uses adaptive with low effort",
			model:            "claude-opus-4-8",
			wantThinking:     adaptiveThinking,
			wantOutputConfig: lowEffort,
		},
		{
			name:             "adaptive uses adaptive with low effort",
			model:            "claude-haiku-5-5",
			wantThinking:     adaptiveThinking,
			wantOutputConfig: lowEffort,
		},
		{
			name:             "between tools mode uses adaptive by default",
			model:            "claude-sonnet-5-5",
			wantThinking:     adaptiveThinking,
			wantOutputConfig: lowEffort,
		},
		{
			name:         "adaptive without registered low effort omits output_config",
			model:        "claude-mythos-preview",
			wantThinking: adaptiveThinking,
		},
		{
			name:         "extended keeps thinking disabled",
			model:        "claude-opus-4-5-20251101",
			wantThinking: disabledThinking,
		},
		{
			name:         "unknown model keeps thinking disabled",
			model:        "unknown-model",
			wantThinking: disabledThinking,
		},
		{
			name:         "thinking mode keeps enabled thinking",
			model:        "kimi-k2.7-code",
			wantThinking: map[string]interface{}{"type": "enabled", "effort": "high"},
		},
		{
			name:  "channel capability overrides builtin registry",
			model: "custom-adaptive",
			channel: &config.UpstreamConfig{
				ModelCapabilities: map[string]config.UpstreamModelCapability{
					"custom-adaptive": {ThinkingMode: "adaptive_always_on", ReasoningEfforts: []string{"low", "high"}},
				},
			},
			wantThinking:     adaptiveThinking,
			wantOutputConfig: lowEffort,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			thinking, outputConfig := decodeProbeThinking(t, buildMessagesProbeBody(tt.model, nil, tt.channel))
			if !reflect.DeepEqual(thinking, tt.wantThinking) {
				t.Fatalf("thinking=%#v, want %#v", thinking, tt.wantThinking)
			}
			if !reflect.DeepEqual(outputConfig, tt.wantOutputConfig) {
				t.Fatalf("output_config=%#v, want %#v", outputConfig, tt.wantOutputConfig)
			}
		})
	}
}

func TestBuildTestRequestWithModelAndReasoningEffort_MessagesAdaptiveOverride(t *testing.T) {
	channel := &config.UpstreamConfig{
		BaseURL: "https://example.com",
		APIKeys: []string{"test-key"},
	}

	for _, effort := range []string{"high", "xhigh"} {
		t.Run(effort, func(t *testing.T) {
			req, err := buildTestRequestWithModelAndReasoningEffort("messages", channel, "claude-opus-5-5", effort)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			thinking, outputConfig := decodeProbeThinking(t, decodeBuiltProbeBody(t, req))
			if !reflect.DeepEqual(thinking, map[string]interface{}{"type": "adaptive"}) {
				t.Fatalf("thinking=%#v, want only type=adaptive", thinking)
			}
			if !reflect.DeepEqual(outputConfig, map[string]interface{}{"effort": effort}) {
				t.Fatalf("output_config=%#v, want effort=%s", outputConfig, effort)
			}
		})
	}
}

func TestBuildTestRequestWithModelAndReasoningEffort_MessagesAdaptiveDisableOverride(t *testing.T) {
	channel := &config.UpstreamConfig{
		BaseURL: "https://example.com",
		APIKeys: []string{"test-key"},
	}

	tests := []struct {
		name         string
		model        string
		wantThinking map[string]interface{}
		wantOutput   map[string]interface{}
	}{
		{
			name:         "adaptive mode can disable at low effort",
			model:        "claude-haiku-5-5",
			wantThinking: map[string]interface{}{"type": "disabled"},
			wantOutput:   map[string]interface{}{"effort": "low"},
		},
		{
			name:         "adaptive always on minimizes effort without disabling thinking",
			model:        "claude-opus-5-5",
			wantThinking: map[string]interface{}{"type": "adaptive"},
			wantOutput:   map[string]interface{}{"effort": "low"},
		},
		{
			name:         "between tools mode disables upfront thinking",
			model:        "claude-sonnet-5-5",
			wantThinking: map[string]interface{}{"type": "between_tools"},
			wantOutput:   map[string]interface{}{"effort": "low"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := buildTestRequestWithModelAndReasoningEffort("messages", channel, tt.model, "off")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			thinking, outputConfig := decodeProbeThinking(t, decodeBuiltProbeBody(t, req))
			if !reflect.DeepEqual(thinking, tt.wantThinking) {
				t.Fatalf("thinking=%#v, want %#v", thinking, tt.wantThinking)
			}
			if !reflect.DeepEqual(outputConfig, tt.wantOutput) {
				t.Fatalf("output_config=%#v, want %#v", outputConfig, tt.wantOutput)
			}
		})
	}
}

func TestBuildTestRequestWithModelAndReasoningEffort_MessagesNonAdaptiveOverrideUnchanged(t *testing.T) {
	channel := &config.UpstreamConfig{
		BaseURL: "https://example.com",
		APIKeys: []string{"test-key"},
	}

	tests := []struct {
		name         string
		model        string
		effort       string
		wantThinking map[string]interface{}
	}{
		{
			name:         "unknown model enables thinking with override",
			model:        "unknown-model",
			effort:       "high",
			wantThinking: map[string]interface{}{"type": "enabled", "effort": "high"},
		},
		{
			name:         "thinking mode applies override effort",
			model:        "kimi-k2.7-code",
			effort:       "xhigh",
			wantThinking: map[string]interface{}{"type": "enabled", "effort": "xhigh"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := buildTestRequestWithModelAndReasoningEffort("messages", channel, tt.model, tt.effort)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			thinking, outputConfig := decodeProbeThinking(t, decodeBuiltProbeBody(t, req))
			if !reflect.DeepEqual(thinking, tt.wantThinking) {
				t.Fatalf("thinking=%#v, want %#v", thinking, tt.wantThinking)
			}
			if outputConfig != nil {
				t.Fatalf("output_config=%#v, want absent", outputConfig)
			}
		})
	}
}

func TestBuildTestRequestWithModel_MessagesCompositeKeepsAdaptiveThinking(t *testing.T) {
	channel := &config.UpstreamConfig{
		BaseURL: "https://example.com",
		APIKeys: []string{"test-key"},
	}

	req, err := buildTestRequestWithModel("messages->messages", channel, "claude-opus-5-5")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	thinking, outputConfig := decodeProbeThinking(t, decodeBuiltProbeBody(t, req))
	if !reflect.DeepEqual(thinking, map[string]interface{}{"type": "adaptive"}) {
		t.Fatalf("thinking=%#v, want only type=adaptive", thinking)
	}
	if !reflect.DeepEqual(outputConfig, map[string]interface{}{"effort": "low"}) {
		t.Fatalf("output_config=%#v, want effort=low", outputConfig)
	}
}

// 模拟要求 adaptive 请求形状的 Claude 上游，确保探测请求可通过其校验。
func TestExecuteModelTest_AdaptiveModelProbeSatisfiesUpstreamRequirement(t *testing.T) {
	resetCapabilityTestState(t)
	gin.SetMode(gin.TestMode)

	job := newCapabilityTestJob(0, "channel", "messages", "claude", []string{"messages"}, 10*time.Second, 10)
	job.Tests[0].ModelResults = []CapabilityModelJobResult{{Model: "claude-opus-5-5", Status: CapabilityModelStatusQueued, Lifecycle: CapabilityLifecyclePending, Outcome: CapabilityOutcomeUnknown}}
	capabilityJobs.create(job)

	store := metrics.NewChannelLogStore()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Thinking     map[string]interface{} `json:"thinking"`
			OutputConfig map[string]interface{} `json:"output_config"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Thinking) != 1 || body.Thinking["type"] != "adaptive" || len(body.OutputConfig) != 1 || body.OutputConfig["effort"] != "low" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"claude-opus-5-5 requires adaptive thinking; omit thinking or use thinking.type=adaptive and output_config.effort"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hello\"}}\n\n"))
	}))
	defer server.Close()

	configFile := filepath.Join(t.TempDir(), "config.json")
	initialConfig := `{
		"upstream": [{
			"name": "channel",
			"baseUrl": "REPLACE_ME",
			"apiKeys": ["test-key"],
			"serviceType": "claude"
		}]
	}`
	initialConfig = strings.Replace(initialConfig, "REPLACE_ME", server.URL, 1)
	if err := os.WriteFile(configFile, []byte(initialConfig), 0644); err != nil {
		t.Fatalf("write config failed: %v", err)
	}

	cfgManager, err := config.NewConfigManager(configFile, "")
	if err != nil {
		t.Fatalf("create config manager failed: %v", err)
	}
	defer cfgManager.Close()

	cfg := cfgManager.GetConfig()
	result := executeModelTest(context.Background(), &cfg.Upstream[0], "messages", "claude-opus-5-5", 5*time.Second, job.JobID, cfgManager, 0, "messages", "test-key", store)
	if !result.Success {
		t.Fatalf("result.Success=false, want true, error=%v", result.Error)
	}
}
