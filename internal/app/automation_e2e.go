//go:build e2e

package app

import "os"

func init() {
	// Automated sessions stay off the network: the exit map draws them with this device's
	// place unknown, and exits where their names say, rather than measuring either.
	disableLocating = os.Getenv("MYGO_AUTOMATION") != ""
}
