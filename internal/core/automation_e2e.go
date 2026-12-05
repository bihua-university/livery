//go:build e2e

package core

import "os"

func init() {
	// Automated sessions attach to a mock controller, even when the host
	// has real core binaries or a Core Service installed.
	if os.Getenv("MYGO_AUTOMATION") != "" {
		disableLocalBinaries = true
		disableHostService = true
	}
}
