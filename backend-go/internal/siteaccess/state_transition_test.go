package siteaccess

import (
	"context"
	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestStateAuditExplicitUnbindStopsRemoteKeyMutations(t *testing.T) {
	site, uid, store, cfg, adapter := newProvisionTestDeps(t)
	if _, err := ProvisionProtocol(context.Background(), store, cfg, adapter, ProvisionRequest{
		AccountUID: uid, Protocol: "chat", Groups: []string{"default"}, Models: []string{"gpt-4o"},
	}); err != nil {
		t.Fatal(err)
	}
	account, found, err := store.Get(uid)
	if err != nil || !found || len(account.ProvisionedKeys) != 1 {
		t.Fatalf("setup: managed key missing: %v", err)
	}
	if err := UnbindExistingChannel(cfg, ChannelBindingRequest{Protocol: "chat", ChannelIndex: 0}); err != nil {
		t.Fatal(err)
	}
	before := cfg.GetConfig().ChatUpstream[0]
	if before.SiteAccountUID != "" || len(before.APIKeys) != 1 {
		t.Fatal("setup: channel was not unbound with key preserved")
	}
	site.deleteTokenByName(account.ProvisionedKeys[0].Name)
	actions, err := ReconcileAccount(context.Background(), store, cfg, adapter, uid)
	if err != nil {
		t.Fatal(err)
	}
	after := cfg.GetConfig().ChatUpstream[0]
	if len(after.APIKeys) != 1 {
		t.Fatalf("unbound channel lost its active key after old account reconciled (active=%d, disabled=%d, actions=%+v)", len(after.APIKeys), len(after.DisabledAPIKeys), actions)
	}
}

func TestStateAuditSyncReportsAccountMetadataSaveFailure(t *testing.T) {
	site, uid, store, cfg, adapter := newProvisionTestDeps(t)
	if _, err := ProvisionProtocol(context.Background(), store, cfg, adapter, ProvisionRequest{
		AccountUID: uid, Protocol: "chat", Groups: []string{"default"}, Models: []string{"gpt-4o"},
	}); err != nil {
		t.Fatal(err)
	}
	account, found, err := store.Get(uid)
	if err != nil || !found || len(account.ProvisionedKeys) != 1 {
		t.Fatalf("setup: managed key missing: %v", err)
	}
	site.deleteTokenByName(account.ProvisionedKeys[0].Name)
	if err := os.Mkdir(store.path+".tmp", 0700); err != nil {
		t.Fatal(err)
	}
	actions, reconcileErr := ReconcileAccount(context.Background(), store, cfg, adapter, uid)
	if len(cfg.GetConfig().ChatUpstream[0].DisabledAPIKeys) != 1 {
		t.Fatalf("setup: local channel update not applied (%+v, %v)", actions, reconcileErr)
	}
	if reconcileErr != nil {
		return
	}
	for _, action := range actions {
		if action.Action == "error" {
			return
		}
	}
	after, _, err := store.Get(uid)
	if err != nil {
		t.Fatal(err)
	}
	t.Fatalf("reconcile returned success without account write diagnostic (last sync before=%v, after=%v; actions=%+v)", account.LastSyncAt, after.LastSyncAt, actions)
}

func TestStateAuditSiteUnbindRejectsReplacedChannel(t *testing.T) {
	_, _, store, cfg, adapter := newProvisionTestDeps(t)
	gin.SetMode(gin.TestMode)
	for _, ch := range []config.UpstreamConfig{
		{Name: "fixture B", BaseURL: "https://b.invalid", ServiceType: "claude", APIKeys: []string{"fixture-b"}, SiteAccountUID: "uid-account-b", SiteGroup: "default"},
		{Name: "fixture A", BaseURL: "https://a.invalid", ServiceType: "claude", APIKeys: []string{"fixture-a"}, SiteAccountUID: "uid-account-a", SiteGroup: "default"},
	} {
		if err := cfg.AddUpstream(ch); err != nil {
			t.Fatal(err)
		}
	}
	a := cfg.GetConfig().Upstream[0]
	if a.Name != "fixture A" {
		t.Fatal("setup: A is not at index zero")
	}
	if _, err := cfg.RemoveUpstream(0, a.ChannelUID); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	RegisterRoutes(r.Group("/api"), &Deps{Store: store, CfgManager: cfg, Adapter: adapter})
	req := httptest.NewRequest(http.MethodPut, "/api/siteaccess/channels/messages/0/binding?expectedChannelUid="+a.ChannelUID, strings.NewReader(`{"accountUid":""}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	b := cfg.GetConfig().Upstream[0]
	if b.Name != "fixture B" {
		t.Fatal("setup: B is not at index zero")
	}
	if w.Code != http.StatusConflict || b.SiteAccountUID != "uid-account-b" {
		t.Fatalf("unbind from stale channel A page wrote B (HTTP %d, binding %q)", w.Code, b.SiteAccountUID)
	}
}
