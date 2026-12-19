//go:build e2e

package app

import (
	"errors"
	"os"
	"strings"
	"sync"
)

func init() {
	if os.Getenv("MYGO_AUTOMATION") == "" {
		return
	}
	// Automated sessions stay off the network: the exit map draws them with this device's
	// place unknown, and exits where their names say, rather than measuring either.
	disableLocating = true

	// Isolate launch-at-login from the host OS registry/autostart files during E2E runs.
	var mu sync.Mutex
	enabled := strings.EqualFold(strings.TrimSpace(os.Getenv("LIVERY_E2E_LOGIN_INITIAL")), "true")
	failEnable := strings.TrimSpace(os.Getenv("LIVERY_E2E_LOGIN_FAIL")) == "1"
	stateFile := strings.TrimSpace(os.Getenv("LIVERY_E2E_LOGIN_STATE_FILE"))

	defaultLoginHooksFn = func() LoginHooks {
		return LoginHooks{
			OpenAtLogin: func() bool {
				mu.Lock()
				defer mu.Unlock()
				return enabled
			},
			SetOpenAtLogin: func(on bool) error {
				mu.Lock()
				defer mu.Unlock()
				if on && failEnable {
					return errors.New("simulated OS login registration failure")
				}
				enabled = on
				if stateFile != "" {
					val := "false\n"
					if on {
						val = "true\n"
					}
					_ = os.WriteFile(stateFile, []byte(val), 0o600)
				}
				return nil
			},
		}
	}
}
