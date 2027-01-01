//go:build e2e

package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/bihua-university/livery/internal/netdiag"
	"github.com/bihua-university/livery/internal/sysproxy"
)

func init() {
	if os.Getenv("MYGO_AUTOMATION") == "" {
		return
	}
	// Automated sessions stay off the network: the exit map draws them with this device's
	// place unknown, and exits where their names say, rather than measuring either.
	disableLocating = true

	// The network diagnosis probes what the test serves, reads the OS proxy from a file the test
	// writes, and saves reports without a dialog, which automation cannot drive.
	if dir := strings.TrimSpace(os.Getenv("LIVERY_E2E_DIAG_REPORT_DIR")); dir != "" {
		diagReportPath = func(_ *App, name string) (string, error) { return filepath.Join(dir, name), nil }
	}
	realDiagEnv := diagEnv
	diagEnv = func() netdiag.Env {
		env := realDiagEnv()
		if v := strings.TrimSpace(os.Getenv("LIVERY_E2E_DIAG_PROBES")); v != "" {
			env.ProbeAddrs = strings.Split(v, ",")
		}
		if v := strings.TrimSpace(os.Getenv("LIVERY_E2E_DIAG_DNS_HOSTS")); v != "" {
			env.DNSHosts = strings.Split(v, ",")
		}
		if file := strings.TrimSpace(os.Getenv("LIVERY_E2E_SYSPROXY_FILE")); file != "" {
			env.SystemProxy = func() (sysproxy.Status, error) {
				var st sysproxy.Status
				b, err := os.ReadFile(file)
				if err != nil {
					return st, errors.New("system proxy is not readable in this session")
				}
				return st, json.Unmarshal(b, &st)
			}
		}
		return env
	}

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
