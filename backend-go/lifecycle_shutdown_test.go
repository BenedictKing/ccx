package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdownHTTPServerClosesRequestsAfterDrainDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	handlerStarted := make(chan struct{})
	handlerStopped := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(handlerStarted)
		<-r.Context().Done()
		close(handlerStopped)
	})}
	t.Cleanup(func() { _ = srv.Close() })
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(listener) }()
	responseDone := make(chan struct{})
	go func() {
		defer close(responseDone)
		_, _ = http.Get("http://" + listener.Addr().String())
	}()
	select {
	case <-handlerStarted:
	case <-time.After(time.Second):
		t.Fatal("HTTP handler did not start")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := shutdownHTTPServer(srv, ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HTTP shutdown error = %v, want deadline exceeded", err)
	}
	select {
	case <-handlerStopped:
	case <-time.After(time.Second):
		t.Fatal("HTTP handler remained active after forced connection close")
	}
	select {
	case <-responseDone:
	case <-time.After(time.Second):
		t.Fatal("HTTP client remained blocked after forced connection close")
	}
	if err := <-serveDone; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve error = %v, want ErrServerClosed", err)
	}
}

func TestWaitForGatewayShutdownHonorsSignalDeadline(t *testing.T) {
	deadline := time.Now().Add(40 * time.Millisecond)
	started := time.Now()
	if waitForGatewayShutdown(make(chan struct{}), deadline) {
		t.Fatal("等待尚未结束的关闭流程应返回超时")
	}
	if elapsed := time.Since(started); elapsed < 30*time.Millisecond || elapsed > time.Second {
		t.Fatalf("关闭等待耗时 %s，不符合传入截止时间", elapsed)
	}
}

func TestWaitForGatewayShutdownReturnsOnCompletion(t *testing.T) {
	done := make(chan struct{})
	close(done)
	if !waitForGatewayShutdown(done, time.Now().Add(time.Second)) {
		t.Fatal("关闭流程已完成时应返回成功")
	}
}
