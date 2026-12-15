package siteaccess

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

func siteContractRouter(store *AccountStore, cm *config.ConfigManager, adapter *NewApiAdapter) http.Handler {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterRoutes(router.Group("/api"), &Deps{Store: store, CfgManager: cm, Adapter: adapter})
	return router
}

func siteContractCall(t *testing.T, router http.Handler, method, path string, body any, status int, dest any) string {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, httptest.NewRequest(method, "/api/siteaccess/accounts"+path, bytes.NewReader(data)))
	if resp.Code != status {
		t.Fatalf("%s %s: HTTP %d, want %d: %s", method, path, resp.Code, status, resp.Body.String())
	}
	if dest != nil {
		if err := json.Unmarshal(resp.Body.Bytes(), dest); err != nil {
			t.Fatal(err)
		}
	}
	return resp.Body.String()
}

func TestSiteAccountInspectionIsReadOnlyAndSharesIdentityChecks(t *testing.T) {
	site := newFakeNewApiSite()
	site.tokens[9] = &NewApiToken{ID: 9, Group: "default", Name: "remote-key", Key: "secret-inference-key", Status: 1}
	srv := newMockNewApiServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("inspection requested remote write: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected write", 500)
			return
		}
		if r.URL.Path == "/api/user/self" {
			switch r.Header.Get("Authorization") {
			case "Bearer other-person-secret":
				writeEnvelope(w, false, nil, "无权进行此操作，用户 ID 不匹配")
				return
			case "Bearer other-person-success":
				writeEnvelope(w, true, map[string]int{"id": 2}, "")
				return
			case "Bearer inaccessible-secret":
				writeEnvelope(w, false, nil, "管理端点不可用：inaccessible-secret")
				return
			}
		}
		if r.URL.Path == "/v1/models" {
			http.Error(w, "unsupported", http.StatusNotFound)
			return
		}
		site.handler(w, r)
	})
	store := NewAccountStore(filepath.Join(t.TempDir(), "accounts.json"))
	cm, err := config.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer cm.Close()
	router := siteContractRouter(store, cm, &NewApiAdapter{HTTPClient: srv.Client()})
	draft := accountInput{SiteType: "newapi", BaseURL: srv.URL + "/console/token", CredentialMode: "management", AccessToken: "first-management-secret"}
	var result accountInspection
	body := siteContractCall(t, router, "POST", "/inspect", draft, 200, &result)
	if !result.Verified || result.Account.BaseURL != srv.URL || result.Account.UserID != "1" || len(result.Groups) != 3 || len(result.Keys) != 1 || result.Keys[0].ID != 9 {
		t.Fatalf("invalid inspection: %s", body)
	}
	for _, secret := range []string{draft.AccessToken, site.tokens[9].Key, encryptedTokenPrefix} {
		if strings.Contains(body, secret) {
			t.Fatalf("inspection exposed a credential: %s", body)
		}
	}
	if store.saveCount != 0 || len(cm.GetConfig().ChatUpstream) != 0 {
		t.Fatal("draft mutated account or channels")
	}
	var saved struct{ Account accountResponse }
	siteContractCall(t, router, "POST", "", draft, 200, &saved)
	if saved.Account.UID != result.Account.UID {
		t.Fatal("draft and persistence resolved different account UIDs")
	}
	draft.UID, draft.AccessToken = saved.Account.UID, ""
	result = accountInspection{}
	siteContractCall(t, router, "POST", "/inspect", draft, 200, &result)
	if !result.Verified || result.Account.UID != saved.Account.UID {
		t.Fatal("stored credential could not be used by inspection")
	}
	for _, token := range []string{"other-person-secret", "other-person-success"} {
		draft.AccessToken = token
		for _, endpoint := range []string{"/inspect", "", "/provision-preview"} {
			var input any = draft
			if endpoint == "/provision-preview" {
				input = map[string]any{"account": draft, "provision": ProvisionRequest{Protocol: "chat", Models: []string{"gpt-4o"}}}
			}
			siteContractCall(t, router, "POST", endpoint, input, 400, nil)
		}
	}
	draft.AccessToken = "inaccessible-secret"
	result = accountInspection{}
	body = siteContractCall(t, router, "POST", "/inspect", draft, 200, &result)
	if result.Verified || result.Error == "" || strings.Contains(body, draft.AccessToken) {
		t.Fatalf("verification failure not safely reported: %s", body)
	}
	draft.AccessToken = "replacement-management-secret"
	result = accountInspection{}
	siteContractCall(t, router, "POST", "/inspect", draft, 200, &result)
	stored, _ := store.PlaintextAccessToken(draft.UID)
	if !result.Verified || stored != "first-management-secret" || store.saveCount != 1 {
		t.Fatal("draft credential replacement modified the stored account")
	}
	siteContractCall(t, router, "POST", "", draft, 200, &saved)
	if stored, _ := store.PlaintextAccessToken(draft.UID); saved.Account.UID != draft.UID || stored != draft.AccessToken {
		t.Fatal("confirmed credential replacement did not retain account identity")
	}

	inference := accountInput{SiteType: "newapi", BaseURL: srv.URL, CredentialMode: "key", AccessToken: "test-inference-only-secret"}
	result = accountInspection{}
	siteContractCall(t, router, "POST", "/inspect", inference, 200, &result)
	if result.Verified || result.GroupsError == "" || len(result.Groups) != 1 || result.Groups[0].Ratio != nil || len(result.Keys) != 0 {
		t.Fatalf("unexpected inference inspection: %+v", result)
	}
}

