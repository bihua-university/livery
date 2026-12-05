package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/model"
)

type fakeServiceSession struct {
	pid  int
	done chan ServiceExit
	once sync.Once
}

func (s *fakeServiceSession) PID() int          { return s.pid }
func (s *fakeServiceSession) Wait() ServiceExit { return <-s.done }
func (s *fakeServiceSession) Stop() error {
	s.once.Do(func() {
		s.done <- ServiceExit{Stopped: true}
		close(s.done)
	})
	return nil
}

type fakeServiceBackend struct {
	mu       sync.Mutex
	info     model.ServiceInfo
	lastReq  ServiceStartRequest
	session  *fakeServiceSession
	startErr error
	logLines []string
	memBytes int64
}

func (f *fakeServiceBackend) Inspect() model.ServiceInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.info
}

func (f *fakeServiceBackend) Install(context.Context) error   { return nil }
func (f *fakeServiceBackend) Start(context.Context) error     { return nil }
func (f *fakeServiceBackend) Uninstall(context.Context) error { return nil }
func (f *fakeServiceBackend) StopCore(context.Context) error  { return nil }
func (f *fakeServiceBackend) CoreMemory(context.Context) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.memBytes
}

func (f *fakeServiceBackend) StartCore(_ context.Context, req ServiceStartRequest, onLog func(stream, line string)) (ServiceSession, error) {
	f.mu.Lock()
	f.lastReq = req
	err := f.startErr
	lines := append([]string(nil), f.logLines...)
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	sess := &fakeServiceSession{pid: 4242, done: make(chan ServiceExit, 1)}
	f.mu.Lock()
	f.session = sess
	f.mu.Unlock()
	for _, line := range lines {
		if onLog != nil {
			onLog("stdout", line)
		}
	}
	return sess, nil
}

func TestManagerDelegatesToCoreServiceWhenRunning(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgFile, []byte("{}"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("LIVERY_TEST_HELPER", "1")

	var (
		mu       sync.Mutex
		logs     []model.LogEntry
		errCh    = make(chan model.CoreInfo, 4)
	)
	mgr := NewManagerWithConfig(model.CoreSingBox, exe, "", dir, dir, func(info model.CoreInfo) {
		if info.Status == model.CoreError {
			select {
			case errCh <- info:
			default:
			}
		}
	}, func(entry model.LogEntry) {
		mu.Lock()
		logs = append(logs, entry)
		mu.Unlock()
	})
	t.Cleanup(mgr.Close)

	fake := &fakeServiceBackend{
		info: model.ServiceInfo{
			State:           model.ServiceRunning,
			Version:         "0.1.4",
			ProtocolVersion: ServiceProtocolVersion,
		},
		logLines: []string{"INFO[0000] service-managed sing-box started"},
		memBytes: 12 * 1024 * 1024,
	}
	mgr.SetServiceBackend(fake)

	if err := mgr.Start(cfgFile); err != nil {
		t.Fatalf("Start via Core Service: %v", err)
	}
	info := mgr.Info()
	if info.Status != model.CoreRunning || !info.ManagedByService || info.PID != 4242 {
		t.Fatalf("unexpected CoreInfo after service start: %+v", info)
	}
	if fake.lastReq.ConfigPath != cfgFile || fake.lastReq.CoreType != model.CoreSingBox {
		t.Fatalf("unexpected service start request: %+v", fake.lastReq)
	}
	if gotMem := mgr.CoreServiceMemory(context.Background()); gotMem != 12*1024*1024 {
		t.Fatalf("CoreServiceMemory = %d, want %d", gotMem, 12*1024*1024)
	}

	// Simulate an unexpected exit from the Core Service session.
	fake.session.once.Do(func() {
		fake.session.done <- ServiceExit{Code: 1, HasCode: true, LastError: "tun open failed"}
		close(fake.session.done)
	})

	select {
	case gotErr := <-errCh:
		if gotErr.ManagedByService || !strings.Contains(gotErr.LastError, "tun open failed") {
			t.Fatalf("unexpected CoreError info: %+v", gotErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for CoreError from service session exit")
	}

	// Start again and verify clean Stop transitions to CoreStopped.
	if err := mgr.Start(cfgFile); err != nil {
		t.Fatalf("second Start via Core Service: %v", err)
	}
	mgr.Stop()
	if after := mgr.Info(); after.Status != model.CoreStopped || after.ManagedByService || after.PID != 0 {
		t.Fatalf("unexpected CoreInfo after Stop: %+v", after)
	}

	mu.Lock()
	defer mu.Unlock()
	foundLog := false
	for _, entry := range logs {
		if strings.Contains(entry.Message, "service-managed sing-box started") {
			foundLog = true
			break
		}
	}
	if !foundLog {
		t.Fatalf("expected streamed log from service session, got %+v", logs)
	}
}
