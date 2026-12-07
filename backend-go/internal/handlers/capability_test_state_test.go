package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

func TestStateAuditRetryRejectsReplacedCapabilityChannel(t *testing.T) {
	resetCapabilityTestState(t)
	gin.SetMode(gin.TestMode)
	attempted := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		select {
		case attempted <- req.Header.Get("Authorization"):
		default:
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"local fixture"}}`)
	}))
	defer upstream.Close()
	manager, err := config.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	for _, ch := range []config.UpstreamConfig{
		{Name: "fixture B", BaseURL: upstream.URL, ServiceType: "claude", APIKeys: []string{"fixture-b"}},
		{Name: "fixture A", BaseURL: upstream.URL, ServiceType: "claude", APIKeys: []string{"fixture-a"}},
	} {
		if err := manager.AddUpstream(ch); err != nil {
			t.Fatal(err)
		}
	}
	initial, err := getCapabilityTestChannel(manager, "messages", 0)
	if err != nil || initial.Name != "fixture A" {
		t.Fatal("setup: expected A at index 0", err)
	}
	job := newCapabilityTestJob(0, "fixture A", "messages", "claude", []string{"messages"}, 2*time.Second, 60)
	job.IdentityKey = resolveCapabilityIdentityKey(initial)
	job.ChannelUID = initial.ChannelUID
	job.Status, job.Lifecycle, job.Outcome = CapabilityJobStatusFailed, CapabilityLifecycleDone, CapabilityOutcomeFailed
	job.Tests[0].ModelResults = []CapabilityModelJobResult{{Model: "fixture-model", Status: CapabilityModelStatusFailed, Lifecycle: CapabilityLifecycleDone, Outcome: CapabilityOutcomeFailed}}
	capabilityJobs.create(job)
	if _, err := manager.RemoveUpstream(0, initial.ChannelUID); err != nil {
		t.Fatal(err)
	}
	replacement, err := getCapabilityTestChannel(manager, "messages", 0)
	if err != nil || resolveCapabilityIdentityKey(replacement) == job.IdentityKey {
		t.Fatal("setup: channel B must have a different identity")
	}

	r := gin.New()
	r.POST("/messages/channels/:id/capability-test/:jobId/retry", RetryCapabilityTestModel(manager, nil, "messages"))
	req := httptest.NewRequest(http.MethodPost, "/messages/channels/0/capability-test/"+job.JobID+"/retry", strings.NewReader(`{"protocol":"messages","model":"fixture-model"}`))
	req.Header.Set("Content-Type", "application/json")
	reply := httptest.NewRecorder()
	r.ServeHTTP(reply, req)
	if reply.Code != http.StatusNotFound && reply.Code != http.StatusConflict {
		select {
		case credential := <-attempted:
			if credential != "Bearer fixture-b" {
				t.Fatalf("setup: did not observe fixture B credential: %v", credential)
			}
			t.Fatalf("retry from channel A job was accepted (%d) and called channel B's local upstream", reply.Code)
		case <-time.After(3 * time.Second):
			t.Fatalf("retry from channel A job was accepted (%d, %s) instead of rejecting replaced channel B", reply.Code, reply.Body.String())
		}
	}
}

func TestStateAuditRetryHasOneAtomicClaim(t *testing.T) {
	resetCapabilityTestState(t)
	gin.SetMode(gin.TestMode)
	workerDone := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-workerDone:
		}
	}))
	defer upstream.Close()
	defer close(workerDone)
	manager, err := config.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := manager.AddUpstream(config.UpstreamConfig{Name: "fixture A", BaseURL: upstream.URL, ServiceType: "claude", APIKeys: []string{"fixture-a"}}); err != nil {
		t.Fatal(err)
	}
	initial, err := getCapabilityTestChannel(manager, "messages", 0)
	if err != nil {
		t.Fatal(err)
	}
	job := newCapabilityTestJob(0, "fixture A", "messages", "claude", []string{"messages"}, 1000*time.Millisecond, 60)
	job.IdentityKey = resolveCapabilityIdentityKey(initial)
	job.ChannelUID = initial.ChannelUID
	job.Status, job.Lifecycle, job.Outcome = CapabilityJobStatusFailed, CapabilityLifecycleDone, CapabilityOutcomeFailed
	job.Tests[0].ModelResults = []CapabilityModelJobResult{{Model: "fixture-model", Status: CapabilityModelStatusFailed, Lifecycle: CapabilityLifecycleDone, Outcome: CapabilityOutcomeFailed}}
	capabilityJobs.create(job)
	r := gin.New()
	r.POST("/messages/channels/:id/capability-test/:jobId/retry", RetryCapabilityTestModel(manager, nil, "messages"))

	blocked := make(chan struct{}, 2)
	release := make(chan struct{})
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			body := &auditGatedBody{Reader: strings.NewReader(`{"protocol":"messages","model":"fixture-model"}`), blocked: blocked, release: release}
			req := httptest.NewRequest(http.MethodPost, "/messages/channels/0/capability-test/"+job.JobID+"/retry", body)
			req.Header.Set("Content-Type", "application/json")
			reply := httptest.NewRecorder()
			r.ServeHTTP(reply, req)
			results <- reply.Code
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-blocked:
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("setup: two retries did not reach the validation boundary")
		}
	}
	close(release)
	first, second := <-results, <-results
	if !((first == http.StatusConflict && second == http.StatusOK) || (second == http.StatusConflict && first == http.StatusOK)) {
		t.Fatalf("both same-model retries were accepted from one terminal job (HTTP %d, %d); want one conflict", first, second)
	}
}

type auditGatedBody struct {
	*strings.Reader
	blocked chan struct{}
	release chan struct{}
	opened  bool
}

func (b *auditGatedBody) Read(p []byte) (int, error) {
	if !b.opened {
		b.opened = true
		b.blocked <- struct{}{}
		<-b.release
	}
	return b.Reader.Read(p)
}
func (b *auditGatedBody) Close() error { return nil }

func TestStateAuditCancelStopsActiveRetry(t *testing.T) {
	resetCapabilityTestState(t)
	gin.SetMode(gin.TestMode)
	entered := make(chan struct{}, 1)
	ctxCancelled := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			select {
			case ctxCancelled <- struct{}{}:
			default:
			}
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	manager, err := config.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err := manager.AddUpstream(config.UpstreamConfig{Name: "fixture A", BaseURL: server.URL, ServiceType: "claude", APIKeys: []string{"fixture-a"}}); err != nil {
		t.Fatal(err)
	}
	initial, err := getCapabilityTestChannel(manager, "messages", 0)
	if err != nil {
		t.Fatal(err)
	}
	job := newCapabilityTestJob(0, "fixture A", "messages", "claude", []string{"messages"}, 3*time.Second, 60)
	job.IdentityKey = resolveCapabilityIdentityKey(initial)
	job.ChannelUID = initial.ChannelUID
	job.Status, job.Lifecycle, job.Outcome = CapabilityJobStatusFailed, CapabilityLifecycleDone, CapabilityOutcomeFailed
	job.Tests[0].ModelResults = []CapabilityModelJobResult{{Model: "fixture-model", Status: CapabilityModelStatusFailed, Lifecycle: CapabilityLifecycleDone, Outcome: CapabilityOutcomeFailed}}
	capabilityJobs.create(job)
	r := gin.New()
	r.POST("/messages/channels/:id/capability-test/:jobId/retry", RetryCapabilityTestModel(manager, nil, "messages"))
	r.POST("/messages/channels/:id/capability-test/:jobId/cancel", CancelCapabilityTestJob(manager, "messages"))
	base := "/messages/channels/0/capability-test/" + job.JobID
	req := httptest.NewRequest(http.MethodPost, base+"/retry", strings.NewReader(`{"protocol":"messages","model":"fixture-model"}`))
	req.Header.Set("Content-Type", "application/json")
	retry := httptest.NewRecorder()
	r.ServeHTTP(retry, req)
	if retry.Code != http.StatusOK {
		t.Fatalf("setup: retry returned %d", retry.Code)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("setup: retry did not reach upstream")
	}
	cancel := httptest.NewRecorder()
	r.ServeHTTP(cancel, httptest.NewRequest(http.MethodPost, base+"/cancel", http.NoBody))
	after, _ := capabilityJobs.get(job.JobID)
	if cancel.Code != http.StatusOK || after.Status != CapabilityJobStatusCancelled {
		t.Fatalf("setup: cancellation was not acknowledged (HTTP %d, state=%s)", cancel.Code, after.Status)
	}
	select {
	case <-ctxCancelled:
	case <-time.After(time.Second):
		t.Fatal("cancel was acknowledged and job is cancelled, but the active retry context was not cancelled")
	}
}
