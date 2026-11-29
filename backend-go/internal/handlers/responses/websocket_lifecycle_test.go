package responses

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gorilla/websocket"
)

func dialLifecycleClient(t *testing.T, serverURL string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(serverURL, "http")+"/v1/responses",
		http.Header{"X-Api-Key": {"secret-key"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestWebSocketShutdownCancelsInFlightUpstream(t *testing.T) {
	for _, tc := range []struct {
		name, serviceType         string
		proxy, expired, connected bool
	}{
		{name: "native upgrade waiting for headers", serviceType: "responses"},
		{name: "HTTP drain already expired", serviceType: "responses", expired: true},
		{name: "established native connection", serviceType: "responses", connected: true},
		{name: "proxy CONNECT waiting for headers", serviceType: "responses", proxy: true},
		{name: "HTTP bridge waiting for headers", serviceType: "openai"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered, exited, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.connected {
					conn, err := responsesWebSocketUpgrader.Upgrade(w, r, nil)
					if err != nil {
						t.Error(err)
						return
					}
					defer conn.Close()
					_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
					if _, _, err := conn.ReadMessage(); err != nil {
						t.Error(err)
						return
					}
					close(entered)
					_, _, _ = conn.ReadMessage()
					close(exited)
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				close(entered)
				defer close(exited)
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			defer upstream.Close()
			defer close(release)
			channel := config.UpstreamConfig{Name: "local", Status: "active", BaseURL: upstream.URL, APIKeys: []string{"test"}, ServiceType: tc.serviceType}
			if tc.proxy {
				channel.BaseURL = "http://upstream.invalid"
				channel.ProxyURL = upstream.URL
			}
			tracker := NewWebSocketConnectionTracker()
			server := httptest.NewServer(newTrackedResponsesWebSocketTestRouter(t, channel, tracker))
			defer server.Close()
			conn := dialLifecycleClient(t, server.URL)
			if err := conn.WriteJSON(map[string]string{"type": "response.create", "model": "gpt-5", "input": "hello"}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("request did not reach upstream")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			drain := ctx
			if tc.expired {
				var cancelExpired context.CancelFunc
				drain, cancelExpired = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancelExpired()
			}
			if err := tracker.Shutdown(drain); err != nil && !(tc.expired && errors.Is(err, context.DeadlineExceeded)) {
				t.Fatalf("handler did not drain: %v", err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			if _, _, err := conn.ReadMessage(); err == nil || (!tc.expired && !websocket.IsCloseError(err, websocket.CloseGoingAway)) {
				t.Fatalf("unexpected downstream close: %v", err)
			}
			select {
			case <-exited:
			case <-ctx.Done():
				t.Fatal("upstream still waiting after shutdown")
			}
			if err := tracker.Shutdown(ctx); err != nil {
				t.Fatalf("handler still registered: %v", err)
			}
		})
	}
}

func TestWebSocketShutdownRegistrationRaceAndDeadline(t *testing.T) {
	tracker := NewWebSocketConnectionTracker()
	registered := make(chan bool, 2)
	canceled := make(chan struct{}, 2)
	release, finished := make(chan struct{}), make(chan struct{}, 2)
	releaseHandlers := sync.OnceFunc(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := responsesWebSocketUpgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { finished <- struct{}{} }()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		ok := tracker.Register(conn, cancel)
		registered <- ok
		if ok {
			defer tracker.Unregister(conn)
		}
		<-ctx.Done()
		canceled <- struct{}{}
		<-release
	}))
	defer server.Close()
	defer releaseHandlers()

	active := dialLifecycleClient(t, server.URL)
	if !<-registered {
		t.Fatal("first connection rejected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	drained := make(chan error, 1)
	go func() { drained <- tracker.Shutdown(ctx) }()
	_ = active.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := active.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatalf("active connection close = %v, want 1001", err)
	}
	late := dialLifecycleClient(t, server.URL)
	if <-registered {
		t.Fatal("accepted connection during drain")
	}
	_ = late.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := late.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatalf("late connection close = %v, want 1001", err)
	}
	for range 2 {
		select {
		case <-canceled:
		case <-time.After(time.Second):
			t.Fatal("connection context was not canceled")
		}
	}
	if err := <-drained; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("drain with handler still registered = %v", err)
	}
	releaseHandlers()
	for range 2 {
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Fatal("handler did not exit")
		}
	}
	if err := tracker.Shutdown(ctx); err != nil {
		t.Fatalf("drain after handlers finished = %v", err)
	}
}

func TestWebSocketShutdownCancelsPendingSOCKSDial(t *testing.T) {
	proxy, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	tracker := NewWebSocketConnectionTracker()
	channel := config.UpstreamConfig{Name: "local", Status: "active", ServiceType: "responses",
		BaseURL: "http://upstream.invalid", ProxyURL: "socks5://" + proxy.Addr().String(), APIKeys: []string{"test"}}
	server := httptest.NewServer(newTrackedResponsesWebSocketTestRouter(t, channel, tracker))
	defer server.Close()
	client := dialLifecycleClient(t, server.URL)
	if err := client.WriteJSON(map[string]string{"type": "response.create", "model": "gpt-5", "input": "hello"}); err != nil {
		t.Fatal(err)
	}
	_ = proxy.SetDeadline(time.Now().Add(3 * time.Second))
	conn, err := proxy.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	// 收到 SOCKS5 greeting 后不发送应答，此时 NetDialContext 还没有返回 socket。
	if _, err := io.ReadFull(conn, make([]byte, 3)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := tracker.Shutdown(ctx); err != nil {
		t.Fatalf("did not cancel pending dial: %v", err)
	}
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("SOCKS connection still open: %v", err)
	}
}
