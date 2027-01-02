//go:build windows

package uwploopback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	applyCLIFlag          = "--apply-uwp-loopback"
	errorFileFlag         = "--error-file"
	tempErrFilePrefix     = "livery-uwp-err-"
	seeMaskNoCloseProcess = 0x00000040
	swHide                = 0
	errorCancelled        = syscall.Errno(1223)
)

var (
	modFirewallAPI                     = windows.NewLazySystemDLL("firewallapi.dll")
	procNetworkIsolationEnumContainers = modFirewallAPI.NewProc("NetworkIsolationEnumAppContainers")
	procNetworkIsolationFreeContainers = modFirewallAPI.NewProc("NetworkIsolationFreeAppContainers")
	procNetworkIsolationGetConfig      = modFirewallAPI.NewProc("NetworkIsolationGetAppContainerConfig")
	procNetworkIsolationSetConfig      = modFirewallAPI.NewProc("NetworkIsolationSetAppContainerConfig")

	modShlwapi              = windows.NewLazySystemDLL("shlwapi.dll")
	procSHLoadIndirectStr   = modShlwapi.NewProc("SHLoadIndirectString")

	modKernel32         = windows.NewLazySystemDLL("kernel32.dll")
	procGetProcessHeap  = modKernel32.NewProc("GetProcessHeap")
	procHeapFree        = modKernel32.NewProc("HeapFree")

	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

// inetFirewallAcCapabilities mirrors INET_FIREWALL_AC_CAPABILITIES in netfw.h.
type inetFirewallAcCapabilities struct {
	Count        uint32
	Capabilities uintptr // PSID_AND_ATTRIBUTES
}

// inetFirewallAcBinaries mirrors INET_FIREWALL_AC_BINARIES in netfw.h.
type inetFirewallAcBinaries struct {
	Count    uint32
	Binaries uintptr // *LPWSTR
}

// inetFirewallAppContainer mirrors INET_FIREWALL_APP_CONTAINER in netfw.h.
type inetFirewallAppContainer struct {
	AppContainerSid  *windows.SID
	UserSid          *windows.SID
	AppContainerName *uint16
	DisplayName      *uint16
	Description      *uint16
	Capabilities     inetFirewallAcCapabilities
	Binaries         inetFirewallAcBinaries
	WorkingDirectory *uint16
	PackageFullName  *uint16
}

type shellExecuteInfoW struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

// Supported reports whether UWP loopback exemption management is available on Windows.
func Supported() bool { return true }

// IsElevated reports whether the current process holds an elevated Administrator token.
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// List enumerates installed AppContainers and marks those currently exempted from loopback isolation.
// Both underlying Windows Network Isolation read APIs succeed without Administrator privileges.
func List() ([]AppContainer, error) {
	exemptList, err := getExemptSIDs()
	if err != nil {
		return nil, fmt.Errorf("query loopback config: %w", err)
	}
	exemptSet := make(map[string]struct{}, len(exemptList))
	for _, sid := range exemptList {
		exemptSet[NormalizeSID(sid)] = struct{}{}
	}

	var count uint32
	var rawPtr *inetFirewallAppContainer
	ret, _, _ := procNetworkIsolationEnumContainers.Call(
		0, // skip NETISO_FLAG_FORCE_COMPUTE_BINARIES for fast enumeration
		uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&rawPtr)),
	)
	if ret != 0 {
		return nil, fmt.Errorf("enumerate app containers: %w", syscall.Errno(ret))
	}
	if rawPtr != nil {
		defer procNetworkIsolationFreeContainers.Call(uintptr(unsafe.Pointer(rawPtr)))
	}
	if count == 0 || rawPtr == nil {
		return nil, nil
	}

	raw := unsafe.Slice(rawPtr, int(count))
	bySID := make(map[string]AppContainer, len(raw))
	for i := range raw {
		ac := &raw[i]
		if ac.AppContainerSid == nil {
			continue
		}
		sid := NormalizeSID(ac.AppContainerSid.String())
		if sid == "" {
			continue
		}
		name := utf16PtrToString(ac.AppContainerName)
		resolvedDisplay := resolveIndirectString(ac.DisplayName)
		display := fallbackDisplayName(resolvedDisplay, name)
		desc := strings.TrimSpace(resolveIndirectString(ac.Description))
		if strings.HasPrefix(desc, "@") || strings.EqualFold(desc, display) {
			desc = ""
		}
		pkg := utf16PtrToString(ac.PackageFullName)
		_, isExempt := exemptSet[sid]

		item := AppContainer{
			SID:         sid,
			Name:        name,
			DisplayName: display,
			Description: desc,
			PackageName: pkg,
			Exempt:      isExempt,
		}
		if prev, exists := bySID[sid]; exists {
			// Prefer the entry with a friendlier resolved display name or package metadata.
			if (prev.DisplayName == prev.Name && item.DisplayName != item.Name) || (prev.PackageName == "" && item.PackageName != "") {
				bySID[sid] = item
			}
			continue
		}
		bySID[sid] = item
	}

	out := make([]AppContainer, 0, len(bySID))
	for _, item := range bySID {
		out = append(out, item)
	}
	sortContainers(out)
	return out, nil
}

