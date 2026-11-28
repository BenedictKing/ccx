//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gorilla/websocket"
)

func TestGatewayWebSocketShutdown(t *testing.T) {
	if args := flag.Args(); len(args) == 1 && args[0] == "gateway-websocket-child" {
		runGatewayWebSocketChild(t)
		return
	}

	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	socket, err := listener.File()
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestGatewayWebSocketShutdown$", "--", "gateway-websocket-child")
	cmd.Dir = dir
	cmd.Env = []string{"ENV=production", "BIND_HOST=127.0.0.1",
		fmt.Sprintf("PORT=%d", listener.Addr().(*net.TCPAddr).Port), "PROXY_ACCESS_KEY=" + lifecycleTestKey}
	cmd.ExtraFiles = []*os.File{socket}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			cancel()
			_ = cmd.Wait()
		}
	}()

	client := &http.Client{Transport: &http.Transport{}, Timeout: 8 * time.Second}
	defer client.CloseIdleConnections()
	url := "http://" + listener.Addr().String()
	deadline := time.Now().Add(5 * time.Second)
	for {
		response, requestErr := client.Get(url + "/health")
		if requestErr == nil {
			var health struct{ Status string }
			decodeErr := json.NewDecoder(response.Body).Decode(&health)
			response.Body.Close()
			if decodeErr == nil && response.StatusCode == http.StatusOK && health.Status == "healthy" {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("gateway did not become healthy: %v\n%s", requestErr, output.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	wsURL := "ws" + strings.TrimPrefix(url, "http") + "/v1/responses"
	conn, response, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"x-api-key": []string{lifecycleTestKey}})
	if err != nil {
		if response != nil {
			t.Fatalf("open upgraded connection: HTTP %d: %v\n%s", response.StatusCode, err, output.String())
		}
		t.Fatalf("open upgraded connection: %v\n%s", err, output.String())
	}
	defer conn.Close()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err = conn.ReadMessage()
	var closeErr *websocket.CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != websocket.CloseGoingAway {
		t.Fatalf("shutdown close = %v, want WebSocket close code 1001\n%s", err, output.String())
	}
	if err := cmd.Wait(); err != nil {
		waited = true
		t.Fatalf("gateway shutdown: %v\n%s", err, output.String())
	}
	waited = true
}

func runGatewayWebSocketChild(t *testing.T) {
	t.Helper()
	socket := os.NewFile(3, "gateway-listener")
	listener, err := net.FileListener(socket)
	socket.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("config.json", []byte(`{"upstream":[{"name":"idle","serviceType":"openai","baseUrl":"http://127.0.0.1:1","apiKeys":["test-key"],"status":"active"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	Version = fmt.Sprintf("lifecycle-websocket-%d", os.Getpid())
	runGateway(cliOptions{ConfigPath: "config.json", LogDir: "none"}, func(srv *http.Server, _ *config.EnvConfig) error {
		return srv.Serve(listener)
	})
}
