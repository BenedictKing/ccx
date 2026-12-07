package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	maxBackups      = 10
	keyRecoveryTime = 5 * time.Minute
	maxFailureCount = 3

	// backupTimeLayout 是配置备份文件名里的时间戳格式，固定宽度保证文件名字典序与时间序一致。
	backupTimeLayout = "2006-01-02T15-04-05.000000000"

	// configReloadDebounce 是 watcher 收到文件变更后的防抖窗口：
	// 在窗口内的连续事件合并为一次 loadConfig，避免编辑器原子保存或快速多次写入触发多次重载。
	configReloadDebounce = 100 * time.Millisecond
)

// NewConfigManager 创建配置管理器
func NewConfigManager(configFile string, backupDir string) (*ConfigManager, error) {
	cm := &ConfigManager{
		configFile:      configFile,
		backupDir:       backupDir,
		failedKeysCache: make(map[string]*FailedKey),
		keyRecoveryTime: keyRecoveryTime,
		maxFailureCount: maxFailureCount,
		stopChan:        make(chan struct{}),
		reloadCh:        make(chan struct{}, 1),
	}

	// 仅首次启动时创建缺失的配置。热重载期间文件可能暂时被移走。
	if _, err := os.Stat(configFile); os.IsNotExist(err) {
		if err := cm.createDefaultConfig(); err != nil {
			return nil, err
		}
	} else if err := cm.loadConfig(); err != nil {
		return nil, err
	}

	// 启动文件监听
	if err := cm.startWatcher(); err != nil {
		log.Printf("[Config-Watcher] 警告: 启动配置文件监听失败: %v", err)
	}

	// 启动定期清理
	cm.backgroundWG.Add(1)
	go func() {
		defer cm.backgroundWG.Done()
		cm.cleanupExpiredFailures()
	}()

	return cm, nil
}

// loadConfig 加载配置
func (cm *ConfigManager) loadConfig() (loadErr error) {
	cm.mu.Lock()
	// 迁移只修改下方独立解码的候选配置。回滚要保留原渠道对象及其时间值。
	previousConfig := cm.config
	previousSelfWriteSum := cm.selfWriteSum
	lockHeld := true
	defer func() {
		if loadErr != nil {
			cm.config = previousConfig
			cm.selfWriteSum = previousSelfWriteSum
		}
		if lockHeld {
			cm.mu.Unlock()
		}
	}()

	// 读取配置文件
	data, err := os.ReadFile(cm.configFile)
	if err != nil {
		return err
	}
	var rawConfig map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawConfig); err != nil {
		return err
	}
	_, hasChannelsV3 := rawConfig["channelsV3"]
	_, hasAuthoritativeVersion := rawConfig["channelAuthoritativeVersion"]
	if hasChannelsV3 || hasAuthoritativeVersion {
		return fmt.Errorf("检测到 3.0 权威渠道配置：精简版只支持 2.9 协议渠道配置，已拒绝加载以保护原数据")
	}

	var loaded Config
	if err := json.Unmarshal(data, &loaded); err != nil {
		return err
	}
	cm.config = loaded
	// 外部配置已载入，旧的自写摘要不再代表当前内存状态。
	cm.selfWriteSum = ""

	// 兼容旧配置：检查 FuzzyModeEnabled 字段是否存在
	// 如果不存在，默认设为 true（新功能默认启用）
	needSaveDefaults := cm.applyConfigDefaults(data)
	if cm.migrateChannelGroupMultipliers(rawConfig) {
		needSaveDefaults = true
	}
	if normalizeChannelUIDs(&cm.config) {
		needSaveDefaults = true
	}
	if cm.applyServiceTypeDefaults() {
		needSaveDefaults = true
	}
	if cm.applyCodexToolCompatMigration(data) {
		needSaveDefaults = true
	}
	if cm.migrateFableModelMapping() {
		needSaveDefaults = true
	}
	if cm.migrateFableReasoningMapping() {
		needSaveDefaults = true
	}
	if warnRetiredSubagentModels(rawConfig) {
		needSaveDefaults = true
	}

	// 兼容旧格式：检测是否需要迁移
	needMigration := cm.migrateOldFormat()
	if cm.normalizeChannelPriorities() {
		needSaveDefaults = true
	}

	// 如果有默认值迁移或格式迁移，保存配置
	if needSaveDefaults || needMigration {
		if err := cm.saveConfigLocked(cm.config); err != nil {
			log.Printf("[Config-Migration] 警告: 保存迁移后的配置失败: %v", err)
			return err
		}
		if needMigration {
			log.Printf("[Config-Migration] 配置迁移完成")
		}
	}

	// 自检：没有配置 key 的渠道自动暂停
	if cm.validateChannelKeys() {
		if err := cm.saveConfigLocked(cm.config); err != nil {
			log.Printf("[Config-Validate] 警告: 保存自检后的配置失败: %v", err)
			return err
		}
	}

	// 成功加载后通知回调（在锁内构造快照，释放锁后通知）
	lockHeld = false
	cm.fireConfigChangeCallbacks()
	return nil
}

