package siteaccess

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

// addSiteToken 直接在假站点放一把已有远端 Key，模拟用户先前手工创建的 Key。
func addSiteToken(site *fakeNewApiSite, name, group, key string) int {
	site.mu.Lock()
	defer site.mu.Unlock()
	id := site.nextID
	site.tokens[id] = &NewApiToken{ID: id, Name: name, Group: group, Key: key, Status: 1}
	site.nextID++
	return id
}

func siteAccount(t *testing.T, store *AccountStore, uid string) SiteAccount {
	t.Helper()
	account, found, err := store.Get(uid)
	if err != nil || !found {
		t.Fatalf("账号不存在: %v", err)
	}
	return account
}

func TestInspectMarksLocalKeyUsesAndRevealsOnlyCandidates(t *testing.T) {
	site, uid, store, cm, adapter := newProvisionTestDeps(t)
	site.masked = true
	usedID := addSiteToken(site, "used", "vip", "abcd1234efgh5678")
	unusedID := addSiteToken(site, "unused", "default", "zzzz0000yyyy9999")
	account := siteAccount(t, store, uid)
	if err := cm.AddResponsesUpstream(config.UpstreamConfig{Name: "manual", BaseURL: account.BaseURL, APIKeys: []string{"sk-abcd1234efgh5678"}}); err != nil {
		t.Fatal(err)
	}

	remote, err, _ := fetchRemoteKeys(context.Background(), adapter, account)
	if err != nil {
		t.Fatal(err)
	}
	views := annotateLocalKeyUses(context.Background(), cm.GetConfig(), adapterForAccount(account, adapter), account, "test-access-token", remote)
	byID := map[int]remoteKeyView{}
	for _, view := range views {
		if view.Key != "" {
			t.Fatalf("响应不得携带 Key: %+v", view)
		}
		byID[view.ID] = view
	}
	uses := byID[usedID].LocalUses
	if len(uses) != 1 || uses[0].Protocol != "responses" || uses[0].ChannelName != "manual" || !uses[0].Enabled {
		t.Fatalf("已用 Key 未识别: %+v", uses)
	}
	if len(byID[unusedID].LocalUses) != 0 {
		t.Fatalf("未用 Key 被误标: %+v", byID[unusedID].LocalUses)
	}
	if site.reveals != 1 {
		t.Fatalf("只应揭示掩码首尾匹配的候选，实际揭示 %d 次", site.reveals)
	}
}

