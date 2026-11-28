package metrics

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRecentChannelSuccessesCombinesThreeDaysOfHistoryWithLiveRequests(t *testing.T) {
	db, err := NewSQLiteStore(&SQLiteStoreConfig{
		DBPath: filepath.Join(t.TempDir(), "metrics.db"), RetentionDays: 7,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	routing, err := NewRoutingStoreWithRetention(db, 7)
	require.NoError(t, err)
	t.Cleanup(routing.Close)

	now := time.Now().Truncate(time.Second)
	from := now.Add(-72 * time.Hour)
	succeeded := func(id, kind, uid string, receivedAt time.Time) RoutingRequest {
		return RoutingRequest{
			GatewayRequestID: id, APIType: kind, RequestSource: RequestSourceProxy,
			ReceivedAt: receivedAt, Status: RoutingStatusSuccess,
			Attempts: []RoutingAttempt{{ChannelUID: uid, Status: RoutingStatusSuccess}},
		}
	}
	persisted := succeeded("persistent", "responses", "winner", now.Add(-48*time.Hour))
	persisted.Attempts = []RoutingAttempt{
		{ChannelUID: "failed-first", Status: RoutingStatusFailed},
		{ChannelUID: "earlier-success", Status: RoutingStatusSuccess},
		persisted.Attempts[0],
		{ChannelUID: "helper", Status: RoutingStatusSuccess, Auxiliary: true},
	}
	overlap := succeeded("overlap", "responses", "stale-winner", now.Add(-time.Hour))
	failed := succeeded("failed", "responses", "not-final", now.Add(-48*time.Hour))
	failed.Status = RoutingStatusFailed
	probe := succeeded("probe", "responses", "native-probe", now.Add(-48*time.Hour))
	probe.RequestSource = RequestSourceCapabilityTest
	for _, r := range []RoutingRequest{
		persisted, overlap, failed, probe,
		succeeded("left-boundary", "responses", "winner", from),
		succeeded("outside", "responses", "outside", from.Add(-time.Nanosecond)),
		succeeded("right-boundary", "responses", "future", now),
		succeeded("other-kind", "chat", "winner", now.Add(-48*time.Hour)),
	} {
		require.NoError(t, routing.persist(r))
	}
	routing.mu.Lock()
	routing.requests["overlap"] = succeeded("overlap", "responses", "winner", overlap.ReceivedAt)
	routing.requests["unflushed"] = succeeded("unflushed", "responses", "live-only", now.Add(-time.Minute))
	routing.mu.Unlock()

	counts, err := routing.RecentChannelSuccesses(t.Context(), from, now)
	require.NoError(t, err)
	require.Equal(t, map[string]map[string]int{
		"responses": {"winner": 3, "live-only": 1},
		"chat":      {"winner": 1},
	}, counts)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	counts, err = routing.RecentChannelSuccesses(cancelled, from, now)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, map[string]map[string]int{"responses": {"winner": 1, "live-only": 1}}, counts)
}