// createDefaultConfig 创建默认配置
func (cm *ConfigManager) createDefaultConfig() error {
	defaultConfig := Config{
		Upstream:                 []UpstreamConfig{},
		CurrentUpstream:          0,
		ResponsesUpstream:        []UpstreamConfig{},
		CurrentResponsesUpstream: 0,
		GeminiUpstream:           []UpstreamConfig{},
		VectorsUpstream:          []UpstreamConfig{},
		FuzzyModeEnabled:         true, // 默认启用 Fuzzy 模式
		ThinkingCache: ThinkingCacheConfig{
			TTLHours: ThinkingCacheDefaultTTLHours,
		},
		// StripBillingHeader 旧全局字段默认关闭；新语义已下沉到渠道级开关
	}

	if err := os.MkdirAll(filepath.Dir(cm.configFile), 0700); err != nil {
		return err
	}

	return cm.saveConfigLocked(defaultConfig)
}

// applyConfigDefaults 应用配置默认值
// rawJSON: 原始 JSON 数据，用于检测字段是否存在
// 返回: 是否有字段需要迁移（需要保存配置）
func (cm *ConfigManager) applyConfigDefaults(rawJSON []byte) bool {
	needSave := false

	// FuzzyModeEnabled 默认值处理：
	// 由于 bool 零值是 false，无法区分"用户设为 false"和"字段不存在"
	// 通过检查原始 JSON 是否包含该字段来判断
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawJSON, &rawMap); err == nil {
		if _, exists := rawMap["fuzzyModeEnabled"]; !exists {
			// 字段不存在，设为默认值 true
			cm.config.FuzzyModeEnabled = true
			needSave = true
			log.Printf("[Config-Migration] FuzzyModeEnabled 字段不存在，设为默认值 true")
		}
		if _, exists := rawMap["stripBillingHeader"]; !exists {
			// 字段不存在，保留零值 false；新语义默认关闭，仅旧配置显式存在时才迁移
		}
		if _, exists := rawMap["thinkingCache"]; !exists {
			cm.config.ThinkingCache.TTLHours = ThinkingCacheDefaultTTLHours
			needSave = true
			log.Printf("[Config-Migration] thinkingCache 字段不存在，ttlHours 设为默认值 %d", ThinkingCacheDefaultTTLHours)
		} else {
			normalized := NormalizeThinkingCacheTTLHours(cm.config.ThinkingCache.TTLHours)
			if cm.config.ThinkingCache.TTLHours != normalized {
				cm.config.ThinkingCache.TTLHours = normalized
				needSave = true
				log.Printf("[Config-Migration] thinkingCache.ttlHours 已归一化为 %d", normalized)
			}
		}

		// 将旧全局 stripBillingHeader 迁移到已有 messages 渠道级字段
		// 仅当旧全局字段显式存在、且渠道级字段未显式设置时才迁移，避免覆盖用户显式配置
		if _, exists := rawMap["stripBillingHeader"]; exists {
			migrated := cm.migrateStripBillingHeaderToChannels(rawMap)
			if cm.config.StripBillingHeader {
				cm.config.StripBillingHeader = false
				needSave = true
				log.Printf("[Config-Migration] 旧全局 stripBillingHeader 开关已清理，后续仅使用渠道级配置")
			}
			needSave = migrated || needSave
		}
	}

	return needSave
}

