package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type orchestrationAPI struct {
	protocol  string
	reorder   func(*ConfigManager, []int, ...[]string) error
	status    func(*ConfigManager, int, string, ...string) error
	promotion func(*ConfigManager, int, time.Duration, ...string) error
	leader    func(*ConfigManager) (int, bool)
}

var orchestrationAPIs = []orchestrationAPI{
	{"Messages", (*ConfigManager).ReorderUpstreams, (*ConfigManager).SetChannelStatus, (*ConfigManager).SetChannelPromotion, (*ConfigManager).GetPromotedChannel},
	{"Chat", (*ConfigManager).ReorderChatUpstreams, (*ConfigManager).SetChatChannelStatus, (*ConfigManager).SetChatChannelPromotion, (*ConfigManager).GetPromotedChatChannel},
	{"Responses", (*ConfigManager).ReorderResponsesUpstreams, (*ConfigManager).SetResponsesChannelStatus, (*ConfigManager).SetResponsesChannelPromotion, (*ConfigManager).GetPromotedResponsesChannel},
	{"Gemini", (*ConfigManager).ReorderGeminiUpstreams, (*ConfigManager).SetGeminiChannelStatus, (*ConfigManager).SetGeminiChannelPromotion, (*ConfigManager).GetPromotedGeminiChannel},
	{"Images", (*ConfigManager).ReorderImagesUpstreams, (*ConfigManager).SetImagesChannelStatus, (*ConfigManager).SetImagesChannelPromotion, (*ConfigManager).GetPromotedImagesChannel},
	{"Vectors", (*ConfigManager).ReorderVectorsUpstreams, (*ConfigManager).SetVectorsChannelStatus, (*ConfigManager).SetVectorsChannelPromotion, (*ConfigManager).GetPromotedVectorsChannel},
}

func orchestrationConfig() Config {
	future, expired := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	list := func(kind string) []UpstreamConfig {
		return []UpstreamConfig{
			{Name: kind + "-first", ChannelUID: kind + "-first", Status: "active", Priority: 7, PromotionUntil: &future},
			{Name: kind + "-second", Status: "active", Priority: 11}, // 旧配置缺 UID，保存时才补齐
			{Name: kind + "-third", ChannelUID: kind + "-third", Status: "active", Priority: 13, PromotionUntil: &expired},
		}
	}
	return Config{Upstream: list("messages"), ChatUpstream: list("chat"), ResponsesUpstream: list("responses"),
		GeminiUpstream: list("gemini"), ImagesUpstream: list("images"), VectorsUpstream: list("vectors"),
		CurrentUpstream: 1, CurrentResponsesUpstream: 2}
}

func captureOrchestrationLogs(run func() error) (error, []string) {
	var buf bytes.Buffer
	writer := log.Writer()
	log.SetOutput(&buf)
	err := func() error {
		defer log.SetOutput(writer)
		return run()
	}()
	var logs []string
	for _, line := range strings.Split(buf.String(), "\n") {
		for _, tag := range []string{"[Config-Reorder]", "[Config-Status]", "[Config-Promotion]"} {
			if pos := strings.Index(line, tag); pos >= 0 {
				logs = append(logs, line[pos:])
			}
		}
	}
	return err, logs
}

