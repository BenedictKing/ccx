package types

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUsageCacheCreationSplitReadsAnthropicNestedFormat(t *testing.T) {
	body := `{"input_tokens":2,"cache_creation_input_tokens":256664,
		"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":256664},"output_tokens":165}`
	var usage Usage
	if err := json.Unmarshal([]byte(body), &usage); err != nil {
		t.Fatal(err)
	}
	if fiveMinute, oneHour := usage.CacheCreationSplit(); fiveMinute != 0 || oneHour != 256664 {
		t.Fatalf("split = (%d, %d), want (0, 256664)", fiveMinute, oneHour)
	}
	if ttl := usage.EffectiveCacheTTL(); ttl != "1h" {
		t.Fatalf("ttl = %q, want 1h", ttl)
	}

	// 只解析不改写：重新序列化保留官方嵌套对象，不额外生成平铺字段。
	out, err := json.Marshal(usage)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":256664}`) {
		t.Fatalf("nested cache_creation lost: %s", out)
	}
	if strings.Contains(string(out), "cache_creation_1h_input_tokens") {
		t.Fatalf("flat field must not be synthesized: %s", out)
	}
}

func TestUsageCacheCreationSplitPrefersFlatFields(t *testing.T) {
	usage := &Usage{
		CacheCreation5mInputTokens: 7, CacheCreation1hInputTokens: 3,
		CacheCreation: &CacheCreationBreakdown{Ephemeral5mInputTokens: 100, Ephemeral1hInputTokens: 200},
	}
	if fiveMinute, oneHour := usage.CacheCreationSplit(); fiveMinute != 7 || oneHour != 3 {
		t.Fatalf("split = (%d, %d), want (7, 3)", fiveMinute, oneHour)
	}
	if ttl := usage.EffectiveCacheTTL(); ttl != "mixed" {
		t.Fatalf("ttl = %q, want mixed", ttl)
	}
	var nilUsage *Usage
	if fiveMinute, oneHour := nilUsage.CacheCreationSplit(); fiveMinute != 0 || oneHour != 0 || nilUsage.EffectiveCacheTTL() != "" {
		t.Fatal("nil usage should report no split")
	}
}
