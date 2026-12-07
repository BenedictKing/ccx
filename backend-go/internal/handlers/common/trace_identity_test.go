package common_test

import (
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/handlers/common"
	"github.com/BenedictKing/ccx/internal/metrics"
	"github.com/BenedictKing/ccx/internal/scheduler"
	"github.com/BenedictKing/ccx/internal/session"
	"github.com/BenedictKing/ccx/internal/warmup"
)

func TestStateAuditCompletedRequestKeepsItsChannelIdentity(t *testing.T) {
	cfg, err := config.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cfg.Close()
	for _, ch := range []config.UpstreamConfig{
		{Name: "fixture B", BaseURL: "https://b.invalid", ServiceType: "claude", APIKeys: []string{"fixture-b"}, Status: "active", Priority: 2},
		{Name: "fixture A", BaseURL: "https://a.invalid", ServiceType: "claude", APIKeys: []string{"fixture-a"}, Status: "active", Priority: 1},
	} {
		if err := cfg.AddUpstream(ch); err != nil {
			t.Fatal(err)
		}
	}
	data := cfg.GetConfig()
	mm := metrics.NewMetricsManager()
	defer mm.Stop()
	aff := session.NewTraceAffinityManager()
	defer aff.Stop()
	sch := scheduler.NewChannelScheduler(cfg, mm, mm, mm, mm, mm, aff, warmup.NewURLManager(30*time.Second, 3))
	c := newTestGinContext(httptest.NewRecorder())
	c.Set("lastUserMessage", "fixture")
	called := false
	common.HandleMultiChannelFailover(c, config.NewEnvConfig(), sch, scheduler.ChannelKindMessages, "Messages", "fixture-session", "claude-fixture", "", func(sel *scheduler.SelectionResult) common.MultiChannelAttemptResult {
		called = true
		if sel.Upstream.ChannelUID != data.Upstream[0].ChannelUID {
			t.Fatal("setup: first selection did not pick fixture A")
		}
		if _, err := cfg.RemoveUpstream(0, sel.Upstream.ChannelUID); err != nil {
			t.Fatal(err)
		}
		return common.MultiChannelAttemptResult{Handled: true, Attempted: true, SuccessKey: "fixture-a"}
	}, nil, nil)
	if !called {
		t.Fatal("setup: did not reach selected attempt")
	}
	for _, preferred := range aff.GetAll() {
		if preferred.ChannelUID == data.Upstream[1].ChannelUID {
			t.Fatal("an in-flight success from deleted channel A set trace affinity to unrelated channel B now occupying index 0")
		}
	}
}
