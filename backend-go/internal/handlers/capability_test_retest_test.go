package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

func TestBuildTestRequestWithModelAndReasoningEffort_ResponsesOverride(t *testing.T) {
	channel := &config.UpstreamConfig{
		BaseURL: "https://example.com",
		APIKeys: []string{"test-key"},
	}

	req, err := buildTestRequestWithModelAndReasoningEffort("responses", channel, "deepseek-flash", "xhigh")
	if err != nil {
		t.Fatalf("build request failed: %v", err)
	}
	defer req.Body.Close()

	var body struct {
		Model     string `json:"model"`
		Reasoning struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		t.Fatalf("decode request body failed: %v", err)
	}
	if body.Model != "deepseek-flash" {
		t.Fatalf("model=%q, want deepseek-flash", body.Model)
	}
	if body.Reasoning.Effort != "xhigh" {
		t.Fatalf("reasoning effort=%q, want xhigh", body.Reasoning.Effort)
	}
}

func TestCapabilityRetest_ForceBypassesCacheAndPreservesReasoningEffort(t *testing.T) {
	resetCapabilityTestState(t)
	gin.SetMode(gin.TestMode)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid request"}}`))
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "config.json")
	configJSON := fmt.Sprintf(`{"upstream":[{"name":"channel","serviceType":"claude","baseUrl":%q,"apiKeys":["test"]}]}`, server.URL)
	if err := os.WriteFile(configFile, []byte(configJSON), 0644); err != nil {
		t.Fatalf("write config failed: %v", err)
	}
	cfgManager, err := config.NewConfigManager(configFile, "")
	if err != nil {
		t.Fatalf("create config manager failed: %v", err)
	}
	defer cfgManager.Close()

	cfg := cfgManager.GetConfig()
	channel := cfg.Upstream[0]
	protocols := []string{"responses"}
	models := []string{"deepseek-flash"}
	cacheKey := buildCapabilityCacheKey(server.URL, "test", channel.ServiceType, protocols, models, "", "xhigh")
	setCapabilityCache(cacheKey, CapabilityTestResponse{
		Tests:               []ProtocolTestResult{{Protocol: "responses", Success: true, TestedAt: time.Now().Format(time.RFC3339Nano)}},
		CompatibleProtocols: protocols,
	})

	r := gin.New()
	r.POST("/messages/channels/:id/capability-test", TestChannelCapability(cfgManager, nil, "messages"))
	body := `{"targetProtocols":["responses"],"models":["deepseek-flash"],"reasoningEffort":"xhigh","force":true,"timeout":10000}`
	req := httptest.NewRequest(http.MethodPost, "/messages/channels/0/capability-test", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, want=%d, body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	var resp struct {
		Job CapabilityTestJob `json:"job"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}
	if resp.Job.CacheHit {
		t.Fatal("force retest unexpectedly returned cached result")
	}
	if resp.Job.ReasoningEffort != "xhigh" {
		t.Fatalf("reasoningEffort=%q, want xhigh", resp.Job.ReasoningEffort)
	}
	if len(resp.Job.Tests) != 1 || len(resp.Job.Tests[0].ModelResults) != 1 || resp.Job.Tests[0].ModelResults[0].Model != "deepseek-flash" {
		t.Fatalf("unexpected job models: %+v", resp.Job.Tests)
	}
}

// 先单测一个模型，再在同一任务上逐个测试映射到同一实际模型的其他源别名，
// 新追加的条目也必须得到最终状态，不能停留在空状态而被界面显示为失败。
func TestCapabilityRetest_AppendedAliasOfSameActualModelGetsResult(t *testing.T) {
	resetCapabilityTestState(t)
	gin.SetMode(gin.TestMode)

	const actualModel = "local/qwen4-35b-a3b-q8"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != actualModel {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"hello\"}}\n\n"))
	}))
	defer server.Close()

	cfgManager, err := config.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatalf("create config manager failed: %v", err)
	}
	defer cfgManager.Close()
	if err := cfgManager.AddUpstream(config.UpstreamConfig{
		Name: "local", BaseURL: server.URL, ServiceType: "claude", APIKeys: []string{"test"},
		ModelMapping:      map[string]string{"haiku": actualModel, "opus": actualModel, "sonnet": actualModel},
		ModelCapabilities: map[string]config.UpstreamModelCapability{actualModel: {}},
	}); err != nil {
		t.Fatalf("add upstream failed: %v", err)
	}

	r := gin.New()
	r.POST("/messages/channels/:id/capability-test", TestChannelCapability(cfgManager, nil, "messages"))
	r.POST("/messages/channels/:id/capability-test/:jobId/retry", RetryCapabilityTestModel(cfgManager, nil, "messages"))
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	const base = "/messages/channels/0/capability-test"
	const protocol = "messages->messages"
	started := post(base, `{"targetProtocols":["messages->messages"],"models":["claude-sonnet-5-6"],"sourceTab":"messages","rpm":60,"timeout":10000}`)
	if started.Code != http.StatusOK {
		t.Fatalf("start status=%d, body=%s", started.Code, started.Body.String())
	}
	var resp struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(started.Body.Bytes(), &resp); err != nil || resp.JobID == "" {
		t.Fatalf("decode start response: err=%v, body=%s", err, started.Body.String())
	}

	waitIdle := func() *CapabilityTestJob {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			capabilityJobs.RLock()
			job := capabilityJobs.jobs[resp.JobID]
			busy := job == nil || job.worker != nil
			capabilityJobs.RUnlock()
			if !busy {
				current, _ := capabilityJobs.get(resp.JobID)
				return current
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("capability test worker did not finish")
		return nil
	}
	assertAllSuccess := func(want ...string) {
		t.Helper()
		job := waitIdle()
		if len(job.Tests) != 1 || job.Tests[0].Protocol != protocol || len(job.Tests[0].ModelResults) != len(want) {
			t.Fatalf("unexpected tests: %+v", job.Tests)
		}
		for i, result := range job.Tests[0].ModelResults {
			if result.Model != want[i] || result.ActualModel != actualModel {
				t.Errorf("result[%d] model=%q actualModel=%q, want %q -> %q", i, result.Model, result.ActualModel, want[i], actualModel)
			}
			if result.Status != CapabilityModelStatusSuccess || result.Lifecycle != CapabilityLifecycleDone || result.Outcome != CapabilityOutcomeSuccess {
				t.Errorf("model %s status=%q lifecycle=%q outcome=%q, want success", result.Model, result.Status, result.Lifecycle, result.Outcome)
			}
		}
		if job.Tests[0].SuccessCount != len(want) {
			t.Errorf("successCount=%d, want %d", job.Tests[0].SuccessCount, len(want))
		}
	}

	assertAllSuccess("claude-sonnet-5-6")
	tested := []string{"claude-sonnet-5-6"}
	for _, model := range []string{"claude-haiku-5-5", "claude-opus-5-5"} {
		if w := post(base+"/"+resp.JobID+"/retry", fmt.Sprintf(`{"protocol":%q,"model":%q}`, protocol, model)); w.Code != http.StatusOK {
			t.Fatalf("retry %s status=%d, body=%s", model, w.Code, w.Body.String())
		}
		tested = append(tested, model)
		assertAllSuccess(tested...)
	}
}
