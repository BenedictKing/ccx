//go:build unix

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BenedictKing/ccx/internal/config"
	"github.com/gin-gonic/gin"
)

const lifecycleTestKey = "local-lifecycle-test-key"

func TestGatewaySignalShutdown(t *testing.T) {
	// 子进程只继承测试监听器和显式环境，使用独立工作目录。
	if args := flag.Args(); len(args) == 2 && args[0] == "gateway-child" {
		switch args[1] {
		case "SIGINT":
			runGatewaySignalChild(t, syscall.SIGINT)
		case "SIGTERM":
			runGatewaySignalChild(t, syscall.SIGTERM)
		default:
			t.Fatalf("未知测试信号 %q", args[1])
		}
		return
	}
	for _, sig := range []string{"SIGTERM", "SIGINT"} {
		t.Run(sig, func(t *testing.T) {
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
			// 早于网关的 15 秒兜底退出，避免把超时返回计为正常关闭。
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestGatewaySignalShutdown$", "--", "gateway-child", sig)
			cmd.Dir = dir
			cmd.Env = []string{"ENV=production", "BIND_HOST=127.0.0.1", fmt.Sprintf("PORT=%d", listener.Addr().(*net.TCPAddr).Port), "PROXY_ACCESS_KEY=" + lifecycleTestKey}
			cmd.ExtraFiles = []*os.File{socket}
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					_ = cmd.Wait()
				}
			}()

			client := &http.Client{Transport: &http.Transport{}, Timeout: 8 * time.Second}
			defer client.CloseIdleConnections()
			url := "http://" + listener.Addr().String()
			health, err := client.Get(url + "/health")
			if err != nil {
				t.Fatal(err)
			}
			var identity struct {
				Status  string
				Version struct{ Version string }
			}
			err = json.NewDecoder(health.Body).Decode(&identity)
			health.Body.Close()
			if err != nil || health.StatusCode != http.StatusOK || identity.Status != "healthy" || identity.Version.Version != fmt.Sprintf("lifecycle-%d", cmd.Process.Pid) {
				t.Fatalf("子进程健康检查 status=%d identity=%+v err=%v", health.StatusCode, identity, err)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/v1/messages", strings.NewReader(`{"model":"claude-test","max_tokens":32,"messages":[{"role":"user","content":"shutdown probe"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-api-key", lifecycleTestKey)
			req.Header.Set("Session_id", "lifecycle-session")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var message struct{ ID string }
			err = json.NewDecoder(resp.Body).Decode(&message)
			resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK || message.ID != "msg_after_signal" {
				t.Fatalf("在途请求 status=%d message=%+v err=%v", resp.StatusCode, message, err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("网关退出异常: %v", err)
			}
			checkGatewayShutdownState(t, filepath.Join(dir, defaultStateDir))
		})
	}
}

func runGatewaySignalChild(t *testing.T, sig syscall.Signal) {
	socket := os.NewFile(3, "gateway-listener")
	listener, err := net.FileListener(socket)
	socket.Close()
	if err != nil {
		t.Fatal(err)
	}
	shutdown := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 仅给本测试子进程发信号。等真实 HTTP Shutdown 开始后才允许在途请求成功。
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-shutdown:
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_after_signal","type":"message","role":"assistant","model":"claude-test","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":11,"output_tokens":7}}`)
	}))
	defer upstream.Close()
	fixture := fmt.Sprintf(`{"upstream":[{"name":"local","serviceType":"claude","baseUrl":%q,"apiKeys":["test-key"],"status":"active"}]}`, upstream.URL)
	if err := os.WriteFile("config.json", []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	Version = fmt.Sprintf("lifecycle-%d", os.Getpid())
	runGateway(cliOptions{ConfigPath: "config.json", LogDir: "none"}, func(srv *http.Server, _ *config.EnvConfig) error {
		srv.RegisterOnShutdown(func() { close(shutdown) })
		return srv.Serve(listener)
	})
}

func checkGatewayShutdownState(t *testing.T, dir string) {
	t.Helper()
	if got, err := loadScheduledRecoveryLastCheck(filepath.Join(dir, scheduledRecoveryStateFileName)); err != nil || got.IsZero() {
		t.Fatalf("恢复检查点=%v err=%v", got, err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, metricsDBFile)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	err = db.QueryRow("SELECT COUNT(*) FROM request_records WHERE api_type='messages' AND success=1 AND input_tokens=11 AND output_tokens=7").Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("关闭后成功请求的指标记录=%d, want 1, err=%v", count, err)
	}
	err = db.QueryRow(`SELECT COUNT(*) FROM routing_records_v1 WHERE api_type='messages'
		AND json_extract(payload, '$.requestedModel')='claude-test' AND json_extract(payload, '$.status')='success'`).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("关闭后成功请求的路由记录=%d, want 1, err=%v", count, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, conversationStateFile))
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Conversations []struct{ RawUserID, LastUserMessage string }
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Conversations) != 1 || state.Conversations[0].RawUserID != "lifecycle-session" || state.Conversations[0].LastUserMessage != "shutdown probe" {
		t.Fatalf("关闭后的对话状态=%+v", state.Conversations)
	}
}

// 子进程保留一个在连接断开后仍未退出的 handler，验证整个网关的实际退出时间。
func TestGatewaySignalDeadlineWithStuckHandler(t *testing.T) {
	if args := flag.Args(); len(args) == 1 && args[0] == "stuck-handler-child" {
		if err := os.WriteFile("config.json", []byte(`{"upstream":[]}`), 0600); err != nil {
			t.Fatal(err)
		}
		signalTime := make(chan time.Time, 1)
		runGateway(cliOptions{ConfigPath: "config.json", LogDir: "none"}, func(srv *http.Server, _ *config.EnvConfig) error {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return err
			}
			srv.Handler.(*gin.Engine).GET("/test-stuck", func(c *gin.Context) {
				signalTime <- time.Now()
				if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
					panic(err)
				}
				<-c.Request.Context().Done()
				fmt.Println("stuck-handler-connection-closed")
				select {}
			})
			go func() {
				resp, err := http.Get("http://" + listener.Addr().String() + "/test-stuck")
				if err == nil {
					resp.Body.Close()
				}
			}()
			return srv.Serve(listener)
		})
		elapsed := time.Since(<-signalTime)
		if elapsed < 15*time.Second || elapsed > 18*time.Second {
			t.Fatalf("收到信号后 %s 退出，预期 15 秒总期限", elapsed)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 23*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestGatewaySignalDeadlineWithStuckHandler$", "--", "stuck-handler-child")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"ENV=production", "PROXY_ACCESS_KEY=" + lifecycleTestKey}
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("stuck-handler-connection-closed")) ||
		!bytes.Contains(out, []byte("等待关闭超时")) || bytes.Contains(out, []byte("对话追踪器已安全关闭")) {
		t.Fatalf("关闭期限子进程 err=%v\n%s", err, out)
	}
}
