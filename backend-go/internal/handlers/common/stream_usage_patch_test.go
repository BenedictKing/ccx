package common

import (
	"encoding/json"
	"testing"
)

func TestExtractUsageFromMapCacheCreationTTL(t *testing.T) {
	tests := []struct {
		name              string
		usage             string
		wantTotal, want5m int
		want1h            int
		wantTTL           string
	}{
		{
			name:      "anthropic nested format",
			usage:     `{"input_tokens":2,"cache_creation_input_tokens":256664,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":256664}}`,
			wantTotal: 256664, want1h: 256664, wantTTL: "1h",
		},
		{
			name:      "nested without total falls back to sum",
			usage:     `{"input_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":20}}`,
			wantTotal: 30, want5m: 10, want1h: 20, wantTTL: "mixed",
		},
		{
			name:      "flat fields win over nested",
			usage:     `{"cache_creation_input_tokens":10,"cache_creation_5m_input_tokens":10,"cache_creation":{"ephemeral_1h_input_tokens":10}}`,
			wantTotal: 10, want5m: 10, wantTTL: "5m",
		},
		{
			name:      "no breakdown",
			usage:     `{"cache_creation_input_tokens":10}`,
			wantTotal: 10,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var usage map[string]interface{}
			if err := json.Unmarshal([]byte(tt.usage), &usage); err != nil {
				t.Fatal(err)
			}
			got := extractUsageFromMap(usage)
			if got.CacheCreationInputTokens != tt.wantTotal || got.CacheCreation5mInputTokens != tt.want5m ||
				got.CacheCreation1hInputTokens != tt.want1h || got.CacheTTL != tt.wantTTL {
				t.Fatalf("got total=%d 5m=%d 1h=%d ttl=%q", got.CacheCreationInputTokens,
					got.CacheCreation5mInputTokens, got.CacheCreation1hInputTokens, got.CacheTTL)
			}
		})
	}
}

// 官方流式格式：分档只出现在 message_start，message_delta 的 usage 不再携带分档时应保留已收集的值。
func TestCheckEventUsageStatusCollectsNestedCacheCreationFromMessageStart(t *testing.T) {
	var collected CollectedUsageData
	for _, event := range []string{
		`event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":2,"cache_creation_input_tokens":256664,"cache_read_input_tokens":26034,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":256664},"output_tokens":1}}}`,
		`event: message_delta
data: {"type":"message_delta","usage":{"output_tokens":165}}`,
	} {
		if hasUsage, _, _, data := CheckEventUsageStatus(event, false); hasUsage {
			updateCollectedUsage(&collected, data)
		}
	}
	if collected.CacheCreationInputTokens != 256664 || collected.CacheCreation1hInputTokens != 256664 || collected.CacheTTL != "1h" {
		t.Fatalf("collected = %+v", collected)
	}
}
