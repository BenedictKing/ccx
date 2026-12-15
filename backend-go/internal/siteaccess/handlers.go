package siteaccess

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/BenedictKing/ccx/internal/channeladmin"
	"github.com/BenedictKing/ccx/internal/config"
	"github.com/BenedictKing/ccx/internal/upstreamprobe"
	"github.com/gin-gonic/gin"
)

// Deps 是站点接入管理端点的依赖注入。
type Deps struct {
	Store      *AccountStore
	CfgManager *config.ConfigManager
	Adapter    *NewApiAdapter
}

// accountResponse 是账号的对外展示形态：管理令牌只给脱敏尾部，
// 密文与明文都不得出现在响应中。
type accountResponse struct {
	UID                   string               `json:"uid"`
	SiteType              string               `json:"siteType"`
	BaseURL               string               `json:"baseUrl"`
	UserID                string               `json:"userId,omitempty"`
	AuthTokenMode         string               `json:"authTokenMode,omitempty"`
	CredentialMode        string               `json:"credentialMode,omitempty"`
	MaskedToken           string               `json:"maskedAccessToken,omitempty"`
	CreatedAt             time.Time            `json:"createdAt"`
	UpdatedAt             time.Time            `json:"updatedAt"`
	ProvisionedKeys       []ProvisionedKeyMeta `json:"provisionedKeys,omitempty"`
	Evidence              []ChannelEvidence    `json:"evidence,omitempty"`
	LastSyncAt            *time.Time           `json:"lastSyncAt,omitempty"`
	LastSyncError         string               `json:"lastSyncError,omitempty"`
	Plans                 []ProvisionRequest   `json:"plans,omitempty"`
	LinkedChannels        []linkedSiteChannel  `json:"linkedChannels,omitempty"`
	SyncIntervalSeconds   int                  `json:"syncIntervalSeconds,omitempty"`
	LastMultiplierChanges []ReconcileAction    `json:"lastMultiplierChanges,omitempty"`
	// SiteRechargePrice 是站点公示充值价格（¥/$），仅供参考。
	SiteRechargePrice   *float64          `json:"siteRechargePrice,omitempty"`
	SiteRechargePriceAt *time.Time        `json:"siteRechargePriceAt,omitempty"`
	LastBalance         *SiteBalance      `json:"lastBalance,omitempty"`
	LastUsageAudit      *UsageAuditReport `json:"lastUsageAudit,omitempty"`
	LastUsageAuditError string            `json:"lastUsageAuditError,omitempty"`
}

func toAccountResponse(a SiteAccount) accountResponse {
	response := accountResponse{
		UID:                   a.UID,
		Plans:                 a.Plans,
		CredentialMode:        a.CredentialMode,
		LastSyncAt:            a.LastSyncAt,
		LastSyncError:         a.LastSyncError,
		LastMultiplierChanges: a.LastMultiplierChanges,
		SiteType:              a.SiteType,
		BaseURL:               a.BaseURL,
		UserID:                a.UserID,
		AuthTokenMode:         a.AuthTokenMode,
		MaskedToken:           a.MaskedAccessToken(),
		CreatedAt:             a.CreatedAt,
		UpdatedAt:             a.UpdatedAt,
		ProvisionedKeys:       a.ProvisionedKeys,
		Evidence:              a.Evidence,

		SiteRechargePrice:   a.SiteRechargePrice,
		SiteRechargePriceAt: a.SiteRechargePriceAt,
		LastBalance:         a.LastBalance,
		LastUsageAudit:      a.LastUsageAudit,
		LastUsageAuditError: a.LastUsageAuditError,
	}
	if a.CredentialMode != "key" {
		response.SyncIntervalSeconds = int(DefaultReconcileInterval / time.Second)
	}
	return response
}