func TestChannelOrchestrationSaveAndRetry(t *testing.T) {
	for _, api := range orchestrationAPIs {
		kind := strings.ToLower(api.protocol)
		for _, op := range []string{"partial_order", "suspend", "disable", "promote", "clear", "clear_other"} {
			for _, fault := range []string{"write", "marshal"} {
				t.Run(kind+"/"+op+"/"+fault, func(t *testing.T) {
					path := filepath.Join(t.TempDir(), "config.json")
					cm := &ConfigManager{config: orchestrationConfig(), configFile: path, selfWriteSum: "original"}
					original, err := json.Marshal(cm.config)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, original, 0600); err != nil {
						t.Fatal(err)
					}
					if fault == "write" {
						cm.configFile = filepath.Join(path, "child") // 普通文件不能作为父目录
					} else {
						invalid := math.Inf(1)
						cm.config.CircuitBreaker = &CircuitBreakerConfig{FailureThreshold: &invalid}
					}

					run := func() error {
						switch op {
						case "partial_order":
							return api.reorder(cm, []int{2, 0})
						case "suspend":
							return api.status(cm, 0, "SuSpEnDeD")
						case "disable":
							return api.status(cm, 0, "DISABLED")
						case "promote":
							return api.promotion(cm, 1, time.Minute)
						case "clear":
							return api.promotion(cm, 0, 0)
						default:
							return api.promotion(cm, 2, -time.Second)
						}
					}
					before := cm.GetConfig()
					err, logs := captureOrchestrationLogs(run)
					var pathErr *os.PathError
					var marshalErr *json.UnsupportedValueError
					if fault == "write" && !errors.As(err, &pathErr) || fault == "marshal" && !errors.As(err, &marshalErr) {
						t.Fatalf("unexpected %s error: %v", fault, err)
					}
					if !reflect.DeepEqual(before, cm.GetConfig()) || cm.selfWriteSum != "original" {
						t.Error("failed save published candidate fields, legacy UIDs or write digest")
					}
					if i, ok := api.leader(cm); !ok || i != 0 {
						t.Errorf("failed save changed promotion leader: %d %v", i, ok)
					}
					if len(logs) != 0 {
						t.Errorf("failed operation emitted success logs: %q", logs)
					}
					if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
						t.Fatalf("original file changed: %v", err)
					}

					cm.configFile, cm.config.CircuitBreaker = path, nil
					start := time.Now()
					err, logs = captureOrchestrationLogs(run)
					end := time.Now()
					if err != nil {
						t.Fatalf("retry: %v", err)
					}
					got := cm.GetConfig()
					before.CircuitBreaker = nil
					before.CurrentUpstream, before.CurrentResponsesUpstream = 0, 0
					// 成功保存允许为各协议补齐缺失的 UID；已有 UID、物理索引和无关字段必须保持。
					seen := make(map[string]bool)
					for _, pool := range orchestrationAPIs {
						p := strings.ToLower(pool.protocol)
						for i, ch := range UpstreamsForProtocol(got, p) {
							if ch.ChannelUID == "" || seen[ch.ChannelUID] {
								t.Fatalf("invalid UID in %s[%d]", p, i)
							}
							seen[ch.ChannelUID] = true
							wantCh := &UpstreamsForProtocol(before, p)[i]
							if wantCh.ChannelUID == "" {
								wantCh.ChannelUID = ch.ChannelUID
							}
						}
					}
					wantChannels := UpstreamsForProtocol(before, kind)
					wantLeader, wantLogs := 0, 1
					switch op {
					case "partial_order":
						wantChannels[2].Priority, wantChannels[0].Priority = 1, 2
					case "suspend":
						wantChannels[0].Status, wantChannels[0].PromotionUntil = "suspended", nil
						wantChannels[0].ManuallySuspended = true
						wantLeader, wantLogs = -1, 2
					case "disable":
						wantChannels[0].Status, wantLeader = "disabled", -1
					case "promote":
						deadline := UpstreamsForProtocol(got, kind)[1].PromotionUntil
						if deadline == nil || deadline.Before(start.Add(time.Minute)) || deadline.After(end.Add(time.Minute)) {
							t.Fatalf("wrong promotion deadline: %v", deadline)
						}
						wantChannels[0].PromotionUntil, wantChannels[1].PromotionUntil, wantChannels[2].PromotionUntil = nil, deadline, nil
						wantLeader = 1
					case "clear":
						wantChannels[0].PromotionUntil, wantLeader = nil, -1
					case "clear_other":
						wantChannels[2].PromotionUntil = nil
					}
					if !reflect.DeepEqual(before, got) {
						t.Errorf("retry changed unexpected fields or failed to publish %s", op)
					}
					if i, ok := api.leader(cm); i != wantLeader || ok != (wantLeader >= 0) {
						t.Errorf("leader = %d %v, want %d", i, ok, wantLeader)
					}
					if len(logs) != wantLogs {
						t.Errorf("retry logs = %q, want %d", logs, wantLogs)
					}
					disk, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					wantDisk, err := json.MarshalIndent(got, "", "  ")
					if err != nil {
						t.Fatal(err)
					}
					sum := sha256.Sum256(disk)
					if !bytes.Equal(disk, wantDisk) || cm.selfWriteSum != string(sum[:]) {
						t.Error("disk, published config and write digest differ")
					}
				})
			}
		}
	}
}

