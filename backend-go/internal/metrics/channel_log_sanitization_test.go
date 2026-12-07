package metrics

import (
	"strings"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/utils"
)

func TestChannelLogStoreRedactsCredentialsOnRecordAndUpdate(t *testing.T) {
	const (
		skKey     = "sk-abcdefghijklmnopqrstuvwxyz123456"
		bearerKey = "sk-bearersecretabcdefghijklmnopqrstuvwxyz987"
		headerKey = "sk-headersecretabcdefghijklmnopqrstuvwxyz654"
		queryKey  = "sk-querysecretabcdefghijklmnopqrstuvwxyz321"
	)
	payload := `upstream rejected sk-abcdefghijklmnopqrstuvwxyz123456; Authorization: Bearer sk-bearersecretabcdefghijklmnopqrstuvwxyz987; ` +
		`"x-api-key":"sk-headersecretabcdefghijklmnopqrstuvwxyz654"; x-goog-api-key=sk-headersecretabcdefghijklmnopqrstuvwxyz654; ` +
		`api_key=key-value-123456789; access_token=access-value-123456789; key=sk-querysecretabcdefghijklmnopqrstuvwxyz321`
	for _, tc := range []struct {
		name   string
		record func(*ChannelLogStore, *ChannelLog)
		read   func(*ChannelLogStore) []*ChannelLog
	}{
		{"record", func(s *ChannelLogStore, log *ChannelLog) { s.Record("metrics-key", log) }, func(s *ChannelLogStore) []*ChannelLog { return s.Get("metrics-key") }},
		{"update", func(s *ChannelLogStore, log *ChannelLog) {
			log.ErrorInfo = ""
			s.Record("metrics-key", log)
			s.Update("metrics-key", log.RequestID, func(current *ChannelLog) {
				current.ErrorInfo = payload
				current.Status = StatusFailed
			})
		}, func(s *ChannelLogStore) []*ChannelLog { return s.Get("metrics-key") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewChannelLogStore()
			log := &ChannelLog{RequestID: "request", Status: StatusPending, Timestamp: time.Now(), ErrorInfo: payload}
			tc.record(store, log)
			logs := tc.read(store)
			if len(logs) != 1 {
				t.Fatalf("logs = %d, want 1", len(logs))
			}
			got := logs[0].ErrorInfo
			for _, secret := range []string{skKey, bearerKey, headerKey, queryKey, "key-value-123456789", "access-value-123456789"} {
				if strings.Contains(got, secret) {
					t.Fatalf("保存结果仍含完整凭证 %q: %s", secret, got)
				}
			}
			for _, masked := range []string{utils.MaskAPIKey(skKey), "Bearer " + utils.MaskAPIKey(bearerKey), utils.MaskAPIKey(queryKey)} {
				if !strings.Contains(got, masked) {
					t.Fatalf("保存结果缺少脱敏值 %q: %s", masked, got)
				}
			}
			if !strings.Contains(got, "upstream rejected") {
				t.Fatalf("脱敏不应清除普通诊断: %s", got)
			}
		})
	}
}

func TestChannelLogStoreLimitsSanitizedErrorInfo(t *testing.T) {
	store := NewChannelLogStore()
	long := strings.Repeat("错", 5000) + " Bearer sk-bearersecretabcdefghijklmnopqrstuvwxyz987"
	store.Record("metrics-key", &ChannelLog{RequestID: "request", ErrorInfo: long})
	logs := store.Get("metrics-key")
	if len(logs) != 1 || len([]rune(logs[0].ErrorInfo)) > 4100 {
		t.Fatalf("错误体未限制长度: count=%d length=%d", len(logs), len(logs[0].ErrorInfo))
	}
	if strings.Contains(logs[0].ErrorInfo, "sk-bearersecretabcdefghijklmnopqrstuvwxyz987") {
		t.Fatalf("截断前未先脱敏: %s", logs[0].ErrorInfo)
	}
}
