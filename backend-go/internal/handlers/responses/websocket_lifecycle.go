package responses

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// WebSocketConnectionTracker closes upgraded connections and waits for their handlers before stores close.
type WebSocketConnectionTracker struct {
	mu          sync.Mutex
	connections map[*websocket.Conn]context.CancelFunc
	shutdown    context.Context
	changed     chan struct{}
}

// NewWebSocketConnectionTracker creates the gateway-owned upgraded-connection registry.
func NewWebSocketConnectionTracker() *WebSocketConnectionTracker {
	return &WebSocketConnectionTracker{
		connections: make(map[*websocket.Conn]context.CancelFunc),
		changed:     make(chan struct{}),
	}
}

// Register tracks a hijacked connection until its handler returns.
func (t *WebSocketConnectionTracker) Register(conn *websocket.Conn, cancel context.CancelFunc) bool {
	t.mu.Lock()
	if shutdown := t.shutdown; shutdown != nil {
		t.mu.Unlock()
		closeWebSocketForShutdown(shutdown, conn, cancel)
		return false
	}
	t.connections[conn] = cancel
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
	t.shutdown = ctx
	connections := maps.Clone(t.connections)
	t.mu.Unlock()
	for conn, cancel := range connections {
		closeWebSocketForShutdown(ctx, conn, cancel)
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
			return ctx.Err()
		}
	}
}

func closeWebSocketForShutdown(ctx context.Context, conn *websocket.Conn, cancel context.CancelFunc) {
	if ctx.Err() == nil {
		deadline := time.Now().Add(100 * time.Millisecond)
		if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
			deadline = limit
		}
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseGoingAway, "server shutting down"), deadline)
	}
	cancel()
	_ = conn.Close()
}
