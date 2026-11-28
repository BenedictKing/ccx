package responses

import (
	"context"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// WebSocketConnectionTracker closes upgraded connections and waits for their handlers before stores close.
type WebSocketConnectionTracker struct {
	mu          sync.Mutex
	connections map[*websocket.Conn]struct{}
	closing     bool
	changed     chan struct{}
}

// NewWebSocketConnectionTracker creates the gateway-owned upgraded-connection registry.
func NewWebSocketConnectionTracker() *WebSocketConnectionTracker {
	return &WebSocketConnectionTracker{
		connections: make(map[*websocket.Conn]struct{}),
		changed:     make(chan struct{}),
	}
}

// Register tracks a hijacked connection until its handler returns.
func (t *WebSocketConnectionTracker) Register(conn *websocket.Conn) bool {
	t.mu.Lock()
	if t.closing {
		t.mu.Unlock()
		closeWebSocketForShutdown(conn, time.Now().Add(100*time.Millisecond))
		return false
	}
	t.connections[conn] = struct{}{}
	t.mu.Unlock()
	return true
}

// Unregister removes a connection after the handler closes it.
func (t *WebSocketConnectionTracker) Unregister(conn *websocket.Conn) {
	t.mu.Lock()
	if _, ok := t.connections[conn]; ok {
		delete(t.connections, conn)
		close(t.changed)
		t.changed = make(chan struct{})
	}
	t.mu.Unlock()
}

// Shutdown sends 1001, closes upgraded connections and waits until their handlers return.
func (t *WebSocketConnectionTracker) Shutdown(ctx context.Context) error {
	t.mu.Lock()
	t.closing = true
	connections := t.snapshotLocked()
	t.mu.Unlock()
	for _, conn := range connections {
		if err := ctx.Err(); err != nil {
			for _, remaining := range connections {
				_ = remaining.Close()
			}
			return err
		}
		deadline := time.Now().Add(100 * time.Millisecond)
		if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
			deadline = ctxDeadline
		}
		closeWebSocketForShutdown(conn, deadline)
	}

	for {
		t.mu.Lock()
		if len(t.connections) == 0 {
			t.mu.Unlock()
			return nil
		}
		changed := t.changed
		t.mu.Unlock()

		select {
		case <-changed:
		case <-ctx.Done():
			t.mu.Lock()
			remaining := t.snapshotLocked()
			t.mu.Unlock()
			for _, conn := range remaining {
				_ = conn.Close()
			}
			return ctx.Err()
		}
	}
}

func (t *WebSocketConnectionTracker) snapshotLocked() []*websocket.Conn {
	connections := make([]*websocket.Conn, 0, len(t.connections))
	for conn := range t.connections {
		connections = append(connections, conn)
	}
	return connections
}

func closeWebSocketForShutdown(conn *websocket.Conn, deadline time.Time) {
	_ = conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down"),
		deadline)
	_ = conn.Close()
}
