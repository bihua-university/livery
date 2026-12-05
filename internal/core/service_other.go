//go:build !windows

package core

import (
	"context"

	"github.com/bihua-university/livery/internal/model"
)

type noopServiceBackend struct{}

func defaultServiceBackend() ServiceBackend { return noopServiceBackend{} }

func (noopServiceBackend) Inspect() model.ServiceInfo {
	return model.ServiceInfo{State: model.ServiceUnsupported}
}

func (noopServiceBackend) Install(context.Context) error   { return ErrServiceUnsupported }
func (noopServiceBackend) Start(context.Context) error     { return ErrServiceUnsupported }
func (noopServiceBackend) Uninstall(context.Context) error { return ErrServiceUnsupported }
func (noopServiceBackend) StartCore(context.Context, ServiceStartRequest, func(string, string)) (ServiceSession, error) {
	return nil, ErrServiceUnsupported
}
func (noopServiceBackend) StopCore(context.Context) error  { return nil }
func (noopServiceBackend) CoreMemory(context.Context) int64 { return 0 }