// syncAfterChange 在接入或绑定成功后立即对账一次，写入同步时间与站点价格；
// 失败只记录到账号同步错误，不改变本次操作结果。
func syncAfterChange(ctx context.Context, deps *Deps, adapter *NewApiAdapter, uid string) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := ReconcileAccount(ctx, deps.Store, deps.CfgManager, adapter, uid); err != nil {
		log.Printf("[SiteAccess-Reconcile] 接入后同步账号 %s 失败: %v", uid, err)
	}
}

// RegisterRoutes 注册站点接入管理端点（统一在 /api/siteaccess 下）。
func RegisterRoutes(apiGroup *gin.RouterGroup, deps *Deps) {
	if deps == nil || deps.Store == nil || deps.CfgManager == nil {
		return
	}
	adapter := deps.Adapter
	if adapter == nil {
		adapter = &NewApiAdapter{}
	}

	group := apiGroup.Group("/siteaccess")
	group.GET("/accounts", func(c *gin.Context) {
		accounts, err := deps.Store.List()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		items := make([]accountResponse, 0, len(accounts))
		cfg := deps.CfgManager.GetConfig()
		for _, a := range accounts {
			item := toAccountResponse(a)
			item.LinkedChannels = linkedAccountChannels(cfg, a)
			items = append(items, item)
		}
		c.JSON(http.StatusOK, gin.H{"accounts": items})
	})

	group.POST("/accounts", func(c *gin.Context) {
		var req accountInput
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		candidate := req.candidate()
		if req.AccessToken != "" && req.CredentialMode != "key" {
			account, _, err := prepareAccount(c.Request.Context(), deps.Store, adapter, req)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			candidate.UserID = account.UserID
		}
		deps.Store.operations.Lock()
		uid, err := deps.Store.Upsert(candidate)
		deps.Store.operations.Unlock()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		account, _, _ := deps.Store.Get(uid)
		c.JSON(http.StatusOK, gin.H{"account": toAccountResponse(account)})
	})

	group.POST("/accounts/inspect", func(c *gin.Context) {
		var req accountInput
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		result, err := inspectAccount(c.Request.Context(), deps.Store, deps.CfgManager, adapter, req)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, result)
	})

	group.DELETE("/accounts/:uid", func(c *gin.Context) {
		deps.Store.operations.Lock()
		err := deps.Store.Delete(c.Param("uid"))
		deps.Store.operations.Unlock()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"deleted": true})
	})

	// 管理面信息验证：成功/失败只影响证据与诊断，不修改渠道状态
	group.POST("/accounts/:uid/verify", func(c *gin.Context) {
		if err := VerifyAccountInfo(c.Request.Context(), deps.Store, adapter, c.Param("uid")); err != nil {
			c.JSON(http.StatusOK, gin.H{"verified": false, "error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"verified": true})
	})

	group.POST("/accounts/provision-preview", func(c *gin.Context) {
		var req struct {
			Account   accountInput     `json:"account"`
			Provision ProvisionRequest `json:"provision"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		account, _, err := prepareAccount(c.Request.Context(), deps.Store, adapter, req.Account)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		plan, err := prepareProvision(c.Request.Context(), deps.CfgManager, adapter, account, req.Provision)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, plan.preview)
	})

	// 协议级接入：未传预览的旧客户端沿用原接入流程。
	group.POST("/accounts/:uid/provision", func(c *gin.Context) {
		var req struct {
			ProvisionRequest
			ExpectedPreview *provisionPreview `json:"expectedPreview"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		req.AccountUID = c.Param("uid")
		result, err := provisionProtocol(c.Request.Context(), deps.Store, deps.CfgManager, adapter, req.ProvisionRequest, req.ExpectedPreview)
		if errors.Is(err, errProvisionPreviewChanged) {
			c.JSON(http.StatusConflict, gin.H{"code": "SITE_PROVISION_PREVIEW_CHANGED", "error": err.Error()})
			return
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		for _, group := range result.Groups {
			if group.Skipped == "" {
				syncAfterChange(c.Request.Context(), deps, adapter, req.AccountUID)
				break
			}
		}
		c.JSON(http.StatusOK, result)
	})

	// 手动触发对账
	group.POST("/accounts/:uid/reconcile", func(c *gin.Context) {
		actions, err := ReconcileAccount(c.Request.Context(), deps.Store, deps.CfgManager, adapter, c.Param("uid"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "actions": actions})
			return
		}
		if actions == nil {
			actions = []ReconcileAction{}
		}
		c.JSON(http.StatusOK, gin.H{"actions": actions})
	})

	// 用户主动触发的真实推理验证（消耗一次最小真实调用，需显式模型）
	group.POST("/accounts/:uid/verify-request", func(c *gin.Context) {
		var req struct {
			Protocol string `json:"protocol"`
			Group    string `json:"group"`
			Model    string `json:"model"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		if err := VerifyRealRequest(c.Request.Context(), deps.Store, deps.CfgManager, c.Param("uid"), req.Protocol, req.Group, req.Model); err != nil {
			c.JSON(http.StatusOK, gin.H{"success": false, "error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	// 已有渠道绑定/解绑账号：只更新归属与可信倍率，不创建或删除 Key
	group.PUT("/channels/:protocol/:index/binding", func(c *gin.Context) {
		var req ChannelBindingRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		req.Protocol = c.Param("protocol")
		index, parseErr := strconv.Atoi(c.Param("index"))
		if parseErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的渠道索引"})
			return
		}
		req.ChannelIndex = index
		req.ExpectedUID = channeladmin.ExpectedChannelUID(c)
		var err error
		bind := strings.TrimSpace(req.AccountUID) != ""
		if !bind {
			err = UnbindExistingChannel(deps.CfgManager, req)
		} else {
			err = BindExistingChannel(c.Request.Context(), deps.Store, deps.CfgManager, adapter, req)
		}
		if channeladmin.RejectChannelUIDConflict(c, err) {
			return
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if bind {
			syncAfterChange(c.Request.Context(), deps, adapter, req.AccountUID)
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	group.PUT("/channels/:protocol/:index/key-binding", func(c *gin.Context) {
		var req KeyBindingRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		index, err := strconv.Atoi(c.Param("index"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的渠道索引"})
			return
		}
		req.Protocol, req.ChannelIndex = c.Param("protocol"), index
		req.ExpectedUID = channeladmin.ExpectedChannelUID(c)
		err = BindExistingKey(c.Request.Context(), deps.Store, deps.CfgManager, adapter, req)
		if channeladmin.RejectChannelUIDConflict(c, err) {
			return
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		syncAfterChange(c.Request.Context(), deps, adapter, req.AccountUID)
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	group.POST("/channels/:protocol/:index/key-unbinding", func(c *gin.Context) {
		var req KeyBindingRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		index, err := strconv.Atoi(c.Param("index"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的渠道索引"})
			return
		}
		req.Protocol, req.ChannelIndex = c.Param("protocol"), index
		req.ExpectedUID = channeladmin.ExpectedChannelUID(c)
		err = UnbindExistingKey(deps.Store, deps.CfgManager, req)
		if channeladmin.RejectChannelUIDConflict(c, err) {
			return
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	group.POST("/channels/:protocol/:index/group-copy", func(c *gin.Context) {
		var req ChannelGroupCopyRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		index, err := strconv.Atoi(c.Param("index"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的渠道索引"})
			return
		}
		req.Protocol, req.ChannelIndex = c.Param("protocol"), index
		req.ExpectedUID = channeladmin.ExpectedChannelUID(c)
		result, err := CopyChannelToGroup(c.Request.Context(), deps.Store, deps.CfgManager, adapter, req)
		if channeladmin.RejectChannelUIDConflict(c, err) {
			return
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, result)
	})

	// 分组/模型预览：接入前展示可选分组、倍率与各组模型，不落任何渠道配置
	group.GET("/accounts/:uid/keys", func(c *gin.Context) {
		account, found, err := deps.Store.Get(c.Param("uid"))
		if err != nil || !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "账号不存在"})
			return
		}
		items, err, status := listAccountKeys(c.Request.Context(), adapter, account)
		if err != nil {
			c.JSON(status, gin.H{"error": accountDiagnostic(account, err)})
			return
		}
		c.JSON(http.StatusOK, gin.H{"keys": items})
	})

	group.GET("/accounts/:uid/groups", func(c *gin.Context) {
		account, found, err := deps.Store.Get(c.Param("uid"))
		if err != nil || !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "账号不存在"})
			return
		}
		groups, err, status := listAccountGroups(c.Request.Context(), adapter, account)
		if status != http.StatusOK {
			c.JSON(status, gin.H{"error": accountDiagnostic(account, err)})
			return
		}
		if err != nil && account.CredentialMode != "key" {
			c.JSON(http.StatusOK, gin.H{"identified": false, "error": accountDiagnostic(account, err)})
			return
		}
		response := gin.H{"identified": err == nil, "groups": groups}
		if account.CredentialMode == "key" {
			response["error"] = accountDiagnostic(account, err)
		}
		c.JSON(http.StatusOK, response)
	})

	// 余额状态展示（只读，不写配额真相、不参与调度）
	group.GET("/accounts/:uid/balance", func(c *gin.Context) {
		account, found, err := deps.Store.Get(c.Param("uid"))
		if err != nil || !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "账号不存在"})
			return
		}
		balance, err := refreshAccountBalance(c.Request.Context(), deps.Store, adapter, account)
		if err != nil && balance.FetchedAt.IsZero() {
			c.JSON(http.StatusOK, gin.H{"identified": false, "error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"identified": true, "balance": balance})
	})

	// 用量校准：对照站点消费日志与 CCX 上游尝试，只出报告（hours 默认 24，最大 168）
	group.POST("/accounts/:uid/usage-audit", func(c *gin.Context) {
		account, found, err := deps.Store.Get(c.Param("uid"))
		if err != nil || !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "账号不存在"})
			return
		}
		hours, _ := strconv.Atoi(c.DefaultQuery("hours", "24"))
		report, err := RunUsageAudit(c.Request.Context(), deps.Store, deps.CfgManager, adapter, account, time.Duration(hours)*time.Hour)
		if err != nil && report == nil {
			c.JSON(http.StatusOK, gin.H{"error": err.Error()})
			return
		}
		response := gin.H{"report": report}
		if err != nil {
			response["error"] = err.Error()
		}
		c.JSON(http.StatusOK, response)
	})

	// 渠道 Key 级余额探测（只读展示）：auto 识别 newapi_token/sub2api/newapi_billing
	group.POST("/accounts/:uid/key-balance", func(c *gin.Context) {
		var req struct {
			Protocol string `json:"protocol"`
			Group    string `json:"group"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求体解析失败"})
			return
		}
		account, found, err := deps.Store.Get(c.Param("uid"))
		if err != nil || !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "账号不存在"})
			return
		}
		apiType, _, err := provisionProtocolInfo(req.Protocol)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		fingerprint := ""
		for _, meta := range account.ProvisionedKeys {
			if meta.Protocol == strings.ToLower(req.Protocol) && meta.Group == req.Group {
				fingerprint = meta.KeyFingerprint
				break
			}
		}
		var channel *config.UpstreamConfig
		channels := protocolChannels(deps.CfgManager, apiType)
		for i := range channels {
			if matchesAccountChannel(channels[i], account, req.Group, fingerprint) {
				channel = &channels[i]
				break
			}
		}
		if channel == nil || len(channel.APIKeys) == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "渠道或可用 Key 不存在"})
			return
		}
		result := upstreamprobe.ProbeBalance(c.Request.Context(), upstreamprobe.BalanceProbeRequest{
			BaseURL:            channel.BaseURL,
			APIKey:             channel.APIKeys[0],
			InsecureSkipVerify: channel.InsecureSkipVerify,
		}, "auto")
		c.JSON(http.StatusOK, result)
	})
}