// migrateStripBillingHeaderToChannels 将旧全局 StripBillingHeader 迁移到 messages 渠道级字段。
// 仅当渠道级字段未显式设置时才复制，避免覆盖用户显式配置。
func (cm *ConfigManager) migrateStripBillingHeaderToChannels(rawMap map[string]json.RawMessage) bool {
	updated := false
	apply := func(raw json.RawMessage, channels *[]UpstreamConfig, channelName string) {
		var rawChannels []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &rawChannels); err != nil {
			return
		}
		for i := range *channels {
			if i >= len(rawChannels) {
				continue
			}
			if (*channels)[i].StripBillingHeader != nil {
				// 已显式设置，不覆盖
				continue
			}
			rawChannel := rawChannels[i]
			if _, exists := rawChannel["stripBillingHeader"]; exists {
				// JSON 中已存在渠道级字段，不迁移
				continue
			}
			v := cm.config.StripBillingHeader
			(*channels)[i].StripBillingHeader = &v
			updated = true
			log.Printf("[Config-Migration] %s 渠道 [%d] %s StripBillingHeader 已从全局迁移为 %v", channelName, i, (*channels)[i].Name, v)
		}
	}
	if raw, ok := rawMap["upstream"]; ok {
		apply(raw, &cm.config.Upstream, "Messages")
	}
	// 仅迁移 messages 渠道，其他渠道类型不涉及该功能
	return updated
}

func (cm *ConfigManager) applyCodexToolCompatMigration(rawJSON []byte) bool {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawJSON, &rawMap); err != nil {
		return false
	}
	updated := false
	apply := func(raw json.RawMessage, channels *[]UpstreamConfig, channelName string) {
		var rawChannels []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &rawChannels); err != nil {
			return
		}
		for i := range *channels {
			if i >= len(rawChannels) {
				continue
			}
			rawChannel := rawChannels[i]
			if (*channels)[i].CodexToolCompat != nil {
				continue
			}
			if rawCodexToolsCompat, ok := rawChannel["codexToolsCompat"]; ok {
				var v bool
				if err := json.Unmarshal(rawCodexToolsCompat, &v); err == nil {
					(*channels)[i].CodexToolCompat = &v
					updated = true
					log.Printf("[Config-Migration] %s 渠道 [%d] %s codexToolsCompat 已迁移为 codexToolCompat", channelName, i, (*channels)[i].Name)
				}
				continue
			}
			if rawStrip, ok := rawChannel["stripCodexClientTools"]; ok {
				var v bool
				if err := json.Unmarshal(rawStrip, &v); err == nil && v {
					(*channels)[i].CodexToolCompat = &v
					updated = true
					log.Printf("[Config-Migration] %s 渠道 [%d] %s stripCodexClientTools 已迁移为 codexToolCompat", channelName, i, (*channels)[i].Name)
				}
			}
		}
	}
	if raw, ok := rawMap["upstream"]; ok {
		apply(raw, &cm.config.Upstream, "Messages")
	}
	if raw, ok := rawMap["responsesUpstream"]; ok {
		apply(raw, &cm.config.ResponsesUpstream, "Responses")
	}
	if raw, ok := rawMap["geminiUpstream"]; ok {
		apply(raw, &cm.config.GeminiUpstream, "Gemini")
	}
	if raw, ok := rawMap["chatUpstream"]; ok {
		apply(raw, &cm.config.ChatUpstream, "Chat")
	}
	if raw, ok := rawMap["imagesUpstream"]; ok {
		apply(raw, &cm.config.ImagesUpstream, "Images")
	}
	if raw, ok := rawMap["vectorsUpstream"]; ok {
		apply(raw, &cm.config.VectorsUpstream, "Vectors")
	}
	return updated
}

