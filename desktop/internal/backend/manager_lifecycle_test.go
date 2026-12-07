package backend

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestBackendHelperProcess 充当 Manager 测试中的假 CCX 进程。
// 只有设置 CCX_BACKEND_HELPER_PROCESS 时才会阻塞，直到测试通过 Process.Kill 结束它。
func TestBackendHelperProcess(t *testing.T) {
	if os.Getenv("CCX_BACKEND_HELPER_PROCESS") != "1" {
		return
	}
	// Windows 不支持向进程发送 os.Interrupt，terminateProcess 会直接失败，进程同样保持存活。
	if os.Getenv("CCX_BACKEND_HELPER_IGNORE_INTERRUPT") == "1" && runtime.GOOS != "windows" {
		signal.Ignore(os.Interrupt)
	}
	// 就绪信号：父进程据此确认“忽略中断”已生效，再发起停止流程。
	fmt.Println(helperReadyMarker)
	for {
		time.Sleep(time.Hour)
	}
}

const helperReadyMarker = "ccx-backend-helper-ready"

// startFakeBackend 启动一个假进程并登记到 Manager，由 waitProcess 托管其生命周期。
func startFakeBackend(t *testing.T, ignoreInterrupt bool) (*Manager, *exec.Cmd, chan error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestBackendHelperProcess$")
	cmd.Env = append(os.Environ(), "CCX_BACKEND_HELPER_PROCESS=1")
	if ignoreInterrupt {
		cmd.Env = append(cmd.Env, "CCX_BACKEND_HELPER_IGNORE_INTERRUPT=1")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("获取假进程输出管道失败: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动假进程失败: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	reader := bufio.NewReader(stdout)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("等待假进程就绪失败: %v", err)
		}
		if strings.TrimSpace(line) == helperReadyMarker {
			break
		}
	}

	m := NewManager(Options{RootDir: t.TempDir(), DataDir: t.TempDir()})
	m.port = closedPort(t)
	done := make(chan error, 1)
	m.cmd = cmd
	m.done = done
	go m.waitProcess(cmd, done)
	return m, cmd, done
}

// setManagerPort 在锁内更新 Manager 的运行时端口。
func setManagerPort(m *Manager, port int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.port = port
}

