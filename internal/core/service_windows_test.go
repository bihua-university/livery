//go:build windows

package core

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	createNamedPipeW  = kernel32.NewProc("CreateNamedPipeW")
	connectNamedPipe  = kernel32.NewProc("ConnectNamedPipe")
	disconnectPipe    = kernel32.NewProc("DisconnectNamedPipe")
)

func createTestNamedPipe(t *testing.T, name string) windows.Handle {
	t.Helper()
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatalf("UTF16PtrFromString: %v", err)
	}
	const (
		pipeAccessDuplex    = 0x00000003
		pipeTypeByte        = 0x00000000
		pipeReadmodeByte    = 0x00000000
		pipeWait            = 0x00000000
		pipeUnlimitedInst   = 255
		errorPipeConnected  = windows.Errno(535)
	)
	r, _, callErr := createNamedPipeW.Call(
		uintptr(unsafe.Pointer(namePtr)),
		pipeAccessDuplex,
		pipeTypeByte|pipeReadmodeByte|pipeWait,
		pipeUnlimitedInst,
		4096,
		4096,
		0,
		0,
	)
	h := windows.Handle(r)
	if h == windows.InvalidHandle {
		t.Fatalf("CreateNamedPipeW: %v", callErr)
	}
	_ = errorPipeConnected
	return h
}

func TestWindowsServiceBackendNamedPipeRoundTrip(t *testing.T) {
	pipeName := fmt.Sprintf(`\\.\pipe\livery-go-svc-test-%d`, os.Getpid())
	backend := &windowsServiceBackend{pipeName: pipeName}

	var (
		mu       sync.Mutex
		stopCh   = make(chan struct{})
		stopOnce sync.Once
	)
	signalStop := func() {
		stopOnce.Do(func() { close(stopCh) })
	}

	// Minimal fake server speaking the exact NDJSON protocol over a real Windows Named Pipe.
	serveConn := func(h windows.Handle) {
		defer func() {
			_, _, _ = disconnectPipe.Call(uintptr(h))
			_ = windows.CloseHandle(h)
		}()
		f := os.NewFile(uintptr(h), pipeName)
		sc := bufio.NewScanner(f)
		if !sc.Scan() {
			return
		}
		var req svcRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			return
		}
		writeJSON := func(v any) {
			b, _ := json.Marshal(v)
			b = append(b, '\n')
			_ = writeAllHandle(h, b)
		}
		switch req.Op {
		case "version", "status":
			writeJSON(map[string]any{
				"event":            "ok",
				"protocol_version": ServiceProtocolVersion,
				"service_version":  "0.1.4",
				"running":          true,
				"pid":              9001,
				"memory_bytes":     int64(8 * 1024 * 1024),
				"last_error":       "",
			})
		case "stop":
			signalStop()
			writeJSON(map[string]any{
				"event":            "ok",
				"protocol_version": ServiceProtocolVersion,
				"service_version":  "0.1.4",
				"running":          false,
				"pid":              0,
				"memory_bytes":     0,
				"last_error":       "",
			})
		case "start":
			writeJSON(map[string]any{"event": "started", "pid": 9001})
			writeJSON(map[string]any{"event": "log", "stream": "stdout", "line": "INFO pipe-test-line"})
			<-stopCh
			writeJSON(map[string]any{"event": "exited", "stopped": true, "last_error": ""})
		}
	}

	// Accept 3 connections: status/memory, start session, and stop control call.
	accepted := make(chan struct{}, 3)
	for range 3 {
		h := createTestNamedPipe(t, pipeName)
		go func(handle windows.Handle) {
			ok, _, err := connectNamedPipe.Call(uintptr(handle), 0)
			if ok == 0 && err != windows.Errno(535) {
				_ = windows.CloseHandle(handle)
				return
			}
			accepted <- struct{}{}
			serveConn(handle)
		}(h)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if mem := backend.CoreMemory(ctx); mem != 8*1024*1024 {
		t.Fatalf("CoreMemory = %d, want %d", mem, 8*1024*1024)
	}

	var gotLog string
	logCh := make(chan struct{}, 1)
	sess, err := backend.StartCore(ctx, ServiceStartRequest{
		BinaryPath: `C:\bin\mihomo.exe`,
		ConfigPath: `C:\data\runtime.yaml`,
		WorkDir:    `C:\data`,
	}, func(_, line string) {
		mu.Lock()
		gotLog = line
		mu.Unlock()
		select {
		case logCh <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatalf("StartCore: %v", err)
	}
	if sess.PID() != 9001 {
		t.Fatalf("session PID = %d, want 9001", sess.PID())
	}

	select {
	case <-logCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for streamed log over Named Pipe")
	}
	mu.Lock()
	if !strings.Contains(gotLog, "pipe-test-line") {
		mu.Unlock()
		t.Fatalf("unexpected streamed log: %q", gotLog)
	}
	mu.Unlock()

	if err := sess.Stop(); err != nil {
		t.Fatalf("session.Stop: %v", err)
	}
	exit := sess.Wait()
	if !exit.Stopped {
		t.Fatalf("expected Stopped=true after session.Stop, got %+v", exit)
	}
}

func TestWindowsServiceBackendCancelUnblocksStalledPipe(t *testing.T) {
	pipeName := fmt.Sprintf(`\\.\pipe\livery-service-cancel-%d-%d`, os.Getpid(), time.Now().UnixNano())
	backend := &windowsServiceBackend{pipeName: pipeName}

	release := make(chan struct{})
	defer close(release)
	for range 2 {
		h := createTestNamedPipe(t, pipeName)
		go func(handle windows.Handle) {
			ok, _, err := connectNamedPipe.Call(uintptr(handle), 0)
			if ok == 0 && err != windows.Errno(535) {
				_ = windows.CloseHandle(handle)
				return
			}
			f := os.NewFile(uintptr(handle), pipeName)
			defer func() {
				_, _, _ = disconnectPipe.Call(uintptr(handle))
				_ = f.Close()
			}()
			<-release
		}(h)
	}

	// 1. Stalled StartCore unblocks promptly on context timeout.
	ctx1, cancel1 := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel1()
	t0 := time.Now()
	if _, err := backend.StartCore(ctx1, ServiceStartRequest{BinaryPath: `C:\bin\mihomo.exe`, ConfigPath: `C:\data\runtime.yaml`}, nil); err == nil {
		t.Fatal("expected StartCore to fail when pipe stalls")
	}
	if time.Since(t0) > 2*time.Second {
		t.Fatalf("StartCore cancellation stalled for %v", time.Since(t0))
	}

	// 2. Stalled callControl unblocks promptly on context timeout.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel2()
	t1 := time.Now()
	if _, err := backend.callControl(ctx2, svcRequest{Op: "status"}); err == nil {
		t.Fatal("expected callControl to fail when pipe stalls")
	}
	if time.Since(t1) > 2*time.Second {
		t.Fatalf("callControl cancellation stalled for %v", time.Since(t1))
	}
}