// migrateFableModelMapping 自动为现有渠道补齐 fable 模型映射。
// 若渠道 modelMapping 中存在 "opus" 映射但缺少 "fable"，则将 "fable" 指向同一目标。
// 确保已有 opus 转发配置的渠道在升级后无需手动添加 fable 条目。
func (cm *ConfigManager) migrateFableModelMapping() bool {
	updated := false
	apply := func(channels []UpstreamConfig, channelName string) {
		for i := range channels {
			mm := channels[i].ModelMapping
			if mm == nil {
				continue
			}
			opusTarget, hasOpus := mm["opus"]
			_, hasFable := mm["fable"]
			if hasOpus && !hasFable {
				mm["fable"] = opusTarget
				updated = true
				log.Printf("[Config-Migration] %s 渠道 [%d] %s modelMapping 已自动补齐 fable -> %s（与 opus 一致）", channelName, i, channels[i].Name, opusTarget)
			}
		}
	}
	apply(cm.config.Upstream, "Messages")
	apply(cm.config.ResponsesUpstream, "Responses")
	apply(cm.config.GeminiUpstream, "Gemini")
	apply(cm.config.ChatUpstream, "Chat")
	apply(cm.config.ImagesUpstream, "Images")
	return updated
}

// migrateFableReasoningMapping 自动为现有渠道补齐 fable 推理强度映射。
// 若渠道 reasoningMapping 中存在 "opus" 映射但缺少 "fable"，则将 "fable" 指向同一 effort。
// 确保已有 opus 思考强度配置的渠道在升级后自动继承到 fable。
func (cm *ConfigManager) migrateFableReasoningMapping() bool {
	updated := false
	apply := func(channels []UpstreamConfig, channelName string) {
		for i := range channels {
			rm := channels[i].ReasoningMapping
			if rm == nil {
				continue
			}
			opusEffort, hasOpus := rm["opus"]
			_, hasFable := rm["fable"]
			if hasOpus && !hasFable {
				rm["fable"] = opusEffort
				updated = true
				log.Printf("[Config-Migration] %s 渠道 [%d] %s reasoningMapping 已自动补齐 fable -> %s（与 opus 一致）", channelName, i, channels[i].Name, opusEffort)
			}
		}
	}
	apply(cm.config.Upstream, "Messages")
	apply(cm.config.ResponsesUpstream, "Responses")
	apply(cm.config.GeminiUpstream, "Gemini")
	apply(cm.config.ChatUpstream, "Chat")
	apply(cm.config.ImagesUpstream, "Images")
	return updated
}

func (cm *ConfigManager) applyServiceTypeDefaults() bool {
	updated := false

	apply := func(channels []UpstreamConfig, fallback, channelName string) {
		for i := range channels {
			normalized := normalizeUpstreamServiceType(channels[i].ServiceType, fallback)
			if channels[i].ServiceType != normalized {
				channels[i].ServiceType = normalized
				updated = true
				log.Printf("[Config-Migration] %s 渠道 [%d] %s serviceType 为空，已回填为 %s", channelName, i, channels[i].Name, normalized)
			}

			if channels[i].ServiceType == "copilot" && strings.TrimSpace(channels[i].BaseURL) == "" && len(channels[i].BaseURLs) == 0 {
				applyDefaultBaseURL(&channels[i])
				updated = true
				log.Printf("[Config-Migration] %s 渠道 [%d] %s Copilot BaseURL 为空，已回填为 %s", channelName, i, channels[i].Name, channels[i].BaseURL)
			}
		}
	}

	apply(cm.config.Upstream, "claude", "Messages")
	apply(cm.config.ResponsesUpstream, "responses", "Responses")
	apply(cm.config.GeminiUpstream, "gemini", "Gemini")
	apply(cm.config.ChatUpstream, "openai", "Chat")
	for i := range cm.config.VectorsUpstream {
		normalized, err := normalizeVectorsServiceType(cm.config.VectorsUpstream[i].ServiceType)
		if err != nil {
			cm.config.VectorsUpstream[i].ServiceType = "openai"
			updated = true
			log.Printf("[Config-Migration] Vectors 渠道 [%d] %s serviceType=%s 不受支持，已强制改为 openai", i, cm.config.VectorsUpstream[i].Name, normalizeUpstreamServiceType(cm.config.VectorsUpstream[i].ServiceType, "openai"))
			continue
		}
		if cm.config.VectorsUpstream[i].ServiceType != normalized {
			cm.config.VectorsUpstream[i].ServiceType = normalized
			updated = true
			log.Printf("[Config-Migration] Vectors 渠道 [%d] %s serviceType 为空，已回填为 %s", i, cm.config.VectorsUpstream[i].Name, normalized)
		}
	}
	for i := range cm.config.ImagesUpstream {
		normalized, err := normalizeImagesServiceType(cm.config.ImagesUpstream[i].ServiceType)
		if err != nil {
			cm.config.ImagesUpstream[i].ServiceType = "openai"
			updated = true
			log.Printf("[Config-Migration] Images 渠道 [%d] %s serviceType=%s 不受支持，已强制改为 openai", i, cm.config.ImagesUpstream[i].Name, normalizeUpstreamServiceType(cm.config.ImagesUpstream[i].ServiceType, "openai"))
			continue
		}
		if cm.config.ImagesUpstream[i].ServiceType != normalized {
			cm.config.ImagesUpstream[i].ServiceType = normalized
			updated = true
			log.Printf("[Config-Migration] Images 渠道 [%d] %s serviceType 为空，已回填为 %s", i, cm.config.ImagesUpstream[i].Name, normalized)
		}
	}

	return updated
}

