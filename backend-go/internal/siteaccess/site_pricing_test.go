package siteaccess

import (
	"context"
	"math"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
)

func ptrFloat(v float64) *float64 { return &v }

func TestSiteModelPricesForChannel(t *testing.T) {
	items := []NewApiPricingItem{
		{ModelName: "token-model", ModelRatio: 1.5, CompletionRatio: 5, CacheRatio: ptrFloat(0.1), CreateCacheRatio: ptrFloat(2), EnableGroups: []string{"vip"}},
		{ModelName: "default-cache", ModelRatio: 1, CompletionRatio: 4, EnableGroups: []string{"all"}},
		{ModelName: "other-group", ModelRatio: 1, CompletionRatio: 1, EnableGroups: []string{"default"}},
		{ModelName: "per-call", QuotaType: 1, EnableGroups: []string{"all"}},
		{ModelName: "expr", ModelRatio: 1, CompletionRatio: 1, BillingExpr: "input * 2", EnableGroups: []string{"all"}},
		{ModelName: "negative", ModelRatio: -1, CompletionRatio: 1, EnableGroups: []string{"all"}},
		{ModelName: "nan-cache", ModelRatio: 1, CompletionRatio: 1, CacheRatio: ptrFloat(math.NaN()), EnableGroups: []string{"all"}},
		{ModelName: "mapped-target", ModelRatio: 0.5, CompletionRatio: 2, EnableGroups: []string{"all"}},
	}
	tests := []struct {
		name    string
		channel config.UpstreamConfig
		want    map[string]config.SiteModelPrice
	}{
		{
			name:    "group filter, defaults and skipped billing modes",
			channel: config.UpstreamConfig{SiteGroup: "vip"},
			want: map[string]config.SiteModelPrice{
				"token-model":   {Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 6},
				"default-cache": {Input: 2, Output: 8, CacheRead: 2, CacheWrite: 2.5},
				"mapped-target": {Input: 1, Output: 2, CacheRead: 1, CacheWrite: 1.25},
			},
		},
		{
			name:    "supported models restrict snapshot but keep mapping targets",
			channel: config.UpstreamConfig{SiteGroup: "vip", SupportedModels: []string{"token-model"}, ModelMapping: map[string]string{"alias": "mapped-target"}},
			want: map[string]config.SiteModelPrice{
				"token-model":   {Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 6},
				"mapped-target": {Input: 1, Output: 2, CacheRead: 1, CacheWrite: 1.25},
			},
		},
		{
			name:    "channel without site group is not group filtered",
			channel: config.UpstreamConfig{SupportedModels: []string{"other-group"}},
			want: map[string]config.SiteModelPrice{
				"other-group": {Input: 2, Output: 2, CacheRead: 2, CacheWrite: 2.5},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := siteModelPricesForChannel(items, tt.channel)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d prices %+v, want %+v", len(got), got, tt.want)
			}
			for model, want := range tt.want {
				price, ok := got[model]
				if !ok {
					t.Fatalf("missing %s in %+v", model, got)
				}
				for _, pair := range [][2]float64{{price.Input, want.Input}, {price.Output, want.Output}, {price.CacheRead, want.CacheRead}, {price.CacheWrite, want.CacheWrite}} {
					if math.Abs(pair[0]-pair[1]) > 1e-9 {
						t.Fatalf("%s price = %+v, want %+v", model, price, want)
					}
				}
			}
		})
	}
}

func TestReconcileAccount_SyncsSitePricingAndKeepsSnapshotOnFailure(t *testing.T) {
	site, uid, store, cfgManager, adapter := newProvisionTestDeps(t)
	ctx := context.Background()
	if _, err := ProvisionProtocol(ctx, store, cfgManager, adapter, ProvisionRequest{
		AccountUID: uid, Protocol: "chat", Groups: []string{"default"}, Models: []string{"gpt-4o", "claude-sonnet-4"},
	}); err != nil {
		t.Fatalf("ProvisionProtocol: %v", err)
	}

	if _, err := ReconcileAccount(ctx, store, cfgManager, adapter, uid); err != nil {
		t.Fatalf("ReconcileAccount: %v", err)
	}
	channels := cfgManager.GetConfig().ChatUpstream
	if len(channels) != 1 {
		t.Fatalf("expected 1 chat channel, got %d", len(channels))
	}
	got := channels[0].SitePricing
	want := map[string]config.SiteModelPrice{
		"gpt-4o":          {Input: 2.5, Output: 10, CacheRead: 2.5, CacheWrite: 3.125},
		"claude-sonnet-4": {Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75},
	}
	if len(got) != len(want) {
		t.Fatalf("sitePricing = %+v, want %+v", got, want)
	}
	for model, w := range want {
		if p := got[model]; math.Abs(p.Input-w.Input) > 1e-9 || math.Abs(p.Output-w.Output) > 1e-9 ||
			math.Abs(p.CacheRead-w.CacheRead) > 1e-9 || math.Abs(p.CacheWrite-w.CacheWrite) > 1e-9 {
			t.Fatalf("%s = %+v, want %+v", model, p, w)
		}
	}

	site.mu.Lock()
	site.pricingFails = true
	site.mu.Unlock()
	actions, err := ReconcileAccount(ctx, store, cfgManager, adapter, uid)
	if err != nil {
		t.Fatalf("ReconcileAccount after pricing failure: %v", err)
	}
	foundDiagnostic := false
	for _, action := range actions {
		if action.Action == "pricing_unavailable" {
			foundDiagnostic = true
		}
	}
	if !foundDiagnostic {
		t.Fatalf("expected pricing_unavailable action, got %+v", actions)
	}
	if kept := cfgManager.GetConfig().ChatUpstream[0].SitePricing; len(kept) != len(want) {
		t.Fatalf("pricing failure must keep last snapshot, got %+v", kept)
	}
	account, _, _ := store.Get(uid)
	if account.LastSyncError != "" {
		t.Fatalf("pricing failure must not set LastSyncError, got %q", account.LastSyncError)
	}
	if account.SiteRechargePrice == nil || *account.SiteRechargePrice != 7.3 || account.SiteRechargePriceAt == nil {
		t.Fatalf("site recharge price should be recorded as reference, got %v", account.SiteRechargePrice)
	}
	if rate := cfgManager.GetConfig().ChatUpstream[0].RechargeRate; rate != nil {
		t.Fatalf("site recharge price must not be written into channel rechargeRate, got %v", *rate)
	}
	if err := UnbindExistingChannel(cfgManager, ChannelBindingRequest{Protocol: "chat", ChannelIndex: 0}); err != nil {
		t.Fatalf("UnbindExistingChannel: %v", err)
	}
	if channel := cfgManager.GetConfig().ChatUpstream[0]; channel.SiteAccountUID != "" || len(channel.SitePricing) != 0 {
		t.Fatalf("unbind left account=%q and prices=%+v", channel.SiteAccountUID, channel.SitePricing)
	}
}
