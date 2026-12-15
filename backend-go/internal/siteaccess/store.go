// Package siteaccess 提供中转站（new-api 家族等）账号接入能力：
// 管理面认证、用户/分组/模型读取、远端推理 Key 的查重/创建/揭示，
// 以及管理凭证的加密持久化。独立于渠道调度，供各协议接入流程共用。
package siteaccess

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

// ProvisionedKeyMeta 记录已在远端站点创建的推理 Key 元数据（不含明文）。
// 明文只在创建当下经适配器取回并写入对应协议渠道，本存储不持久化明文。
type ProvisionedKeyMeta struct {
	Name     string `json:"name"`
	Group    string `json:"group,omitempty"`
	TokenID  int    `json:"tokenId,omitempty"`
	Protocol string `json:"protocol"` // messages / chat / responses / gemini
	// KeyFingerprint 是推理 Key 的 sha256 指纹（16 hex），用于对账时匹配本地渠道
	// 中的 Key；不明文持久化推理 Key。
	KeyFingerprint string `json:"keyFingerprint,omitempty"`
	Imported       bool   `json:"imported,omitempty"` // 已有 Key 由用户导入，不负责远端创建或删除
}

// SiteAccount 站点托管账号：管理凭证 + 已建远端 Key 元数据。
type SiteAccount struct {
	UID            string    `json:"uid"`
	SiteType       string    `json:"siteType"` // newapi / sub2api
	BaseURL        string    `json:"baseUrl"`
	UserID         string    `json:"userId,omitempty"`
	AuthTokenMode  string    `json:"authTokenMode,omitempty"`
	CredentialMode string    `json:"credentialMode,omitempty"` // management(默认) 或 key(仅推理凭据)
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`

	// AccessToken 是站点系统访问令牌，敏感数据。
	// 落盘时加密（$enc$ 前缀），通过 PlaintextAccessToken 取明文；
	// 列表/详情输出用 MaskedAccessToken 脱敏。
	AccessToken string `json:"accessToken,omitempty"`

	ProvisionedKeys []ProvisionedKeyMeta `json:"provisionedKeys,omitempty"`

	// Evidence 按协议+分组记录验收证据等级（配置/信息验证/真实请求）。
	Evidence              []ChannelEvidence  `json:"evidence,omitempty"`
	LastSyncAt            *time.Time         `json:"lastSyncAt,omitempty"`
	LastSyncError         string             `json:"lastSyncError,omitempty"`
	Plans                 []ProvisionRequest `json:"plans,omitempty"`
	LastMultiplierChanges []ReconcileAction  `json:"lastMultiplierChanges,omitempty"`

	// SiteRechargePrice 是站点 /api/status 公示的充值价格（¥/$），仅供参考，不写入渠道。
	SiteRechargePrice   *float64   `json:"siteRechargePrice,omitempty"`
	SiteRechargePriceAt *time.Time `json:"siteRechargePriceAt,omitempty"`

	// LastBalance 是最近一次成功读取的余额快照，读取失败时保留旧值。
	LastBalance *SiteBalance `json:"lastBalance,omitempty"`

	// LastUsageAudit 是最近一次成功生成的用量校准报告；生成失败保留旧报告，错误写入 LastUsageAuditError。
	LastUsageAudit      *UsageAuditReport `json:"lastUsageAudit,omitempty"`
	LastUsageAuditError string            `json:"lastUsageAuditError,omitempty"`
}

// DeriveAccountUID 优先使用站点用户身份；尚未识别用户时才以令牌指纹兜底。
func DeriveAccountUID(siteType, baseURL, userID, accessToken string) string {
	normalized := NormalizeSiteURL(baseURL)
	identity := "user:" + strings.TrimSpace(userID)
	if strings.TrimSpace(userID) == "" {
		identity = "token:" + accessToken
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimSpace(siteType), normalized, identity,
	}, "|")))
	return strings.TrimSpace(siteType) + "_" + hex.EncodeToString(sum[:8])
}

// MaskAccessToken 返回脱敏后的令牌展示形式（仅尾部 4 位）。
func MaskAccessToken(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 4 {
		return "****"
	}
	return "****" + token[len(token)-4:]
}

// MaskedAccessToken 返回脱敏后的令牌展示形式（仅尾部 4 位）。
func (a *SiteAccount) MaskedAccessToken() string {
	plain, err := a.plaintextAccessToken()
	if err != nil {
		return ""
	}
	return MaskAccessToken(plain)
}

// plaintextAccessToken 取管理令牌明文（落盘为密文时透明解密）。
func (a *SiteAccount) plaintextAccessToken() (string, error) {
	enc, err := sharedTokenEncryption()
	if err != nil {
		return "", err
	}
	return enc.decryptToken(a.AccessToken)
}

// AccountStore 是站点账号的 JSON 持久化存储，落盘字段加密、写盘原子化。
type AccountStore struct {
	path           string
	mu             sync.RWMutex
	operations     sync.Mutex // 接入与对账串行化，避免同一远端 Key 被并发创建
	now            func() time.Time
	saveCount      int
	evidenceWrites map[evidenceWriteKey]evidenceWriteState
}

var (
	sharedEnc     *tokenEncryption
	sharedEncOnce sync.Once
	sharedEncErr  error
)

func sharedTokenEncryption() (*tokenEncryption, error) {
	sharedEncOnce.Do(func() {
		sharedEnc, sharedEncErr = newTokenEncryption()
	})
	return sharedEnc, sharedEncErr
}

// NewAccountStore 创建账号存储；path 为 JSON 文件路径（不存在时按空存储启动）。
func NewAccountStore(path string) *AccountStore {
	return &AccountStore{path: path}
}

func (s *AccountStore) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Upsert 写入或更新账号；AccessToken 为明文，落盘前加密。
// 更新凭据时保留已有托管记录；元数据写入应使用 Patch 在锁内完成。
// 返回实际使用的账号 UID。
func (s *AccountStore) Upsert(account SiteAccount) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts, err := s.loadLocked()
	if err != nil {
		return "", err
	}
	account, index, err := resolveAccountCandidate(accounts, account, s.nowTime())
	if err != nil {
		return "", err
	}
	enc, err := sharedTokenEncryption()
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(account.AccessToken, encryptedTokenPrefix) {
		account.AccessToken, err = enc.encryptToken(account.AccessToken)
		if err != nil {
			return "", err
		}
	}
	if index < 0 {
		accounts = append(accounts, account)
	} else {
		accounts[index] = account
	}
	if err := s.saveLocked(accounts); err != nil {
		return "", err
	}
	s.invalidateEvidenceWritesLocked(account.UID)
	return account.UID, nil
}

var errAccountIdentityMismatch = errors.New("账号身份不匹配，请单独接入新账号")

func resolveAccountCandidate(accounts []SiteAccount, candidate SiteAccount, now time.Time) (SiteAccount, int, error) {
	if candidate.CredentialMode == "" {
		candidate.CredentialMode = "management"
	}
	if candidate.CredentialMode != "management" && candidate.CredentialMode != "key" {
		return SiteAccount{}, -1, fmt.Errorf("不支持的凭据类型")
	}
	if candidate.SiteType != "newapi" && candidate.SiteType != "sub2api" {
		return SiteAccount{}, -1, fmt.Errorf("不支持的站点类型")
	}
	candidate.BaseURL = NormalizeSiteURL(candidate.BaseURL)
	base, err := url.Parse(candidate.BaseURL)
	if err != nil || base.Host == "" || base.User != nil || (base.Scheme != "https" && base.Scheme != "http") {
		return SiteAccount{}, -1, fmt.Errorf("请输入有效的 HTTP(S) 站点地址，不要在地址中包含凭据")
	}
	candidate.UserID = strings.TrimSpace(candidate.UserID)
	plain, err := candidate.plaintextAccessToken()
	if err != nil {
		return SiteAccount{}, -1, err
	}
	index := -1
	for i, existing := range accounts {
		existingMode := existing.CredentialMode
		if existingMode == "" {
			existingMode = "management"
		}
		sameSite := existingMode == candidate.CredentialMode && existing.SiteType == candidate.SiteType && NormalizeSiteURL(existing.BaseURL) == candidate.BaseURL
		matches := candidate.UID != "" && existing.UID == candidate.UID
		if sameSite {
			if plain != "" {
				oldToken, _ := existing.plaintextAccessToken()
				if oldToken == plain {
					if candidate.UID != "" && existing.UID != candidate.UID {
						return SiteAccount{}, -1, errAccountIdentityMismatch
					}
					matches = true
				}
			}
			if candidate.UID == "" && candidate.UserID != "" && existing.UserID == candidate.UserID {
				matches = true
			}
		}
		if !matches {
			continue
		}
		if index >= 0 || !sameSite || (existing.UserID != "" && candidate.UserID != "" && existing.UserID != candidate.UserID) {
			return SiteAccount{}, -1, errAccountIdentityMismatch
		}
		index = i
	}
	if index >= 0 {
		existing := accounts[index]
		existing.BaseURL = candidate.BaseURL
		existing.CredentialMode = candidate.CredentialMode
		if candidate.AuthTokenMode != "" {
			existing.AuthTokenMode = candidate.AuthTokenMode
		}
		if candidate.UserID != "" {
			existing.UserID = candidate.UserID
		}
		if plain != "" {
			existing.AccessToken = candidate.AccessToken
		}
		existing.UpdatedAt = now
		return existing, index, nil
	}
	if candidate.UID != "" {
		return SiteAccount{}, -1, fmt.Errorf("账号不存在: %s", candidate.UID)
	}
	if strings.TrimSpace(plain) == "" {
		return SiteAccount{}, -1, fmt.Errorf("新账号必须提供管理令牌或推理 Key")
	}
	identityType := candidate.SiteType
	if candidate.CredentialMode == "key" {
		identityType += "_key"
	}
	candidate.UID = DeriveAccountUID(identityType, candidate.BaseURL, candidate.UserID, plain)
	candidate.CreatedAt = now
	candidate.UpdatedAt = now
	return candidate, -1, nil
}

// Patch 在同一临界区读取、修改并保存账号，避免接入与业务证据相互覆盖。
func (s *AccountStore) Patch(uid string, mutate func(*SiteAccount) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts, err := s.loadLocked()
	if err != nil {
		return err
	}
	for i := range accounts {
		if accounts[i].UID != uid {
			continue
		}
		before := append([]ChannelEvidence(nil), accounts[i].Evidence...)
		if err := mutate(&accounts[i]); err != nil {
			return err
		}
		accounts[i].UpdatedAt = time.Now()
		if err := s.saveLocked(accounts); err != nil {
			return err
		}
		// 外部改写证据后节流摘要不再代表磁盘内容，下一次证据记录必须重新写盘。
		if !reflect.DeepEqual(before, accounts[i].Evidence) {
			s.invalidateEvidenceWritesLocked(uid)
		}
		return nil
	}
	return fmt.Errorf("账号不存在: %s", uid)
}

// Get 按 UID 取账号；返回副本的 AccessToken 仍为密文，需要明文时用 PlaintextAccessToken。
func (s *AccountStore) Get(uid string) (SiteAccount, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	accounts, err := s.loadLocked()
	if err != nil {
		return SiteAccount{}, false, err
	}
	for _, a := range accounts {
		if a.UID == uid {
			return a, true, nil
		}
	}
	return SiteAccount{}, false, nil
}

// List 返回全部账号（AccessToken 为密文，展示用 MaskedAccessToken）。
func (s *AccountStore) List() ([]SiteAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadLocked()
}

// PlaintextAccessToken 取指定账号的管理令牌明文。
func (s *AccountStore) PlaintextAccessToken(uid string) (string, error) {
	account, found, err := s.Get(uid)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("[SiteAccess-Store] 账号不存在: %s", uid)
	}
	return account.plaintextAccessToken()
}

// Delete 按 UID 删除账号；不存在时不报错。
func (s *AccountStore) Delete(uid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts, err := s.loadLocked()
	if err != nil {
		return err
	}
	kept := accounts[:0]
	for _, a := range accounts {
		if a.UID != uid {
			kept = append(kept, a)
		}
	}
	if err := s.saveLocked(kept); err != nil {
		return err
	}
	s.invalidateEvidenceWritesLocked(uid)
	return nil
}

func (s *AccountStore) loadLocked() ([]SiteAccount, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("[SiteAccess-Store] 读取失败: %w", err)
	}
	if len(data) == 0 {
		return nil, nil
	}
	var accounts []SiteAccount
	if err := json.Unmarshal(data, &accounts); err != nil {
		return nil, fmt.Errorf("[SiteAccess-Store] 解析失败: %w", err)
	}
	return accounts, nil
}

// saveLocked 原子写盘：先写临时文件再 rename，避免中途崩溃留下半个 JSON。
func (s *AccountStore) saveLocked(accounts []SiteAccount) error {
	data, err := json.MarshalIndent(accounts, "", "  ")
	if err != nil {
		return fmt.Errorf("[SiteAccess-Store] 序列化失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("[SiteAccess-Store] 创建目录失败: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("[SiteAccess-Store] 写临时文件失败: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("[SiteAccess-Store] 替换文件失败: %w", err)
	}
	s.saveCount++
	return nil
}