// migrateOldFormat 迁移旧格式配置，返回是否有迁移
func (cm *ConfigManager) migrateOldFormat() bool {
	needMigration := false

	// 迁移 Messages 渠道
	if cm.migrateUpstreams(cm.config.Upstream, cm.config.CurrentUpstream, "Messages") {
		needMigration = true
	}

	// 迁移 Responses 渠道
	if cm.migrateUpstreams(cm.config.ResponsesUpstream, cm.config.CurrentResponsesUpstream, "Responses") {
		needMigration = true
	}

	if needMigration {
		log.Printf("[Config-Migration] 检测到旧格式配置，正在迁移到新格式...")
	}

	return needMigration
}

// migrateUpstreams 迁移单个渠道列表
func (cm *ConfigManager) migrateUpstreams(upstreams []UpstreamConfig, currentIdx int, name string) bool {
	if len(upstreams) == 0 {
		return false
	}

	// 检查是否已有 status 字段
	for _, up := range upstreams {
		if up.Status != "" {
			return false
		}
	}

	// 需要迁移
	if currentIdx < 0 || currentIdx >= len(upstreams) {
		currentIdx = 0
	}

	for i := range upstreams {
		if i == currentIdx {
			upstreams[i].Status = "active"
		} else {
			upstreams[i].Status = "disabled"
		}
	}

	log.Printf("[Config-Migration] %s 渠道 [%d] %s 已设置为 active，其他 %d 个渠道已设为 disabled",
		name, currentIdx, upstreams[currentIdx].Name, len(upstreams)-1)

	return true
}

// validateChannelKeys 自检渠道密钥配置
// 没有配置 API key 的渠道，即使状态为 active 也应暂停
// 返回 true 表示有配置被修改，需要保存
func (cm *ConfigManager) validateChannelKeys() bool {
	modified := false

	// 检查 Messages 渠道
	for i := range cm.config.Upstream {
		upstream := &cm.config.Upstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		// 如果是 active 状态但没有配置 key，自动设为 suspended
		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("[Config-Validate] 警告: Messages 渠道 [%d] %s 没有配置 API key，已自动暂停", i, upstream.Name)
		}
	}

	// 检查 Responses 渠道
	for i := range cm.config.ResponsesUpstream {
		upstream := &cm.config.ResponsesUpstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		// 如果是 active 状态但没有配置 key，自动设为 suspended
		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("[Config-Validate] 警告: Responses 渠道 [%d] %s 没有配置 API key，已自动暂停", i, upstream.Name)
		}
	}

	// 检查 Chat 渠道
	for i := range cm.config.ChatUpstream {
		upstream := &cm.config.ChatUpstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		// 如果是 active 状态但没有配置 key，自动设为 suspended
		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("[Config-Validate] 警告: Chat 渠道 [%d] %s 没有配置 API key，已自动暂停", i, upstream.Name)
		}
	}

	// 检查 Gemini 渠道
	for i := range cm.config.GeminiUpstream {
		upstream := &cm.config.GeminiUpstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		// 如果是 active 状态但没有配置 key，自动设为 suspended
		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("[Config-Validate] 警告: Gemini 渠道 [%d] %s 没有配置 API key，已自动暂停", i, upstream.Name)
		}
	}

	// 检查 Images 渠道
	for i := range cm.config.ImagesUpstream {
		upstream := &cm.config.ImagesUpstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		// 如果是 active 状态但没有配置 key，自动设为 suspended
		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("[Config-Validate] 警告: Images 渠道 [%d] %s 没有配置 API key，已自动暂停", i, upstream.Name)
		}
	}

	// 检查 Vectors 渠道
	for i := range cm.config.VectorsUpstream {
		upstream := &cm.config.VectorsUpstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("[Config-Validate] 警告: Vectors 渠道 [%d] %s 没有配置 API key，已自动暂停", i, upstream.Name)
		}
	}

	return modified
}

