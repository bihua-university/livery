package core

import (
	"context"
	"errors"
	"strings"

	"github.com/bihua-university/livery/internal/model"
)

const (
	// ServiceProtocolVersion is the NDJSON protocol version spoken with livery-service.exe.
	ServiceProtocolVersion = 1
	// ServiceName is the Windows SCM registration name for Livery's Core Service.
	ServiceName = "LiveryService"
	// ServicePipeName is the local Windows Named Pipe path served by livery-service.exe.
	ServicePipeName = `\\.\pipe\livery-core-service`
)

var (
	// ErrElevationCanceled is returned when the user dismisses or denies a Windows UAC prompt.
	ErrElevationCanceled = errors.New("administrator authorization was canceled")
	// ErrServiceBinaryMissing is returned when the bundled livery-service.exe cannot be located.
	ErrServiceBinaryMissing = errors.New("livery-service.exe was not found")
	// ErrServiceUnsupported is returned on platforms without a Core Service backend.
	ErrServiceUnsupported = errors.New("core service is only supported on Windows")
)

var disableHostService bool // Set only by the E2E automation build.

// ServiceStartRequest carries the validated core execution target sent to the Core Service.
type ServiceStartRequest struct {
	CoreType   model.CoreType
	BinaryPath string
	ConfigPath string
	WorkDir    string
}

// ServiceExit describes how a service-managed core session terminated.
type ServiceExit struct {
	Code      int
	HasCode   bool
	Stopped   bool
	LastError string
}

// ServiceSession represents one active core execution owned by the Core Service.
type ServiceSession interface {
	PID() int
	Wait() ServiceExit
	Stop() error
}

// ServiceBackend abstracts the OS Core Service lifecycle and IPC transport for testability.
type ServiceBackend interface {
	Inspect() model.ServiceInfo
	Install(ctx context.Context) error
	Start(ctx context.Context) error
	Uninstall(ctx context.Context) error
	StartCore(ctx context.Context, req ServiceStartRequest, onLog func(stream, line string)) (ServiceSession, error)
	StopCore(ctx context.Context) error
	CoreMemory(ctx context.Context) int64
}

func serviceVersionsDiffer(running, bundled string) bool {
	r := strings.TrimPrefix(strings.TrimSpace(running), "v")
	b := strings.TrimPrefix(strings.TrimSpace(bundled), "v")
	return r != "" && b != "" && r != b
}
