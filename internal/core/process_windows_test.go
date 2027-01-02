//go:build windows

package core

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestReplaceBinaryOfRunningProgram(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	image, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	dest, next := filepath.Join(dir, "mihomo.exe"), filepath.Join(dir, "mihomo.exe.tmp")
	if err := os.WriteFile(dest, image, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(dest, "-d")
	cmd.Env = append(os.Environ(), "LIVERY_TEST_HELPER=1", "LIVERY_TEST_MODE_FILE=")
	configureCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper core: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	if err := os.Rename(next, dest); err == nil {
		t.Fatal("expected Windows to refuse overwriting a running program")
	}
	if err := replaceBinary(next, dest); err != nil {
		t.Fatalf("replaceBinary: %v", err)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "new" {
		t.Fatalf("destination holds %d bytes, %v, want the new binary", len(got), err)
	}

	aside := func() int {
		found, _ := filepath.Glob(filepath.Join(dir, "*"+replacedBinaryMark+"*"))
		return len(found)
	}
	RemoveReplacedBinaries(dest)
	if aside() != 1 {
		t.Fatal("the running binary should stay until it stops")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	for deadline := time.Now().Add(3 * time.Second); aside() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the old binary should go once it stopped")
		}
		RemoveReplacedBinaries(dest)
	}
}

func TestWindowsProcessGuardKillsChildOnJobClose(t *testing.T) {
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		if got := unsafe.Sizeof(jobObjectExtendedLimitInformation{}); got != 144 {
			t.Fatalf("expected JOBOBJECT_EXTENDED_LIMIT_INFORMATION size 144 on 64-bit Windows, got %d", got)
		}
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cmd := exec.Command(exe, "-d")
	cmd.Env = append(os.Environ(), "LIVERY_TEST_HELPER=1", "LIVERY_TEST_MODE_FILE=")
	configureCommand(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper child: %v", err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()

	readyCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		if sc.Scan() {
			readyCh <- sc.Text()
		}
		close(readyCh)
	}()
	select {
	case line, ok := <-readyCh:
		if !ok || !strings.Contains(line, "mihomo started") {
			t.Fatalf("helper child did not report startup, got %q (ok=%v)", line, ok)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for helper child startup output")
	}

	guard := attachProcessGuard(cmd)
	if guard == nil {
		t.Fatal("expected non-nil Windows Job Object processGuard")
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	// Confirm the child stays alive before closing the Job Object handle.
	select {
	case err := <-waitCh:
		t.Fatalf("helper child exited prematurely before guard.Close(): %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	// Closing the job handle without explicitly calling Process.Kill simulates
	// the OS closing Livery's handles on crash, Task Manager kill, or updater exit.
	guard.Close()

	select {
	case <-waitCh:
		// Child was immediately terminated by Windows kernel via JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE.
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Windows Job Object to terminate child process on job close")
	}
}