// normalizeChannelPriorities 为未配置的优先级补写显式值，且不改变补写前的调度顺序。
// 调度把未配置（<=0）的优先级回退为数组下标：混合配置因此按下标补写，下标 0 取 1 仍排最前。
// 六类渠道分别归一化，保留已有正数优先级；全未配置时没有显式优先级需要穿插，按旧索引顺序分配 1..N。
func (cm *ConfigManager) normalizeChannelPriorities() bool {
	changed := false
	normalize := func(channels []UpstreamConfig) {
		hasExplicit := false
		for i := range channels {
			if channels[i].Priority > 0 {
				hasExplicit = true
				break
			}
		}
		for i := range channels {
			if channels[i].Priority > 0 {
				continue
			}
			priority := i + 1
			if hasExplicit {
				priority = max(i, 1)
			}
			if channels[i].Priority != priority {
				channels[i].Priority = priority
				changed = true
			}
		}
	}
	normalize(cm.config.Upstream)
	normalize(cm.config.ResponsesUpstream)
	normalize(cm.config.ChatUpstream)
	normalize(cm.config.GeminiUpstream)
	normalize(cm.config.ImagesUpstream)
	normalize(cm.config.VectorsUpstream)
	return changed
}

// saveConfigLocked 保存配置（已加锁）。
// 旧配置文件已存在时必须先成功备份，备份失败则中止保存并返回错误，不覆盖主配置。
func (cm *ConfigManager) saveConfigLocked(config Config) error {
	normalizeChannelUIDs(&config)
	// 备份当前配置
	if err := cm.backupConfig(); err != nil {
		return fmt.Errorf("备份配置失败，已中止保存: %w", err)
	}

	// 清理已废弃字段，确保不会被序列化到 JSON
	config.CurrentUpstream = 0
	config.CurrentResponsesUpstream = 0

	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	if err := writeConfigFile(cm.configFile, data); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	cm.selfWriteSum = string(sum[:])
	cm.config = config
	return nil
}

// skipReloadIfSelfWritten 仅跳过内存已经包含的自身保存结果。
func (cm *ConfigManager) skipReloadIfSelfWritten() bool {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	if cm.selfWriteSum == "" {
		return false
	}
	data, err := os.ReadFile(cm.configFile)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(data)
	return string(sum[:]) == cm.selfWriteSum
}

// SaveConfig 保存配置
func (cm *ConfigManager) SaveConfig() error {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return cm.saveConfigLocked(cm.config)
}

// backupConfig 把当前配置文件备份到备份目录，并在成功后清理超出上限的旧备份。
// 旧配置文件不存在（首次保存）时无需备份，返回 nil；
// 此后检查配置文件、创建备份目录、读取旧文件、写入备份任一步失败都返回错误，
// 由调用方中止本次保存，避免在没有备份的情况下覆盖主配置。
func (cm *ConfigManager) backupConfig() error {
	if _, err := os.Stat(cm.configFile); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return backupFailure("检查配置文件", err)
	}

	backupDir := cm.backupDir
	if backupDir == "" {
		backupDir = filepath.Join(filepath.Dir(cm.configFile), "backups")
	}
	if err := os.MkdirAll(backupDir, 0700); err != nil { // 仅所有者可访问
		return backupFailure("创建备份目录", err)
	}

	// 读取当前配置
	data, err := os.ReadFile(cm.configFile)
	if err != nil {
		return backupFailure("读取配置文件", err)
	}

	// 创建备份文件
	timestamp := time.Now().Format(backupTimeLayout)
	backupFile := filepath.Join(backupDir, fmt.Sprintf("config-%s.json", timestamp))
	if err := os.WriteFile(backupFile, data, 0600); err != nil { // 仅所有者可读写
		return backupFailure("写入备份文件", err)
	}

	// 清理旧备份（清理失败不影响本次保存）
	cm.cleanupOldBackups(backupDir)
	return nil
}

