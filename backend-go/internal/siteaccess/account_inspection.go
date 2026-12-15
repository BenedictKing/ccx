package siteaccess

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/BenedictKing/ccx/internal/config"
)

// accountInput 不接收托管元数据；账号匹配由存储与草稿共用。
type accountInput struct {
	UID            string `json:"uid"`
	CredentialMode string `json:"credentialMode"`
	SiteType       string `json:"siteType"`
	BaseURL        string `json:"baseUrl"`
	UserID         string `json:"userId"`
	AuthTokenMode  string `json:"authTokenMode"`
	AccessToken    string `json:"accessToken"`
}

func (in accountInput) candidate() SiteAccount {
	return SiteAccount{UID: in.UID, CredentialMode: in.CredentialMode, SiteType: in.SiteType, BaseURL: in.BaseURL,
		UserID: in.UserID, AuthTokenMode: in.AuthTokenMode, AccessToken: in.AccessToken}
}

// prepareAccount 识别草稿凭据的身份、查找对应本地账号，但不保存草稿或验收证据。
func prepareAccount(ctx context.Context, store *AccountStore, adapter *NewApiAdapter, in accountInput) (account SiteAccount, verificationErr, err error) {
	accounts, err := store.List()
	if err != nil {
		return SiteAccount{}, nil, err
	}
	candidate := in.candidate()
	account, _, err = resolveAccountCandidate(accounts, candidate, store.nowTime())
	if err != nil || account.CredentialMode == "key" {
		return account, nil, err
	}
	identity, verificationErr := verifyManagementIdentity(ctx, adapter, account)
	if errors.Is(verificationErr, errAccountIdentityMismatch) {
		return SiteAccount{}, nil, verificationErr
	}
	if verificationErr == nil && identity != "" {
		candidate.UserID = identity
		account, _, err = resolveAccountCandidate(accounts, candidate, store.nowTime())
	}
	return account, verificationErr, err
}

func verifyManagementIdentity(ctx context.Context, adapter *NewApiAdapter, account SiteAccount) (string, error) {
	token, err := account.plaintextAccessToken()
	if err != nil {
		return "", err
	}
	self, identity, err := adapterForAccount(account, adapter).VerifyWithFallback(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode)
	if err != nil {
		if account.SiteType == "newapi" && account.UserID != "" && isNewApiUserIDMismatch(err) {
			return "", errAccountIdentityMismatch
		}
		return "", err
	}
	if self != nil && self.ID > 0 {
		identity = strconv.Itoa(self.ID)
	} else if identity == "0" {
		identity = ""
	}
	if account.UserID != "" && identity != "" && account.UserID != identity {
		return "", errAccountIdentityMismatch
	}
	return identity, nil
}

type accountInspection struct {
	Account     accountResponse `json:"account"`
	Verified    bool            `json:"verified"`
	Error       string          `json:"error,omitempty"`
	Groups      []groupPreview  `json:"groups"`
	GroupsError string          `json:"groupsError,omitempty"`
	Keys        []remoteKeyView `json:"keys"`
	KeysError   string          `json:"keysError,omitempty"`
}

func inspectAccount(ctx context.Context, store *AccountStore, cm *config.ConfigManager, adapter *NewApiAdapter, in accountInput) (accountInspection, error) {
	account, verificationErr, err := prepareAccount(ctx, store, adapter, in)
	if err != nil {
		return accountInspection{}, err
	}
	groups, groupsErr, _ := listAccountGroups(ctx, adapter, account)
	keys := []remoteKeyView{}
	remote, keysErr, _ := fetchRemoteKeys(ctx, adapter, account)
	if keysErr == nil && len(remote) > 0 {
		// fetchRemoteKeys 已校验凭据可解密，这里不会失败。
		token, _ := account.plaintextAccessToken()
		keys = annotateLocalKeyUses(ctx, cm.GetConfig(), adapterForAccount(account, adapter), account, token, remote)
	}
	if account.CredentialMode == "key" {
		verificationErr = groupsErr
	}
	return accountInspection{
		Account: toAccountResponse(account), Verified: verificationErr == nil, Error: accountDiagnostic(account, verificationErr),
		Groups: groups, GroupsError: accountDiagnostic(account, groupsErr), Keys: keys, KeysError: accountDiagnostic(account, keysErr),
	}, nil
}

func listAccountKeys(ctx context.Context, adapter *NewApiAdapter, account SiteAccount) ([]NewApiToken, error, int) {
	remote, err, status := fetchRemoteKeys(ctx, adapter, account)
	items := make([]NewApiToken, 0, len(remote))
	for _, item := range remote {
		item.Key = ""
		items = append(items, item)
	}
	return items, err, status
}

// fetchRemoteKeys 返回站点原始 Key 列表（可能含掩码），调用方负责在响应前清除 Key 字段。
func fetchRemoteKeys(ctx context.Context, adapter *NewApiAdapter, account SiteAccount) ([]NewApiToken, error, int) {
	if account.CredentialMode == "key" {
		return nil, nil, http.StatusOK
	}
	token, err := account.plaintextAccessToken()
	if err != nil {
		return nil, err, http.StatusInternalServerError
	}
	remote, err := adapterForAccount(account, adapter).ListAllTokens(ctx, account, token)
	if err != nil {
		return nil, err, http.StatusBadGateway
	}
	return remote, nil, http.StatusOK
}

type groupPreview struct {
	DisplayName   string   `json:"displayName,omitempty"`
	Name          string   `json:"name"`
	Ratio         *float64 `json:"ratio"`
	Models        []string `json:"models"`
	Error         string   `json:"error,omitempty"`
	ModelsUnknown bool     `json:"modelsUnknown,omitempty"`
}

func listAccountGroups(ctx context.Context, adapter *NewApiAdapter, account SiteAccount) ([]groupPreview, error, int) {
	if account.CredentialMode == "key" {
		models, err := fetchInferenceModels(ctx, account)
		return []groupPreview{{Name: "imported", Models: models}}, err, http.StatusOK
	}
	groups := []groupPreview{}
	token, err := account.plaintextAccessToken()
	if err != nil {
		return groups, err, http.StatusInternalServerError
	}
	site := adapterForAccount(account, adapter)
	ratios, err := site.FetchGroups(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode)
	if err != nil {
		return groups, err, http.StatusOK
	}
	for name, ratio := range ratios {
		preview := groupPreview{Name: name, Ratio: &ratio}
		if sub, ok := site.(*sub2APIAdapter); ok {
			preview.DisplayName = sub.groupNames[name]
		}
		models, err := site.FetchGroupModels(ctx, account.BaseURL, token, account.UserID, account.AuthTokenMode, name)
		if errors.Is(err, ErrGroupModelsUnknown) {
			preview.ModelsUnknown = true
		} else if err != nil {
			preview.Error = accountDiagnostic(account, err)
		} else {
			preview.Models = models
		}
		groups = append(groups, preview)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return groups, nil, http.StatusOK
}

func accountDiagnostic(account SiteAccount, err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if token, _ := account.plaintextAccessToken(); token != "" {
		message = strings.ReplaceAll(message, token, "[已隐藏]")
	}
	return message
}
