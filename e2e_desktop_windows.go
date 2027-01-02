//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	e2eUser32         = windows.NewLazySystemDLL("user32.dll")
	e2eCreateDesktopW = e2eUser32.NewProc("CreateDesktopW")
	e2eCloseDesktop   = e2eUser32.NewProc("CloseDesktop")
)

const e2eDesktopAccess = 0x01FF

type e2eDesktop struct {
	name   string
	handle uintptr
}

// newE2EDesktop creates a hidden Win32 desktop so E2E windows never appear on
// or steal focus from the user's primary desktop.
func newE2EDesktop() (*e2eDesktop, error) {
	name := fmt.Sprintf("livery-e2e-%d-%d", os.Getpid(), time.Now().UnixNano())
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, _, callErr := e2eCreateDesktopW.Call(uintptr(unsafe.Pointer(namePtr)), 0, 0, 0, e2eDesktopAccess, 0)
	if h == 0 {
		return nil, fmt.Errorf("CreateDesktopW(%s): %w", name, callErr)
	}
	return &e2eDesktop{name: name, handle: h}, nil
}

func (d *e2eDesktop) Close() error {
	if d == nil || d.handle == 0 {
		return nil
	}
	r, _, err := e2eCloseDesktop.Call(d.handle)
	d.handle = 0
	if r == 0 {
		return err
	}
	return nil
}

type e2eProcess struct {
	path   string
	env    []string
	handle windows.Handle
}

func startE2EProcess(desktop *e2eDesktop, binPath string, env []string, args ...string) (*e2eProcess, error) {
	var cmdLine strings.Builder
	cmdLine.WriteString(syscall.EscapeArg(binPath))
	for _, arg := range args {
		cmdLine.WriteByte(' ')
		cmdLine.WriteString(syscall.EscapeArg(arg))
	}
	exePtr, err := windows.UTF16PtrFromString(binPath)
	if err != nil {
		return nil, err
	}
	cmdPtr, err := windows.UTF16PtrFromString(cmdLine.String())
	if err != nil {
		return nil, err
	}
	deskPtr, err := windows.UTF16PtrFromString(desktop.name)
	if err != nil {
		return nil, err
	}
	envUTF16, err := buildWindowsEnvBlock(env)
	if err != nil {
		return nil, err
	}

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop = deskPtr
	si.Flags = windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_SHOWNOACTIVATE

	var pi windows.ProcessInformation
	if err := windows.CreateProcess(
		exePtr, cmdPtr, nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT, &envUTF16[0], nil, &si, &pi,
	); err != nil {
		return nil, err
	}
	_ = windows.CloseHandle(pi.Thread)
	return &e2eProcess{path: binPath, env: env, handle: pi.Process}, nil
}

// buildWindowsEnvBlock deduplicates environment entries case-insensitively (last value wins,
// matching Go's os/exec behavior on Windows), sorts keys, and encodes a double-NUL UTF-16 block.
func buildWindowsEnvBlock(env []string) ([]uint16, error) {
	dedup := make([]string, 0, len(env))
	byKey := make(map[string]int, len(env))
	for _, kv := range env {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToUpper(kv[:eq])
		if idx, ok := byKey[key]; ok {
			dedup[idx] = kv
			continue
		}
		byKey[key] = len(dedup)
		dedup = append(dedup, kv)
	}
	slices.SortFunc(dedup, func(a, b string) int {
		ka, _, _ := strings.Cut(a, "=")
		kb, _, _ := strings.Cut(b, "=")
		return strings.Compare(strings.ToUpper(ka), strings.ToUpper(kb))
	})

	var block []uint16
	for _, kv := range dedup {
		u, err := syscall.UTF16FromString(kv)
		if err != nil {
			return nil, err
		}
		block = append(block, u...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	block = append(block, 0)
	return block, nil
}

func (p *e2eProcess) Kill() error {
	if p == nil || p.handle == 0 {
		return nil
	}
	return windows.TerminateProcess(p.handle, 1)
}

func (p *e2eProcess) Wait() error {
	if p == nil || p.handle == 0 {
		return nil
	}
	defer func() {
		_ = windows.CloseHandle(p.handle)
		p.handle = 0
	}()
	if _, err := windows.WaitForSingleObject(p.handle, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.handle, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("exit status %d", code)
	}
	return nil
}

func runE2EProcess(ctx context.Context, desktop *e2eDesktop, binPath string, env []string, args ...string) error {
	proc, err := startE2EProcess(desktop, binPath, env, args...)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- proc.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = proc.Kill()
		<-done
		return ctx.Err()
	}
}
