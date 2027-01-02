//go:build !windows

package uwploopback

import "context"

// Supported reports whether UWP loopback exemption management is available on this OS.
func Supported() bool { return false }

// IsElevated reports whether the current process holds Administrator privileges.
func IsElevated() bool { return false }

// List returns ErrUnsupported on non-Windows platforms.
func List() ([]AppContainer, error) { return nil, ErrUnsupported }

// Apply returns ErrUnsupported on non-Windows platforms.
func Apply(context.Context, Changes) error { return ErrUnsupported }

// HandleElevatedCLI is a no-op on non-Windows platforms.
func HandleElevatedCLI([]string) (bool, int) { return false, 0 }
