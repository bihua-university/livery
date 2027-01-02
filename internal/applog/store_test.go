package applog

import (
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/model"
)

func TestStoreTailFilterAndRotate(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()

	for i := range 20 {
		lvl := "info"
		if i%5 == 0 {
			lvl = "error"
		}
		st.Append(model.LogEntry{
			Time:    time.Now(),
			Level:   lvl,
			Source:  "mihomo",
			Message: fmt.Sprintf("line-%02d", i),
		})
	}

	tail, err := st.Tail(5, "", "")
	if err != nil {
		t.Fatalf("Tail: %v", err)
	}
	if len(tail) != 5 || tail[0].Message != "line-15" || tail[4].Message != "line-19" {
		t.Fatalf("unexpected tail: %+v", tail)
	}

	errs, err := st.Tail(10, "error", "")
	if err != nil {
		t.Fatalf("Tail error: %v", err)
	}
	if len(errs) != 4 {
		t.Fatalf("expected 4 error lines, got %d", len(errs))
	}

	if err := st.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	empty, err := st.Tail(10, "", "")
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty after Clear, got %+v (err=%v)", empty, err)
	}
}

func TestStoreRotationConcurrentTailAndReopenRecovery(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer st.Close()
	st.maxBytes = 256

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 80 {
			st.Append(model.LogEntry{
				Time:    time.Now(),
				Level:   "info",
				Source:  "mihomo",
				Message: fmt.Sprintf("rotate-line-%03d", i),
			})
		}
		close(stop)
	}()
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if _, err := st.Tail(20, "", ""); err != nil {
						t.Errorf("concurrent Tail failed during rotation: %v", err)
						return
					}
				}
			}
		}()
	}
	wg.Wait()

	if _, err := os.Stat(st.Path() + ".1"); err != nil {
		t.Fatalf("expected rotated backup file %s.1 to exist: %v", st.Path(), err)
	}

	// Simulate a transient nil handle (e.g. reopen failure) and confirm Append recovers.
	st.mu.Lock()
	_ = st.file.Close()
	st.file = nil
	st.mu.Unlock()

	st.Append(model.LogEntry{
		Time:    time.Now(),
		Level:   "warn",
		Source:  "app",
		Message: "recovered-after-nil-handle",
	})
	tail, err := st.Tail(10, "", "recovered-after-nil-handle")
	if err != nil || len(tail) != 1 {
		t.Fatalf("expected Append to reopen file and persist log, got %+v err=%v", tail, err)
	}
}