// backupFailure 记录并返回备份错误。多数调用方只向 API 返回笼统的保存失败，
// 这里必须留下日志，否则无法判断保存是因为哪一步备份失败而中止。
func backupFailure(step string, err error) error {
	wrapped := fmt.Errorf("%s失败: %w", step, err)
	log.Printf("[Config-Backup] 配置备份失败，已中止本次保存: %v", wrapped)
	return wrapped
}

// isConfigBackupFile 按命名规则判断文件名是否为本模块生成的配置备份：config-<时间戳>.json。
// 清理只处理符合该格式的文件，备份目录里的其他文件（手动副本、说明文件、子目录）一律不动。
func isConfigBackupFile(name string) bool {
	if !strings.HasPrefix(name, "config-") || !strings.HasSuffix(name, ".json") {
		return false
	}
	stamp := strings.TrimSuffix(strings.TrimPrefix(name, "config-"), ".json")
	if len(stamp) != len(backupTimeLayout) {
		return false
	}
	_, err := time.Parse(backupTimeLayout, stamp)
	return err == nil
}

// cleanupOldBackups 清理超出保留上限的旧备份。
// 只统计并删除符合本模块命名格式的备份文件；ReadDir 按文件名排序，
// 时间戳格式保证字典序与时间序一致，因此最旧的备份排在最前。
func (cm *ConfigManager) cleanupOldBackups(backupDir string) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return
	}

	backups := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !isConfigBackupFile(entry.Name()) {
			continue
		}
		backups = append(backups, entry.Name())
	}
	if len(backups) <= maxBackups {
		return
	}

	// 删除最旧的备份
	for _, name := range backups[:len(backups)-maxBackups] {
		if err := os.Remove(filepath.Join(backupDir, name)); err != nil {
			log.Printf("[Config-Backup] 警告: 清理旧备份失败: %v", err)
		}
	}
}

// startWatcher 启动配置目录监听。
func (cm *ConfigManager) startWatcher() error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}

	var paths []string
	var poll *time.Ticker
	var pollC <-chan time.Time
	var watchedTarget os.FileInfo
	updateWatches := func() error {
		next, err := configFilePaths(cm.configFile)
		if err != nil {
			return err
		}
		partial, err := watchConfigDirs(watcher, next)
		if err != nil {
			return err
		}
		paths = next
		if partial {
			// 文件监听跟随 inode，无法得知同名路径已指向目录中的另一个文件。
			watchedTarget, _ = os.Stat(next[len(next)-1])
			if poll == nil {
				poll = time.NewTicker(250 * time.Millisecond)
				pollC = poll.C
			}
		} else if poll != nil {
			poll.Stop()
			poll, pollC = nil, nil
		}
		return nil
	}
	if err := updateWatches(); err != nil {
		_ = watcher.Close()
		return err
	}

	cm.watcher = watcher

	cm.backgroundWG.Add(1)
	go func() {
		defer cm.backgroundWG.Done()
		defer func() {
			if poll != nil {
				poll.Stop()
			}
		}()
		for {
			var event fsnotify.Event
			select {
			case <-cm.stopChan:
				return
			case <-pollC:
				current, err := os.Stat(cm.configFile)
				if err != nil || os.SameFile(current, watchedTarget) {
					continue
				}
				// kqueue 的入口目录也可能仍持有旧 inode；重建其隐式文件监听。
				for _, path := range watcher.WatchList() {
					_ = watcher.Remove(path)
				}
				event = fsnotify.Event{Name: paths[0], Op: fsnotify.Create}
			case e, ok := <-watcher.Events:
				if !ok {
					return
				}
				event = e
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				log.Printf("[Config-Watcher] 警告: 文件监听错误: %v", err)
				continue
			}
			if !slices.Contains(paths, filepath.Clean(event.Name)) {
				continue
			}
			if event.Op&(fsnotify.Create|fsnotify.Rename|fsnotify.Remove) != 0 {
				if err := updateWatches(); err != nil {
					log.Printf("[Config-Watcher] 更新监听失败: %v", err)
				}
			} else if !event.Has(fsnotify.Write) {
				continue
			}
			select {
			case cm.reloadCh <- struct{}{}:
			default:
			}
		}
	}()

	cm.backgroundWG.Add(1)
	go func() {
		defer cm.backgroundWG.Done()
		// debounce: 收到第一个信号后启动 timer；后续信号 reset timer，
		// 直至连续 configReloadDebounce 内无新信号才触发实际 loadConfig。
		// 这样可以合并编辑器原子保存、CI 多次写入等多事件场景。
		var timer *time.Timer
		var timerC <-chan time.Time
		for {
			select {
			case <-cm.stopChan:
				if timer != nil {
					timer.Stop()
				}
				return
			case <-cm.reloadCh:
				if timer == nil {
					timer = time.NewTimer(configReloadDebounce)
					timerC = timer.C
				} else {
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(configReloadDebounce)
				}
			case <-timerC:
				timer = nil
				timerC = nil
				if cm.skipReloadIfSelfWritten() {
					continue
				}
				if err := cm.loadConfig(); err != nil {
					log.Printf("[Config-Watcher] 警告: 配置重载失败: %v", err)
				} else {
					log.Printf("[Config-Watcher] 配置已重载")
				}
			}
		}
	}()

	return nil
}

