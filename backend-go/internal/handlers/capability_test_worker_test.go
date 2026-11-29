package handlers

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCapabilityTestRuntimeShutdownCancelsWorkersAndStopsQueues(t *testing.T) {
	previousJobs := capabilityJobs
	previousPool := capabilityTestDispatcherPool
	previousSnapshots := capabilitySnapshots
	capabilityJobs = newCapabilityTestJobStore()
	capabilityTestDispatcherPool = newCapabilityTestDispatcherPool()
	capabilitySnapshots = newCapabilitySnapshotStoreWithGC()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = ShutdownCapabilityTestRuntime(ctx)
		capabilityJobs = previousJobs
		capabilityTestDispatcherPool = previousPool
		capabilitySnapshots = previousSnapshots
	})

	job := newCapabilityTestJob(0, "shutdown", "messages", "claude", nil, time.Second, 10)
	capabilityJobs.create(job)
	dispatcher := GetCapabilityTestDispatcher("shutdown-test")
	if err := dispatcher.AcquireSendSlot(context.Background(), time.Hour); err != nil {
		t.Fatalf("占用首个发送时隙失败: %v", err)
	}
	workerResult := make(chan error, 1)
	capabilityJobs.start(job.JobID, false, func(ctx context.Context) {
		workerResult <- dispatcher.AcquireSendSlot(ctx, time.Hour)
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := ShutdownCapabilityTestRuntime(ctx); err != nil {
		t.Fatalf("关闭能力测试运行时: %v", err)
	}
	select {
	case err := <-workerResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("排队 worker 结果 = %v, want context.Canceled", err)
		}
	case <-ctx.Done():
		t.Fatal("关闭后 worker 未退出")
	}
	for name, done := range map[string]<-chan struct{}{
		"job GC":          capabilityJobs.gcDone,
		"dispatcher GC":   capabilityTestDispatcherPool.gcDone,
		"dispatcher loop": dispatcher.done,
		"snapshot GC":     capabilitySnapshots.gcDone,
	} {
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatalf("%s 未退出", name)
		}
	}
	if err := GetCapabilityTestDispatcher("after-shutdown").AcquireSendSlot(context.Background(), time.Millisecond); err == nil {
		t.Fatal("关闭后 dispatcher pool 接受了新请求")
	}
}

func TestCapabilityTestRuntimeShutdownStopsQueuesAfterWorkerDeadline(t *testing.T) {
	previousJobs := capabilityJobs
	previousPool := capabilityTestDispatcherPool
	previousSnapshots := capabilitySnapshots
	capabilityJobs = newCapabilityTestJobStore()
	capabilityTestDispatcherPool = newCapabilityTestDispatcherPool()
	capabilitySnapshots = newCapabilitySnapshotStoreWithGC()
	releaseWorker := make(chan struct{})
	t.Cleanup(func() {
		close(releaseWorker)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = ShutdownCapabilityTestRuntime(ctx)
		capabilityJobs = previousJobs
		capabilityTestDispatcherPool = previousPool
		capabilitySnapshots = previousSnapshots
	})

	job := newCapabilityTestJob(0, "slow-shutdown", "messages", "claude", nil, time.Second, 10)
	capabilityJobs.create(job)
	started := make(chan struct{})
	capabilityJobs.start(job.JobID, false, func(context.Context) {
		close(started)
		<-releaseWorker
	})
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := ShutdownCapabilityTestRuntime(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("关闭慢 worker 的结果 = %v, want deadline exceeded", err)
	}
	for name, done := range map[string]<-chan struct{}{
		"job GC":        capabilityJobs.gcDone,
		"dispatcher GC": capabilityTestDispatcherPool.gcDone,
		"snapshot GC":   capabilitySnapshots.gcDone,
	} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatalf("worker 关闭超时后 %s 仍在运行", name)
		}
	}
	capabilityTestDispatcherPool.mu.RLock()
	closed := capabilityTestDispatcherPool.closed
	capabilityTestDispatcherPool.mu.RUnlock()
	if !closed {
		t.Fatal("worker 关闭超时后 dispatcher pool 仍接受任务")
	}
}

func TestCapabilityWorkerRegistersCancellationBeforeLaunch(t *testing.T) {
	resetCapabilityTestState(t)
	job := newCapabilityTestJob(0, "worker", "messages", "claude", nil, time.Second, 10)
	capabilityJobs.create(job)
	started := make(chan context.Context, 1)
	capabilityJobs.start(job.JobID, false, func(ctx context.Context) {
		started <- ctx
		<-ctx.Done()
	})
	cancel, ok := capabilityJobs.getCancelFunc(job.JobID)
	if !ok {
		t.Fatal("queued worker must already be cancellable")
	}
	cancel()
	select {
	case ctx := <-started:
		if ctx.Err() == nil {
			t.Fatal("cancellation before execution was lost")
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	cancelAndWaitCapabilityWorkers(t, capabilityJobs)
	capabilityJobs.RLock()
	defer capabilityJobs.RUnlock()
	if len(capabilityJobs.activeWorkers) != 0 {
		t.Fatal("completed worker was not removed")
	}
}

func TestCapabilityWorkerRespectsQueuedCancellation(t *testing.T) {
	resetCapabilityTestState(t)
	job := newCapabilityTestJob(0, "cancelled", "messages", "claude", nil, time.Second, 10)
	job.Lifecycle = CapabilityLifecycleCancelled
	capabilityJobs.create(job)
	started := make(chan error, 1)
	capabilityJobs.start(job.JobID, false, func(ctx context.Context) { started <- ctx.Err() })
	select {
	case err := <-started:
		if err != context.Canceled {
			t.Fatalf("queued cancellation = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
}

func TestCapabilityRetryDoesNotReplaceMainCancellation(t *testing.T) {
	resetCapabilityTestState(t)
	job := newCapabilityTestJob(0, "retry", "messages", "claude", nil, time.Second, 10)
	capabilityJobs.create(job)
	mainStopped := make(chan struct{})
	capabilityJobs.start(job.JobID, false, func(ctx context.Context) {
		<-ctx.Done()
		close(mainStopped)
	})
	retryStarted := make(chan context.Context, 1)
	capabilityJobs.start(job.JobID, true, func(ctx context.Context) {
		retryStarted <- ctx
		<-ctx.Done()
	})
	cancel, ok := capabilityJobs.getCancelFunc(job.JobID)
	if !ok {
		t.Fatal("main cancellation missing")
	}
	cancel()
	select {
	case <-mainStopped:
	case <-time.After(time.Second):
		t.Fatal("retry replaced main cancellation")
	}
	select {
	case ctx := <-retryStarted:
		if ctx.Err() != nil {
			t.Fatalf("main cancellation unexpectedly cancelled independent retry: %v", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("retry did not start")
	}
	// 清理必须同时取消并等待独立重试，不得留到下一个用例。
	cancelAndWaitCapabilityWorkers(t, capabilityJobs)
}