// Apply updates the host's UWP loopback exemptions. When running elevated it calls
// NetworkIsolationSetAppContainerConfig directly; otherwise it requests a single UAC
// elevation of the current executable to apply the validated SID diff.
func Apply(ctx context.Context, changes Changes) error {
	if changes.Empty() {
		return nil
	}
	if err := validateChanges(changes); err != nil {
		return err
	}
	if IsElevated() {
		return ApplyDirect(changes)
	}
	return runElevatedApply(ctx, changes)
}

// ApplyDirect merges changes onto the live loopback exemption list and writes it via
// NetworkIsolationSetAppContainerConfig. Requires Administrator privileges.
func ApplyDirect(changes Changes) error {
	if changes.Empty() {
		return nil
	}
	if err := validateChanges(changes); err != nil {
		return err
	}
	existing, err := getExemptSIDs()
	if err != nil {
		return fmt.Errorf("read current loopback config: %w", err)
	}
	merged := MergeExemptSIDs(existing, changes)

	sids := make([]*windows.SID, 0, len(merged))
	attrs := make([]windows.SIDAndAttributes, 0, len(merged))
	for _, rawSID := range merged {
		parsed, err := windows.StringToSid(rawSID)
		if err != nil {
			return fmt.Errorf("parse SID %q: %w", rawSID, err)
		}
		sids = append(sids, parsed)
		attrs = append(attrs, windows.SIDAndAttributes{Sid: parsed})
	}

	var ptr uintptr
	if len(attrs) > 0 {
		ptr = uintptr(unsafe.Pointer(&attrs[0]))
	}
	ret, _, _ := procNetworkIsolationSetConfig.Call(
		uintptr(uint32(len(attrs))),
		ptr,
	)
	runtime.KeepAlive(sids)
	runtime.KeepAlive(attrs)
	if ret != 0 {
		return fmt.Errorf("set loopback config: %w", syscall.Errno(ret))
	}
	return nil
}

// HandleElevatedCLI checks os.Args for the internal elevated apply invocation and executes it
// before single-instance locking or GUI initialization.
func HandleElevatedCLI(args []string) (bool, int) {
	if len(args) < 3 || args[1] != applyCLIFlag {
		return false, 0
	}
	changesPath := args[2]
	var errPath string
	for i := 3; i < len(args)-1; i++ {
		if args[i] == errorFileFlag {
			errPath = args[i+1]
			break
		}
	}

	writeErr := func(err error) {
		if err == nil || !isSafeTempErrorPath(errPath) {
			return
		}
		f, openErr := os.OpenFile(errPath, os.O_WRONLY|os.O_TRUNC, 0o600)
		if openErr != nil {
			return
		}
		_, _ = f.WriteString(err.Error())
		_ = f.Close()
	}

	raw, err := os.ReadFile(changesPath)
	if err != nil {
		writeErr(fmt.Errorf("read loopback request: %w", err))
		return true, 1
	}
	var changes Changes
	if err := json.Unmarshal(raw, &changes); err != nil {
		writeErr(fmt.Errorf("decode loopback request: %w", err))
		return true, 1
	}
	if err := ApplyDirect(changes); err != nil {
		writeErr(err)
		return true, 1
	}
	return true, 0
}

func validateChanges(changes Changes) error {
	for _, sid := range changes.Add {
		if !IsAppContainerSID(sid) {
			return fmt.Errorf("invalid AppContainer SID %q", sid)
		}
		if _, err := windows.StringToSid(NormalizeSID(sid)); err != nil {
			return fmt.Errorf("invalid SID %q: %w", sid, err)
		}
	}
	for _, sid := range changes.Remove {
		if !IsAppContainerSID(sid) {
			return fmt.Errorf("invalid AppContainer SID %q", sid)
		}
		if _, err := windows.StringToSid(NormalizeSID(sid)); err != nil {
			return fmt.Errorf("invalid SID %q: %w", sid, err)
		}
	}
	return nil
}