func TestSiteProvisionPreviewAndConfirmation(t *testing.T) {
	site, uid, store, cm, adapter := newProvisionTestDeps(t)
	router := siteContractRouter(store, cm, adapter)
	account, _, _ := store.Get(uid)
	draft := accountInput{UID: uid, SiteType: account.SiteType, BaseURL: account.BaseURL}
	seed := func(agent, pattern, model string) {
		t.Helper()
		if err := cm.ReplaceAgentModelFallbackPolicies(agent, "responses", []config.ModelFallbackPolicy{{Protocol: "responses", RequestModel: pattern, Models: []string{model}, MaxAttempts: 2, MaxWaitSeconds: 6}}); err != nil {
			t.Fatal(err)
		}
	}
	seed("codex", "old-codex", "legacy")
	seed("other-agent", "gpt-4o", "existing-primary")
	seed("unaffected-agent", "independent", "kept")
	var preview provisionPreview
	req := ProvisionRequest{Agent: "codex", Protocol: "responses", Groups: []string{"default", "empty"}, Models: []string{"gpt-4o", "claude-sonnet-4"}, AllowModelFallback: true}
	previewRequest := map[string]any{"account": draft, "provision": req}
	preAccounts := store.saveCount
	readPreview := func() {
		t.Helper()
		preview = provisionPreview{}
		siteContractCall(t, router, "POST", "/provision-preview", previewRequest, 200, &preview)
	}
	readPreview()
	if len(preview.Groups) != 2 || preview.Groups[0].KeyAction != "create" || preview.Groups[0].ChannelAction != "create" || preview.Groups[1].KeyAction != "skip" || preview.Groups[1].ChannelAction != "skip" {
		t.Fatalf("incorrect preview groups: %+v", preview.Groups)
	}
	if got := preview.Groups[0].Models; len(got) != 2 || got[0] != "gpt-4o" || got[1] != "claude-sonnet-4" || len(preview.Groups[1].Models) != 0 {
		t.Fatalf("preview must show the actual model subset for each group: %+v", preview.Groups)
	}
	if preview.Routing == nil || len(preview.Routing.Before) != 2 || preview.Routing.Before[0].Agent != "other-agent" || preview.Routing.Before[1].RequestModel != "old-codex" {
		t.Fatalf("routing impact omits a removal or cross-agent overwrite: %+v", preview.Routing)
	}
	if store.saveCount != preAccounts || len(cm.GetConfig().ResponsesUpstream) != 0 || site.nextID != 1 {
		t.Fatal("preview saved local or remote state")
	}
	confirm := func(status int, dest any) string {
		t.Helper()
		return siteContractCall(t, router, "POST", "/"+uid+"/provision", struct {
			ProvisionRequest
			Expected provisionPreview `json:"expectedPreview"`
		}{req, preview}, status, dest)
	}
	seed("other-agent", "gpt-4o", "changed-after-preview")
	body := confirm(409, nil)
	if !strings.Contains(body, `"code":"SITE_PROVISION_PREVIEW_CHANGED"`) || len(cm.GetConfig().ResponsesUpstream) != 0 || site.nextID != 1 || store.saveCount != preAccounts {
		t.Fatalf("stale routing confirmation was not rejected before writing: %s", body)
	}
	readPreview()
	choice := preview.Groups[0]
	site.mu.Lock()
	site.tokens[19] = &NewApiToken{ID: 19, Name: choice.KeyName, Group: "default", Key: "test-existing-remote-secret", Status: 1,
		ModelLimitsEnabled: true, ModelLimits: "claude-sonnet-4,gpt-4o"}
	site.mu.Unlock()
	confirm(409, nil)
	readPreview()
	if preview.Groups[0].KeyAction != "reuse" || site.nextID != 1 || store.saveCount != preAccounts {
		t.Fatalf("reuse was not read-only: %+v", preview.Groups[0])
	}
	site.mu.Lock()
	site.groups["default"] = 0.9
	site.mu.Unlock()
	confirm(409, nil)
	readPreview()
	if preview.Groups[0].Ratio == nil || *preview.Groups[0].Ratio != 0.9 || preview.Groups[0].RemoteTokenID != 19 {
		t.Fatalf("preview does not identify the chosen key and rate: %+v", preview.Groups[0])
	}
	req.ExistingTokenIDs = map[string]int{"default": 19}
	previewRequest["provision"] = req
	readPreview()
	if preview.Groups[0].KeyAction != "selected" || preview.Groups[0].KeyName != choice.KeyName {
		t.Fatalf("explicit selection wrong: %+v", preview.Groups[0])
	}
	var result ProvisionResult
	confirm(200, &result)
	if len(result.Groups) != 2 || !result.Groups[0].Reused || result.Groups[0].ChannelName != choice.ChannelName || site.nextID != 1 {
		t.Fatalf("confirmed impact differs from preview: %+v", result.Groups)
	}
	if rules := cm.GetConfig().ModelFallbackPolicies; rules["responses:gpt-4o"].Agent != "codex" || rules["responses:independent"].Agent != "unaffected-agent" || rules["responses:old-codex"].RequestModel != "" {
		t.Fatalf("affected routing was not applied correctly: %+v", rules)
	}
	confirm(409, nil)
	readPreview()
	if preview.Groups[0].ChannelAction != "update" {
		t.Fatalf("existing channel should update: %+v", preview.Groups[0])
	}
	draft = accountInput{SiteType: "newapi", BaseURL: account.BaseURL, CredentialMode: "key", AccessToken: "import-new-inference-secret"}
	previewRequest["account"] = draft
	readPreview()
	if len(preview.Groups) != 1 || preview.Groups[0].KeyAction != "import" || preview.Groups[0].Group != "imported" {
		t.Fatalf("manual key import should preview as import: %+v", preview.Groups)
	}
}