// closedPort 返回一个当前没有监听的回环端口，避免健康检查误连到开发机上的真实 CCX。
func closedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("申请临时端口失败: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// isolateBindEnv 固定健康检查的目标地址，避免开发机环境变量影响测试。
func isolateBindEnv(t *testing.T) {
	t.Helper()
	t.Setenv("BIND_HOST", "127.0.0.1")
	t.Setenv("ENABLE_HTTPS", "")
}

func waitForManagerLog(t *testing.T, m *Manager, substr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range m.Logs() {
			if strings.Contains(line, substr) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待日志 %q 超时，当前日志: %v", substr, m.Logs())
}

func TestStatusReportsStartingUntilHealthy(t *testing.T) {
	isolateBindEnv(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"healthy"}`))
	}))
	defer srv.Close()
	healthyPort := srv.Listener.Addr().(*net.TCPAddr).Port

	tests := []struct {
		name         string
		withProcess  bool
		starting     bool
		attached     bool
		healthy      bool
		wantRunning  bool
		wantStarting bool
		wantAttached bool
	}{
		{
			name:         "没有进程且不可达",
			wantRunning:  false,
			wantStarting: false,
		},
		{
			name:         "进程已创建但健康检查未通过",
			withProcess:  true,
			wantRunning:  false,
			wantStarting: true,
		},
		{
			name:         "健康检查通过后才报告运行中",
			withProcess:  true,
			healthy:      true,
			wantRunning:  true,
			wantStarting: false,
		},
		{
			name:         "启动流程进行中但进程尚未创建",
			starting:     true,
			wantRunning:  false,
			wantStarting: true,
		},
		{
			name:         "附着到外部健康实例",
			attached:     true,
			healthy:      true,
			wantRunning:  true,
			wantStarting: false,
			wantAttached: true,
		},
		{
			name:         "外部实例失联后清除附着且不再视为启动中",
			attached:     true,
			wantRunning:  false,
			wantStarting: false,
			wantAttached: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var m *Manager
			if tt.withProcess {
				m, _, _ = startFakeBackend(t, false)
			} else {
				m = NewManager(Options{RootDir: t.TempDir(), DataDir: t.TempDir()})
				m.port = closedPort(t)
			}
			if tt.healthy {
				setManagerPort(m, healthyPort)
			}
			m.mu.Lock()
			m.attached = tt.attached
			m.starting = tt.starting
			m.mu.Unlock()

			status := m.Status(t.Context())

			if status.Running != tt.wantRunning {
				t.Errorf("Running = %v, want %v", status.Running, tt.wantRunning)
			}
			if status.Starting != tt.wantStarting {
				t.Errorf("Starting = %v, want %v", status.Starting, tt.wantStarting)
			}
			if status.Attached != tt.wantAttached {
				t.Errorf("Attached = %v, want %v", status.Attached, tt.wantAttached)
			}
			if tt.withProcess && status.PID == 0 {
				t.Error("已登记的进程应返回 PID")
			}
			if !tt.withProcess && status.PID != 0 {
				t.Errorf("没有托管进程时 PID = %d, want 0", status.PID)
			}
		})
	}
}

// TestWaitProcessClearsReferenceBeforeNotifyingStop 固定进程退出通知与引用清理的先后顺序：
// Stop 依赖 done 判断停止完成，若先通知后清理，Restart 随后的 Start 会把旧进程当作仍在运行。
func TestWaitProcessClearsReferenceBeforeNotifyingStop(t *testing.T) {
	m, cmd, _ := startFakeBackend(t, true)

	stopped := make(chan error, 1)
	go func() { stopped <- m.Stop(t.Context()) }()
	waitForManagerLog(t, m, "正在停止 CCX")

	// 持锁期间结束进程：清理必须经过锁，而通知不得抢在清理之前。
	m.mu.Lock()
	if err := cmd.Process.Kill(); err != nil {
		m.mu.Unlock()
		t.Fatalf("结束假进程失败: %v", err)
	}
	select {
	case err := <-stopped:
		m.mu.Unlock()
		t.Fatalf("Stop 在进程引用清理前就返回了: err=%v", err)
	case <-time.After(300 * time.Millisecond):
	}
	stillRegistered := m.cmd == cmd
	m.mu.Unlock()
	if !stillRegistered {
		t.Fatal("持锁期间进程引用不应被清理，说明清理没有受到锁保护")
	}

	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("Stop 返回错误: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("释放锁后 Stop 未返回")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd != nil || m.done != nil {
		t.Errorf("Stop 返回后进程引用未清理: cmd=%v done=%v", m.cmd, m.done)
	}
}

func TestStopReleasesProcessOnEveryPath(t *testing.T) {
	isolateBindEnv(t)

	tests := []struct {
		name            string
		ignoreInterrupt bool
		cancelCtx       bool
		wantErr         error
	}{
		{
			name:            "优雅退出",
			ignoreInterrupt: false,
			wantErr:         nil,
		},
		{
			name:            "优雅停止超时后强杀",
			ignoreInterrupt: true,
			wantErr:         nil,
		},
		{
			name:            "调用方取消",
			ignoreInterrupt: true,
			cancelCtx:       true,
			wantErr:         context.DeadlineExceeded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _, _ := startFakeBackend(t, tt.ignoreInterrupt)
			m.stopGracePeriod = 300 * time.Millisecond

			ctx := t.Context()
			if tt.cancelCtx {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}

			err := m.Stop(ctx)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Stop 返回 %v, want %v", err, tt.wantErr)
			}

			m.mu.Lock()
			cmd, done := m.cmd, m.done
			m.mu.Unlock()
			if cmd != nil || done != nil {
				t.Errorf("Stop 返回后进程引用未清理: cmd=%v done=%v", cmd, done)
			}
			if status := m.Status(t.Context()); status.PID != 0 || status.Running {
				t.Errorf("Stop 返回后状态仍指向旧进程: pid=%d running=%v", status.PID, status.Running)
			}
		})
	}
}

// TestStartWaitsForOngoingStartup 覆盖“进程已登记但启动流程仍在等健康检查”的窗口：
// 此时再次 Start 必须等待启动结果，不能直接返回成功。
func TestStartWaitsForOngoingStartup(t *testing.T) {
	m, _, _ := startFakeBackend(t, true)
	startDone := make(chan struct{})
	m.mu.Lock()
	m.starting = true
	m.startDone = startDone
	m.mu.Unlock()

	startErr := make(chan error, 1)
	go func() { startErr <- m.Start(t.Context()) }()

	select {
	case err := <-startErr:
		t.Fatalf("启动流程尚未结束 Start 就返回了: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	m.mu.Lock()
	m.startErr = errors.New("等待 CCX /health 超时")
	m.startDone = nil
	m.starting = false
	m.mu.Unlock()
	close(startDone)

	select {
	case err := <-startErr:
		if err == nil || !strings.Contains(err.Error(), "等待 CCX /health 超时") {
			t.Errorf("Start 应返回启动流程的错误，实际: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("启动流程结束后 Start 未返回")
	}
}

func TestEffectivePort(t *testing.T) {
	tests := []struct {
		name        string
		withProcess bool
		attached    bool
		starting    bool
		envPort     string // .env 中的内容；空串表示不写 .env
		cachedPort  int
		want        int
	}{
		{
			name:       "未运行时使用 .env 配置端口",
			envPort:    "PORT=4000\n",
			cachedPort: 3688,
			want:       4000,
		},
		{
			name:        "进程运行时使用实际监听端口而不是配置端口",
			withProcess: true,
			envPort:     "PORT=4000\n",
			cachedPort:  3689,
			want:        3689,
		},
		{
			name:       "附着外部实例时使用实际端口",
			attached:   true,
			envPort:    "PORT=4000\n",
			cachedPort: 3690,
			want:       3690,
		},
		{
			name:       "未运行且没有配置 PORT 时使用缓存端口",
			envPort:    "ENV=production\n",
			cachedPort: 5555,
			want:       5555,
		},
		{
			name:       "没有 .env 时使用缓存端口",
			cachedPort: 5556,
			want:       5556,
		},
		{
			name:       "启动流程进行中但进程尚未创建时仍使用配置端口",
			starting:   true,
			envPort:    "PORT=4000\n",
			cachedPort: 3688,
			want:       4000,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := t.TempDir()
			if tt.envPort != "" {
				if err := os.WriteFile(filepath.Join(dataDir, ".env"), []byte(tt.envPort), 0o600); err != nil {
					t.Fatalf("写入 .env 失败: %v", err)
				}
			}

			var m *Manager
			if tt.withProcess {
				m, _, _ = startFakeBackend(t, false)
				m.mu.Lock()
				m.dataDir = dataDir
				m.mu.Unlock()
			} else {
				m = NewManager(Options{RootDir: t.TempDir(), DataDir: dataDir})
			}
			// 运行时缓存端口与 .env 配置端口不同，模拟端口回退后的状态。
			m.mu.Lock()
			m.port = tt.cachedPort
			m.attached = tt.attached
			m.starting = tt.starting
			m.mu.Unlock()

			if got := m.EffectivePort(); got != tt.want {
				t.Errorf("EffectivePort() = %d, want %d", got, tt.want)
			}
		})
	}
}
