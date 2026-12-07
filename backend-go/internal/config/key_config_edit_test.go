package config

import "testing"

func TestStateAuditStaleDraftPreservesRemoteKeyState(t *testing.T) {
	key := "fixture-key"
	initial := UpstreamConfig{
		Name: "managed", ChannelUID: "audit-channel", ServiceType: "claude",
		BaseURL: "https://fixture.invalid", APIKeys: []string{key}, Status: "active",
		SiteAccountUID: "audit-account", SiteGroup: "default",
		APIKeyConfigs: []APIKeyConfig{{Key: key, SourceAccountUID: "audit-account", SourceRemoteTokenID: 7, QuotaGroup: "audit-account/default"}},
	}
	manager := newChannelUpdateManager(t, "messages", initial)
	draft := append([]APIKeyConfig(nil), initial.APIKeyConfigs...)
	updated := append([]APIKeyConfig(nil), initial.APIKeyConfigs...)
	updated[0].RemoteStatus = "disabled"
	if _, err := manager.UpdateUpstream(0, UpstreamUpdate{APIKeyConfigs: updated}, initial.ChannelUID); err != nil {
		t.Fatal(err)
	}
	if got := manager.GetConfig().Upstream[0].APIKeyConfigs[0].RemoteStatus; got != "disabled" {
		t.Fatalf("setup: remoteStatus = %q", got)
	}
	name := "changed name only"
	if _, err := manager.UpdateUpstream(0, UpstreamUpdate{
		Name: &name, APIKeys: []string{key}, BaseAPIKeys: []string{key}, BaseAPIKeyConfigs: draft, APIKeyConfigs: draft,
	}, initial.ChannelUID); err != nil {
		t.Fatal(err)
	}
	if got := manager.GetConfig().Upstream[0].APIKeyConfigs[0].RemoteStatus; got != "disabled" {
		t.Fatalf("same-UID stale edit was saved and remoteStatus became %q; want disabled", got)
	}
}