func TestProvisionBindsExistingChannelWithoutChangingRouting(t *testing.T) {
	site, uid, store, cm, adapter := newProvisionTestDeps(t)
	tokenID := addSiteToken(site, "manual-key", "vip", "abcd1234efgh5678")
	account := siteAccount(t, store, uid)
	mapping := map[string]string{"alias": "gpt-4o"}
	if err := cm.AddResponsesUpstream(config.UpstreamConfig{
		Name: "manual", BaseURL: account.BaseURL, Priority: 5, ModelMapping: mapping,
		APIKeys: []string{"sk-abcd1234efgh5678", "sk-other"},
	}); err != nil {
		t.Fatal(err)
	}
	before := cm.GetConfig().ResponsesUpstream[0]
	maxMultiplier := 2.0

	result, err := ProvisionProtocol(context.Background(), store, cm, adapter, ProvisionRequest{
		AccountUID: uid, Protocol: "responses", Groups: []string{"vip"}, MaxMultiplier: &maxMultiplier,
		Models: []string{"gpt-4o"}, ExistingTokenIDs: map[string]int{"vip": tokenID},
		BindChannelUIDs: map[string]string{"vip": before.ChannelUID}, Placement: "bottom",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Groups[0].Skipped != "" || result.Groups[0].ChannelName != "manual" {
		t.Fatalf("绑定结果异常: %+v", result.Groups[0])
	}
	channels := cm.GetConfig().ResponsesUpstream
	if len(channels) != 1 {
		t.Fatalf("绑定不应新建渠道，实际 %d 个", len(channels))
	}
	after := channels[0]
	if after.SiteAccountUID != uid || after.SiteGroup != "vip" || after.GroupMultiplier == nil || *after.GroupMultiplier != 2 {
		t.Fatalf("归属或倍率未写入: %+v", after)
	}
	if !reflect.DeepEqual(after.APIKeys, before.APIKeys) || !reflect.DeepEqual(after.ModelMapping, mapping) ||
		after.SupportedModels != nil || after.Priority != 5 {
		t.Fatalf("绑定改动了渠道路由配置: %+v", after)
	}
	if len(site.tokens) != 1 {
		t.Fatalf("绑定不应创建远端 Key，实际 %d 把", len(site.tokens))
	}
	meta := siteAccount(t, store, uid).ProvisionedKeys
	if len(meta) != 1 || meta[0].TokenID != tokenID || !meta[0].Imported || meta[0].KeyFingerprint != keyFingerprint("sk-abcd1234efgh5678") {
		t.Fatalf("托管记录异常: %+v", meta)
	}
}

func TestProvisionBindRejectsKeyOutsideChannel(t *testing.T) {
	site, uid, store, cm, adapter := newProvisionTestDeps(t)
	tokenID := addSiteToken(site, "other-key", "vip", "zzzz0000yyyy9999")
	account := siteAccount(t, store, uid)
	if err := cm.AddResponsesUpstream(config.UpstreamConfig{Name: "manual", BaseURL: account.BaseURL, APIKeys: []string{"sk-abcd1234efgh5678"}}); err != nil {
		t.Fatal(err)
	}
	channelUID := cm.GetConfig().ResponsesUpstream[0].ChannelUID
	maxMultiplier := 2.0
	result, err := ProvisionProtocol(context.Background(), store, cm, adapter, ProvisionRequest{
		AccountUID: uid, Protocol: "responses", Groups: []string{"vip"}, MaxMultiplier: &maxMultiplier,
		Models: []string{"gpt-4o"}, ExistingTokenIDs: map[string]int{"vip": tokenID},
		BindChannelUIDs: map[string]string{"vip": channelUID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Groups[0].Skipped == "" {
		t.Fatal("Key 不在目标渠道时应跳过")
	}
	if channel := cm.GetConfig().ResponsesUpstream[0]; channel.SiteAccountUID != "" {
		t.Fatalf("失败时不得写入归属: %+v", channel)
	}
}

func TestProvisionPlacesNewChannels(t *testing.T) {
	tests := []struct {
		placement string
		wantFirst bool
	}{
		{"top", true},
		{"bottom", false},
	}
	for _, tt := range tests {
		t.Run(tt.placement, func(t *testing.T) {
			_, uid, store, cm, adapter := newProvisionTestDeps(t)
			for i, name := range []string{"first", "second"} {
				if err := cm.AddChatUpstream(config.UpstreamConfig{Name: name, BaseURL: "https://other.example", APIKeys: []string{"sk-" + name}, Priority: i + 1}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := ProvisionProtocol(context.Background(), store, cm, adapter, ProvisionRequest{
				AccountUID: uid, Protocol: "chat", Groups: []string{"default"}, Models: []string{"gpt-4o"}, Placement: tt.placement,
			}); err != nil {
				t.Fatal(err)
			}
			channels := cm.GetConfig().ChatUpstream
			priorities := map[string]int{}
			for i, channel := range channels {
				priorities[channel.Name] = config.GetChannelPriority(&channel, i)
			}
			created := ProvisionedChannelName(siteAccount(t, store, uid).BaseURL, "chat", "default")
			isFirst := priorities[created] < priorities["first"] && priorities[created] < priorities["second"]
			isLast := priorities[created] > priorities["first"] && priorities[created] > priorities["second"]
			if (tt.wantFirst && !isFirst) || (!tt.wantFirst && !isLast) || priorities["first"] >= priorities["second"] {
				t.Fatalf("位置 %s 排序错误: %v", tt.placement, priorities)
			}
		})
	}
}

func TestProvisionHandlerSyncsAccountImmediately(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, uid, store, cm, adapter := newProvisionTestDeps(t)
	router := gin.New()
	RegisterRoutes(router.Group("/api"), &Deps{Store: store, CfgManager: cm, Adapter: adapter})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/siteaccess/accounts/"+uid+"/provision",
		strings.NewReader(`{"protocol":"chat","groups":["default"],"models":["gpt-4o"]}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("接入状态码: %d, body: %s", w.Code, w.Body.String())
	}
	account := siteAccount(t, store, uid)
	if account.LastSyncAt == nil || account.SiteRechargePrice == nil || *account.SiteRechargePrice != 7.3 {
		t.Fatalf("接入后未立即同步: lastSyncAt=%v rechargePrice=%v", account.LastSyncAt, account.SiteRechargePrice)
	}
	if channel := cm.GetConfig().ChatUpstream[0]; channel.SitePricing == nil {
		t.Fatal("接入后未填充站点价格快照")
	}
}