func isSafeTempErrorPath(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	clean := filepath.Clean(p)
	tmpDir := filepath.Clean(os.TempDir())
	if !strings.EqualFold(filepath.Dir(clean), tmpDir) {
		return false
	}
	return strings.HasPrefix(strings.ToLower(filepath.Base(clean)), tempErrFilePrefix)
}

func getExemptSIDs() ([]string, error) {
	var count uint32
	var rawPtr *windows.SIDAndAttributes
	ret, _, _ := procNetworkIsolationGetConfig.Call(
		uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&rawPtr)),
	)
	if ret != 0 {
		return nil, syscall.Errno(ret)
	}
	if rawPtr == nil {
		return nil, nil
	}
	defer freeAppContainerConfig(count, rawPtr)

	if count == 0 {
		return nil, nil
	}
	entries := unsafe.Slice(rawPtr, int(count))
	out := make([]string, 0, len(entries))
	for i := range entries {
		if entries[i].Sid == nil {
			continue
		}
		if s := NormalizeSID(entries[i].Sid.String()); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

func freeAppContainerConfig(count uint32, rawPtr *windows.SIDAndAttributes) {
	if rawPtr == nil {
		return
	}
	heap, _, _ := procGetProcessHeap.Call()
	if heap == 0 {
		return
	}
	if count > 0 {
		entries := unsafe.Slice(rawPtr, int(count))
		for i := range entries {
			if entries[i].Sid != nil {
				_, _, _ = procHeapFree.Call(heap, 0, uintptr(unsafe.Pointer(entries[i].Sid)))
			}
		}
	}
	_, _, _ = procHeapFree.Call(heap, 0, uintptr(unsafe.Pointer(rawPtr)))
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	return windows.UTF16PtrToString(p)
}

func resolveIndirectString(p *uint16) string {
	raw := utf16PtrToString(p)
	if raw == "" || !strings.HasPrefix(raw, "@") {
		return raw
	}
	var buf [512]uint16
	hr, _, _ := procSHLoadIndirectStr.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0,
	)
	if hr != 0 {
		return raw
	}
	if resolved := windows.UTF16ToString(buf[:]); resolved != "" {
		return resolved
	}
	return raw
}

func runElevatedApply(ctx context.Context, changes Changes) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}

	reqFile, err := os.CreateTemp("", "livery-uwp-req-*.json")
	if err != nil {
		return err
	}
	reqPath := reqFile.Name()
	defer os.Remove(reqPath)

	payload, err := json.Marshal(changes)
	if err != nil {
		_ = reqFile.Close()
		return err
	}
	if _, err := reqFile.Write(payload); err != nil {
		_ = reqFile.Close()
		return err
	}
	if err := reqFile.Close(); err != nil {
		return err
	}

	errFile, err := os.CreateTemp("", tempErrFilePrefix+"*.txt")
	if err != nil {
		return err
	}
	errPath := errFile.Name()
	_ = errFile.Close()
	defer os.Remove(errPath)

	params := fmt.Sprintf(`%s "%s" %s "%s"`, applyCLIFlag, reqPath, errorFileFlag, errPath)
	verbPtr, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	paramsPtr, err := syscall.UTF16PtrFromString(params)
	if err != nil {
		return err
	}

	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramsPtr,
		nShow:        swHide,
	}
	ok, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if ok == 0 {
		if errors.Is(callErr, errorCancelled) {
			return ErrCanceled
		}
		return fmt.Errorf("elevation failed: %w", callErr)
	}
	if sei.hProcess == 0 {
		return nil
	}
	defer windows.CloseHandle(sei.hProcess)

	for {
		st, wErr := windows.WaitForSingleObject(sei.hProcess, 100)
		if st == windows.WAIT_OBJECT_0 {
			break
		}
		if st == uint32(windows.WAIT_TIMEOUT) {
			if err := ctx.Err(); err != nil {
				return err
			}
			continue
		}
		if wErr != nil {
			return wErr
		}
		return fmt.Errorf("unexpected wait status %d waiting for elevated loopback helper", st)
	}

	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
		return err
	}
	if exitCode == 0 {
		return nil
	}
	if raw, readErr := os.ReadFile(errPath); readErr == nil {
		if msg := strings.TrimSpace(string(raw)); msg != "" {
			return errors.New(msg)
		}
	}
	return fmt.Errorf("elevated loopback helper exited with code %d", exitCode)
}
