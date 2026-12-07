package configservice

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// 备份状态：有无可还原备份与备份时间随状态接口返回，供前端展示并控制“还原”是否可用。
func TestGetStatusReportsBackupState(t *testing.T) {
	statePaths := map[string]func(*Service) string{
		PlatformClaude:   (*Service).claudeStatePath,
		PlatformCodex:    (*Service).codexStatePath,
		PlatformOpenCode: (*Service).openCodeStatePath,
	}
	backupAt := time.Date(2026, 12, 7, 9, 30, 0, 0, time.UTC)

	for platform, statePath := range statePaths {
		t.Run(platform, func(t *testing.T) {
			svc := newTestService(t)
			status, err := svc.GetStatus(platform, 3688)
			if err != nil {
				t.Fatalf("GetStatus failed: %v", err)
			}
			encoded, err := json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			if status.HasState || status.BackupAt != "" {
				t.Errorf("without a backup: hasState=%v backupAt=%q, want false and empty", status.HasState, status.BackupAt)
			}
			if strings.Contains(string(encoded), `"backupAt":`) {
				t.Errorf("without a backup backupAt should be omitted: %s", encoded)
			}

			path := statePath(svc)
			if err := os.WriteFile(path, []byte(`{"version":1}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, backupAt, backupAt); err != nil {
				t.Fatal(err)
			}
			status, err = svc.GetStatus(platform, 3688)
			if err != nil {
				t.Fatalf("GetStatus failed: %v", err)
			}
			gotBackupAt, err := time.Parse(time.RFC3339, status.BackupAt)
			if err != nil || !status.HasState || !gotBackupAt.Equal(backupAt) {
				t.Errorf("with a backup: hasState=%v backupAt=%q, want true and %v", status.HasState, status.BackupAt, backupAt)
			}
			encoded, err = json.Marshal(status)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(encoded), `"backupAt":"`) || !strings.Contains(string(encoded), `"hasState":true`) {
				t.Errorf("status JSON should expose hasState and backupAt: %s", encoded)
			}
		})
	}
}