func watchConfigDirs(watcher *fsnotify.Watcher, paths []string) (partial bool, err error) {
	wanted := make(map[string]bool)
	var watchErr error
	for _, path := range paths {
		dir := filepath.Dir(path)
		if wanted[dir] {
			continue
		}
		if err := watcher.Add(dir); err != nil {
			// kqueue 在列目录失败前可能已经注册了目录描述符。
			_ = watcher.Remove(dir)
			watchErr = errors.Join(watchErr, fmt.Errorf("监听目录 %s: %w", dir, err))
			if err := watcher.Add(path); err != nil {
				watchErr = errors.Join(watchErr, fmt.Errorf("监听文件 %s: %w", path, err))
				continue
			}
			wanted[path] = true
		} else {
			wanted[dir] = true
		}
	}
	if len(wanted) == 0 {
		return false, watchErr
	}
	if watchErr != nil {
		log.Printf("[Config-Watcher] 部分路径监听失败，继续使用可用监听: %v", watchErr)
	}
	for _, path := range watcher.WatchList() {
		if !wanted[path] {
			_ = watcher.Remove(path)
		}
	}
	return watchErr != nil, nil
}

// CloseWatcher 关闭配置文件监听并等待后台 goroutine 退出。
// 调用后不能再调用 Close 中的 stopChan close，所以同时标记 stopChan 已关闭。
func (cm *ConfigManager) CloseWatcher() {
	if cm == nil {
		return
	}
	cm.closeOnce.Do(func() {
		if cm.stopChan != nil {
			close(cm.stopChan)
		}
		if cm.watcher != nil {
			_ = cm.watcher.Close()
		}
		cm.backgroundWG.Wait()
	})
}

// Close 关闭 ConfigManager 并释放资源（幂等，可安全多次调用）
func (cm *ConfigManager) Close() error {
	var closeErr error
	cm.closeOnce.Do(func() {
		// 通知所有 goroutine 停止
		if cm.stopChan != nil {
			close(cm.stopChan)
		}

		// 关闭文件监听器
		if cm.watcher != nil {
			closeErr = cm.watcher.Close()
		}

		cm.backgroundWG.Wait()
	})
	return closeErr
}

// deepCopy 创建配置的深拷贝
func (c Config) deepCopy() Config {
	data, err := json.Marshal(c)
	if err != nil {
		return c
	}
	var copy Config
	if err := json.Unmarshal(data, &copy); err != nil {
		return c
	}
	return copy
}

// hasConfigChanged 检测配置是否发生了实质性变化
func (cm *ConfigManager) hasConfigChanged(old, new Config) bool {
	// 清理废弃字段以确保比较准确
	old.CurrentUpstream = 0
	old.CurrentResponsesUpstream = 0
	new.CurrentUpstream = 0
	new.CurrentResponsesUpstream = 0

	oldData, err := json.Marshal(old)
	if err != nil {
		return true
	}
	newData, err := json.Marshal(new)
	if err != nil {
		return true
	}
	return !bytes.Equal(oldData, newData)
}
