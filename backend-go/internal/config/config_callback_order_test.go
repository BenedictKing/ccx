package config

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// publishTestSnapshot 模拟一次成功的保存或外部重载：在持有 cm.mu 时更新运行配置并发布快照。
// 快照标记取自“上一份运行配置的标记 + 1”，在锁内计算，因此标记顺序就是发布顺序；
// 第一份快照的标记为 1。
func publishTestSnapshot(cm *ConfigManager) {
	cm.mu.Lock()
	next := testSnapshotMarker(cm.config) + 1
	if next <= 0 {
		next = 1
	}
	cm.config = Config{Upstream: []UpstreamConfig{{Name: "snapshot-" + strconv.Itoa(next)}}}
	cm.fireConfigChangeCallbacks() // 内部释放 cm.mu
}

// testSnapshotMarker 读出快照里的发布标记；无法解析时返回 -1。
func testSnapshotMarker(cfg Config) int {
	if len(cfg.Upstream) != 1 || !strings.HasPrefix(cfg.Upstream[0].Name, "snapshot-") {
		return -1
	}
	marker, err := strconv.Atoi(strings.TrimPrefix(cfg.Upstream[0].Name, "snapshot-"))
	if err != nil {
		return -1
	}
	return marker
}

// waitForMarker 轮询直到 applied 包含 want；超过 deadline 时终止测试。
func waitForMarker(t *testing.T, mu *sync.Mutex, applied *[]int, want int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		mu.Lock()
		found := slices.Contains(*applied, want)
		got := append([]int(nil), (*applied)...)
		mu.Unlock()
		if found {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("等待快照 %d 生效超时，已生效: %v", want, got)
		case <-time.After(time.Millisecond):
		}
	}
}

// TestConfigChangeCallbacks_DropStaleSnapshots 固定复现“旧快照晚于新快照生效”：
// 第一个快照的回调卡在执行中，期间发布多个更新快照；旧实现会在新快照之后再应用旧快照。
func TestConfigChangeCallbacks_DropStaleSnapshots(t *testing.T) {
	cm := &ConfigManager{}

	var mu sync.Mutex
	var applied []int
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	cm.RegisterOnConfigChange(func(cfg Config) {
		marker := testSnapshotMarker(cfg)
		if marker == 1 {
			// 放大竞态窗口：第一个快照的回调阻塞到更新的快照全部发布之后
			close(firstStarted)
			<-releaseFirst
		}
		mu.Lock()
		applied = append(applied, marker)
		mu.Unlock()
	})

	publishTestSnapshot(cm)
	<-firstStarted
	for i := 0; i < 3; i++ {
		publishTestSnapshot(cm)
	}
	close(releaseFirst)

	// 标记 4 是最新发布的快照，必然会生效；它生效之后不会再有任何快照生效。
	waitForMarker(t, &mu, &applied, 4)

	mu.Lock()
	got := append([]int(nil), applied...)
	mu.Unlock()
	// 第一个快照开始执行时尚无更新快照，因此生效；2、3 已过期被丢弃；4 是最新快照。
	if len(got) != 2 || got[0] != 1 || got[1] != 4 {
		t.Fatalf("生效顺序 = %v, want [1 4]（过期的 2、3 应被丢弃）", got)
	}
}

// TestConfigChangeCallbacks_ApplyInPublishOrder 并发发布时，回调必须按发布顺序生效。
// 该测试需用 -race 运行，覆盖序号读取、快照拷贝与回调执行之间的数据竞争。
func TestConfigChangeCallbacks_ApplyInPublishOrder(t *testing.T) {
	const publishers = 8
	const perPublisher = 40

	cm := &ConfigManager{}

	var mu sync.Mutex
	var applied []int
	cm.RegisterOnConfigChange(func(cfg Config) {
		// 让出时间片，放大回调 goroutine 之间的调度乱序
		runtime.Gosched()
		mu.Lock()
		applied = append(applied, testSnapshotMarker(cfg))
		mu.Unlock()
	})

	var wg sync.WaitGroup
	for p := 0; p < publishers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perPublisher; i++ {
				publishTestSnapshot(cm)
				if i%8 == 0 {
					runtime.Gosched()
				}
			}
		}()
	}
	wg.Wait()

	// 最后发布一个哨兵：最新快照必然生效，且它生效后不会再有快照生效。
	publishTestSnapshot(cm)
	sentinel := testSnapshotMarker(cm.GetConfig())
	waitForMarker(t, &mu, &applied, sentinel)

	mu.Lock()
	got := append([]int(nil), applied...)
	mu.Unlock()

	if len(got) == 0 || got[len(got)-1] != sentinel {
		t.Fatalf("最新快照 %d 必须最后生效，实际: %v", sentinel, got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("快照未按发布顺序生效（允许丢弃过期快照，但不可倒序）: %v", got)
		}
	}
	if got[0] == -1 {
		t.Fatalf("回调收到的快照无法识别: %v", got)
	}
}
