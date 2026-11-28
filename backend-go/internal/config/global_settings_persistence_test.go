package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
)

// 通过公开写入口提交相同更新，分别触发编码错误、文件写入错误和成功重试。
func TestGlobalSettingsSaveAndRetry(t *testing.T) {
	for _, setting := range []string{"fuzzy", "breaker", "fallback"} {
		for _, failure := range []string{"marshal", "write"} {
			t.Run(setting+"/"+failure, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkGlobalSettingsRetry(t, setting, failure) })
			})
		}
	}
}

func checkGlobalSettingsRetry(t *testing.T, setting, failure string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.json")
	cm := &ConfigManager{configFile: file, backupDir: t.TempDir(), selfWriteSum: "previous"}
	old := ModelFallbackPolicy{Agent: "agent", Protocol: "chat", RequestModel: "old", Models: []string{"old-model"}, MaxAttempts: 1, MaxWaitSeconds: 1}
	other := old
	other.Agent, other.RequestModel = "other", "keep"
	otherProtocol := old
	otherProtocol.Protocol = "messages"
	cm.config = Config{
		ChatUpstream:          []UpstreamConfig{{Name: "legacy"}},
		ModelFallbackPolicies: map[string]ModelFallbackPolicy{"chat:old": old, "chat:keep": other, "messages:old": otherProtocol},
	}
	previousWindow, retainedTimeout := 30, 9000
	if failure == "marshal" {
		cm.config.CircuitBreaker = &CircuitBreakerConfig{WindowSize: &previousWindow, ResponseHeaderTimeoutMs: &retainedTimeout}
	}
	before := cm.GetConfig()
	original, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, original, 0600); err != nil {
		t.Fatal(err)
	}

	// 尚在使用的旧快照也不能被策略替换或保存时的 UID 迁移改写。
	previous := cm.config
	window, threshold, first, request := 101, -0.5, 1, MaxRequestTimeoutMs+1
	updated := ModelFallbackPolicy{Protocol: "chat", RequestModel: "new", Models: []string{"first", "second"}, MaxAttempts: 2, MaxWaitSeconds: 10}
	apply := func() error {
		switch setting {
		case "fuzzy":
			return cm.SetFuzzyModeEnabled(true)
		case "breaker":
			return cm.SetCircuitBreakerConfig(CircuitBreakerConfig{WindowSize: &window, FailureThreshold: &threshold, StreamFirstContentTimeoutMs: &first, RequestTimeoutMs: &request})
		default:
			return cm.ReplaceAgentModelFallbackPolicies("agent", "chat", []ModelFallbackPolicy{updated})
		}
	}

	var callbacks []Config
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	cm.RegisterOnConfigChange(func(snapshot Config) {
		started <- struct{}{}
		<-release // 写入口必须能先返回。
		if !reflect.DeepEqual(snapshot, cm.GetConfig()) {
			t.Error("callback cannot read back the published snapshot")
		}
		callbacks = append(callbacks, snapshot)
	})
	if failure == "marshal" {
		invalid := math.NaN()
		cm.config.ChatUpstream[0].GroupMultiplier = &invalid
	} else {
		cm.configFile = t.TempDir()
	}
	err = apply()
	if failure == "marshal" {
		var invalid *json.UnsupportedValueError
		if !errors.As(err, &invalid) {
			t.Fatalf("expected JSON error, got %v", err)
		}
		cm.config.ChatUpstream[0].GroupMultiplier = nil
	} else {
		var pathErr *os.PathError
		if !errors.As(err, &pathErr) {
			t.Fatalf("expected filesystem error, got %v", err)
		}
		cm.configFile = file
	}
	if !reflect.DeepEqual(cm.GetConfig(), before) || cm.selfWriteSum != "previous" {
		t.Error("failed save changed published settings, UID or digest")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != string(original) {
		t.Fatal("previous file changed after failure")
	}
	synctest.Wait()
	if len(started) != 0 {
		close(release)
		t.Fatal("callback fired on failure")
	}

	if err := apply(); err != nil {
		t.Fatal(err)
	}
	close(release)
	synctest.Wait()
	current := cm.GetConfig()
	if current.ChatUpstream[0].ChannelUID == "" || previous.ChatUpstream[0].ChannelUID != "" {
		t.Error("UID migration did not isolate old channels")
	}
	if !reflect.DeepEqual(previous.ModelFallbackPolicies, before.ModelFallbackPolicies) || !reflect.DeepEqual(previous.CircuitBreaker, before.CircuitBreaker) {
		t.Error("old snapshot changed")
	}
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var persisted Config
	if err := json.Unmarshal(body, &persisted); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	if !reflect.DeepEqual(persisted, current) || cm.selfWriteSum != string(sum[:]) {
		t.Fatal("published settings or digest differ from file")
	}
	if setting == "fallback" {
		if len(callbacks) != 0 {
			t.Fatal("policy replacement fired config callback")
		}
		updated.Models[0] = "caller-mutated"
		p := cm.ResolveModelFallbackPolicy("chat", "new")
		if p == nil || p.Agent != "agent" || !reflect.DeepEqual(p.Models, []string{"first", "second"}) ||
			cm.ResolveModelFallbackPolicy("chat", "old") != nil || !reflect.DeepEqual(current.ModelFallbackPolicies["chat:keep"], other) ||
			!reflect.DeepEqual(current.ModelFallbackPolicies["messages:old"], otherProtocol) {
			t.Fatal("policy replacement scope or model copy changed")
		}
		return
	}
	if len(callbacks) != 1 {
		t.Fatalf("got %d callbacks, want one", len(callbacks))
	}
	callbacks[0].ChatUpstream[0].Name = "changed by callback"
	if cm.GetConfig().ChatUpstream[0].Name != "legacy" {
		t.Fatal("callback snapshot aliases live config")
	}
	switch setting {
	case "fuzzy":
		if !cm.GetFuzzyModeEnabled() {
			t.Error("fuzzy retry did not take effect")
		}
	case "breaker":
		window = 12 // 修改调用者的指针不能影响已提交值。
		cb := cm.GetCircuitBreakerConfig()
		if cb.WindowSize == nil || *cb.WindowSize != 100 || cb.FailureThreshold == nil || *cb.FailureThreshold != 0.01 ||
			cb.RequestTimeoutMs == nil || *cb.RequestTimeoutMs != MaxRequestTimeoutMs || cb.StreamFirstContentTimeoutMs == nil || *cb.StreamFirstContentTimeoutMs != 5000 {
			t.Error("breaker clamps or copied values changed")
		}
		if cb.ConsecutiveFailuresThreshold != nil || (failure == "write" && cb.ResponseHeaderTimeoutMs != nil) ||
			(failure == "marshal" && (cb.ResponseHeaderTimeoutMs == nil || *cb.ResponseHeaderTimeoutMs != retainedTimeout)) {
			t.Error("omitted fields changed")
		}
	}
}