func TestSiteProvisionPreviewReusesLegacyCollisionName(t *testing.T) {
	site, uid, store, cm, adapter := newProvisionTestDeps(t)
	account, _, _ := store.Get(uid)
	base := provisionedKeyName("chat", "default", []string{"gpt-4o"})
	legacy := base + "-a1"
	site.tokens[10] = &NewApiToken{ID: 10, Name: base, Group: "vip", Status: 1}
	site.tokens[11] = &NewApiToken{ID: 11, Name: legacy, Group: "default", Status: 1, Key: "test-legacy-existing-key", ModelLimitsEnabled: true, ModelLimits: "gpt-4o"}
	if err := store.Patch(uid, func(a *SiteAccount) error {
		a.ProvisionedKeys = []ProvisionedKeyMeta{{Name: legacy, Group: "default", TokenID: 11, Protocol: "chat"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var result provisionPreview
	siteContractCall(t, siteContractRouter(store, cm, adapter), "POST", "/provision-preview", map[string]any{
		"account":   accountInput{UID: uid, SiteType: "newapi", BaseURL: account.BaseURL},
		"provision": ProvisionRequest{Protocol: "chat", Groups: []string{"default"}, Models: []string{"gpt-4o"}},
	}, 200, &result)
	if len(result.Groups) != 1 || result.Groups[0].KeyAction != "reuse" || result.Groups[0].KeyName != legacy {
		t.Fatalf("preview would duplicate an existing legacy Key: %+v", result.Groups)
	}
}

func TestLinkedAccountsAndActualMultiplierChanges(t *testing.T) {
	site, primaryUID, store, cm, adapter := newProvisionTestDeps(t)
	primary, _, _ := store.Get(primaryUID)
	secondaryUID, err := store.Upsert(SiteAccount{SiteType: "newapi", BaseURL: primary.BaseURL, UserID: "2", AccessToken: "another-test-management-secret"})
	if err != nil {
		t.Fatal(err)
	}
	primaryKey, secondaryKey, detachedKey := "sk-site-primary-secret", "sk-site-secondary-secret", "sk-site-detached-secret"
	if err := cm.AddChatUpstream(config.UpstreamConfig{Name: "shared", BaseURL: primary.BaseURL, ServiceType: "openai", SiteAccountUID: primaryUID, SiteGroup: "default",
		APIKeys: []string{primaryKey, detachedKey}, APIKeyConfigs: []config.APIKeyConfig{{Key: primaryKey, SourceAccountUID: primaryUID, SourceRemoteTokenID: 1}, {Key: detachedKey, SourceAccountUID: primaryUID, SourceRemoteTokenID: 5, SiteDetached: true}},
		DisabledAPIKeys: []config.DisabledKeyInfo{{Key: secondaryKey, Reason: "authentication_error", Config: &config.APIKeyConfig{Key: secondaryKey, SourceAccountUID: secondaryUID, SourceRemoteTokenID: 2, QuotaGroup: secondaryUID + "/vip"}}},
	}); err != nil {
		t.Fatal(err)
	}
	channel := cm.GetConfig().ChatUpstream[0]
	for _, item := range []struct {
		uid string
		key string
		id  int
		grp string
	}{{primaryUID, primaryKey, 1, "default"}, {secondaryUID, secondaryKey, 2, "vip"}} {
		if err := store.Patch(item.uid, func(a *SiteAccount) error {
			a.ProvisionedKeys = []ProvisionedKeyMeta{{Name: "remote-" + item.grp, Group: item.grp, TokenID: item.id, Protocol: "chat", KeyFingerprint: keyFingerprint(item.key)}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		site.tokens[item.id] = &NewApiToken{ID: item.id, Group: item.grp, Status: 1}
	}
	site.groups["default"] = 0
	router := siteContractRouter(store, cm, adapter)
	var accounts struct{ Accounts []accountResponse }
	body := siteContractCall(t, router, "GET", "", nil, 200, &accounts)
	if len(accounts.Accounts) != 2 || strings.Contains(body, primaryKey) || strings.Contains(body, secondaryKey) || strings.Contains(body, detachedKey) {
		t.Fatalf("invalid account links disclosure: %s", body)
	}
	for _, a := range accounts.Accounts {
		isPrimary := a.UID == primaryUID
		if len(a.LinkedChannels) != 1 || a.LinkedChannels[0].Primary != isPrimary || a.LinkedChannels[0].MultiplierManaged != isPrimary || a.SyncIntervalSeconds != 3600 {
			t.Fatalf("incorrect ownership or interval: %+v", a)
		}
		linked := a.LinkedChannels[0]
		if keys := linked.Keys; linked.UID != channel.ChannelUID || len(keys) != 1 || keys[0].Disabled == isPrimary || keys[0].Name == "" || keys[0].RemoteTokenID == 0 {
			t.Fatalf("incorrect displayed key ownership: %+v", linked)
		}
	}
	var sync struct{ Actions []ReconcileAction }
	siteContractCall(t, router, "POST", "/"+secondaryUID+"/reconcile", nil, 200, &sync)
	if cm.GetConfig().ChatUpstream[0].GroupMultiplier != nil {
		t.Fatal("secondary account overwrote the primary channel's multiplier")
	}
	path := "/" + primaryUID + "/reconcile"
	body = siteContractCall(t, router, "POST", path, nil, 200, &sync)
	if len(sync.Actions) != 1 || sync.Actions[0].Action != "multiplier_updated" || sync.Actions[0].ChannelUID != channel.ChannelUID || sync.Actions[0].ChangedAt == nil || !strings.Contains(body, `"previousMultiplier":null`) || !strings.Contains(body, `"groupMultiplier":0`) {
		t.Fatalf("initial zero multiplier did not round trip: %s", body)
	}
	first := sync.Actions[0]
	site.mu.Lock()
	site.groups["default"] = 1.3
	site.mu.Unlock()
	siteContractCall(t, router, "POST", path, nil, 200, &sync)
	if len(sync.Actions) != 1 || sync.Actions[0].PreviousMultiplier == nil || *sync.Actions[0].PreviousMultiplier != 0 || *sync.Actions[0].GroupMultiplier != 1.3 {
		t.Fatalf("actual prior zero multiplier not preserved: %+v", sync.Actions)
	}
	latest := sync.Actions[0]
	if reflect.DeepEqual(first, latest) || *cm.GetConfig().ChatUpstream[0].GroupMultiplier != 1.3 {
		t.Fatal("channel multiplier was not saved")
	}
	siteContractCall(t, router, "POST", path, nil, 200, &sync)
	if len(sync.Actions) != 0 {
		t.Fatalf("unchanged multiplier was reported as written: %+v", sync.Actions)
	}
	siteContractCall(t, router, "GET", "", nil, 200, &accounts)
	for _, a := range accounts.Accounts {
		if a.UID == primaryUID && !reflect.DeepEqual(a.LastMultiplierChanges, []ReconcileAction{latest}) {
			t.Fatalf("unchanged round erased the last change: %+v", a.LastMultiplierChanges)
		}
	}
}
