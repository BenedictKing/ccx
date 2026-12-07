package siteaccess

import (
	"fmt"
	"time"
)

const evidenceWriteWindow = 10 * time.Minute

type evidenceWriteKey struct {
	accountUID string
	protocol   string
	group      string
}

type evidenceWriteState struct {
	level      string
	diagnostic string
	writtenAt  time.Time
}

// patchEvidence 在账号锁内合并重复证据写入；只有成功写盘后才更新节流摘要。
func (s *AccountStore) patchEvidence(uid, protocol, group string, mutate func(*ChannelEvidence)) error {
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
		evidence := accounts[i].evidenceFor(protocol, group)
		mutate(evidence)
		key := evidenceWriteKey{accountUID: uid, protocol: protocol, group: group}
		now := s.nowTime()
		if previous, exists := s.evidenceWrites[key]; exists && previous.level == evidence.Level && previous.diagnostic == evidence.LastDiagnostic {
			elapsed := now.Sub(previous.writtenAt)
			if elapsed >= 0 && elapsed < evidenceWriteWindow {
				return nil
			}
		}
		accounts[i].UpdatedAt = now
		if err := s.saveLocked(accounts); err != nil {
			return err
		}
		if s.evidenceWrites == nil {
			s.evidenceWrites = make(map[evidenceWriteKey]evidenceWriteState)
		}
		s.evidenceWrites[key] = evidenceWriteState{level: evidence.Level, diagnostic: evidence.LastDiagnostic, writtenAt: now}
		return nil
	}
	return fmt.Errorf("账号不存在: %s", uid)
}

func (s *AccountStore) invalidateEvidenceWritesLocked(uid string) {
	for key := range s.evidenceWrites {
		if key.accountUID == uid {
			delete(s.evidenceWrites, key)
		}
	}
}