func TestChannelOrchestrationValidation(t *testing.T) {
	for _, api := range orchestrationAPIs {
		t.Run(api.protocol, func(t *testing.T) {
			cm := &ConfigManager{config: orchestrationConfig(), configFile: filepath.Join(t.TempDir(), "unwritten.json")}
			before := cm.GetConfig()
			promotionIndexError := "无效的上游索引: 3"
			if api.protocol != "Messages" {
				promotionIndexError = fmt.Sprintf("无效的 %s 上游索引: 3", api.protocol)
			}
			cases := []struct {
				run  func() error
				want string
			}{
				{func() error { return api.reorder(cm, nil) }, "排序数组不能为空"},
				{func() error { return api.reorder(cm, []int{1, 1}) }, "重复的渠道索引: 1"},
				{func() error { return api.reorder(cm, []int{0, -1}) }, "无效的渠道索引: -1"},
				{func() error { return api.status(cm, 3, "bad") }, "无效的上游索引: 3"},
				{func() error { return api.status(cm, 0, " ACTIVE ") }, "无效的状态:  active  (允许值: active, suspended, disabled)"},
				{func() error { return api.promotion(cm, 3, time.Minute) }, promotionIndexError},
			}
			for _, tc := range cases {
				err, logs := captureOrchestrationLogs(tc.run)
				if err == nil || err.Error() != tc.want || len(logs) != 0 {
					t.Errorf("got %v, logs %v; want %q", err, logs, tc.want)
				}
			}
			if !reflect.DeepEqual(before, cm.GetConfig()) {
				t.Error("invalid operation changed config")
			}
			if _, err := os.Stat(cm.configFile); !os.IsNotExist(err) {
				t.Fatalf("invalid operation wrote config: %v", err)
			}
		})
	}
}

// TestChannelPromotionDoesNotRestoreKeys 固定促销只写促销期：人工暂停的渠道与被拉黑、人工暂停的 Key
// 都不因设置促销而改变，恢复口径只由渠道级 Resume（ResumeChannelKeys）负责。
func TestChannelPromotionDoesNotRestoreKeys(t *testing.T) {
	paused := false
	for _, api := range orchestrationAPIs {
		t.Run(api.protocol, func(t *testing.T) {
			channel := UpstreamConfig{
				Name: "paused", ChannelUID: "paused-uid", Status: "suspended",
				APIKeys:       []string{"live"},
				APIKeyConfigs: []APIKeyConfig{{Key: "live", Enabled: &paused}},
				DisabledAPIKeys: []DisabledKeyInfo{
					{Key: "balance", Reason: "insufficient_balance"},
					{Key: "auth", Reason: "authentication_error"},
				},
			}
			cm := newChannelUpdateManager(t, strings.ToLower(api.protocol), channel)
			if err := api.promotion(cm, 0, time.Minute, "paused-uid"); err != nil {
				t.Fatalf("设置促销失败: %v", err)
			}
			got := channelForUpdateKind(cm.GetConfig(), strings.ToLower(api.protocol))
			if got.PromotionUntil == nil {
				t.Fatal("促销期未写入")
			}
			got.PromotionUntil = nil
			if !reflect.DeepEqual(got.Status, channel.Status) || !reflect.DeepEqual(got.APIKeys, channel.APIKeys) ||
				!reflect.DeepEqual(got.APIKeyConfigs, channel.APIKeyConfigs) || !reflect.DeepEqual(got.DisabledAPIKeys, channel.DisabledAPIKeys) {
				t.Errorf("促销改变了渠道状态或 Key: %+v", got)
			}
		})
	}
}
