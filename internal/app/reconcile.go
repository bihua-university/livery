package app

import (
	"os"
	"os/exec"
	"strings"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
)

// LoginHooks abstracts OS launch-at-login inspection and registration for production and test runs.
type LoginHooks struct {
	OpenAtLogin    func() bool
	SetOpenAtLogin func(bool) error
}

var defaultLoginHooksFn func() LoginHooks

// SetLoginHooks registers the OS launch-at-login callbacks.
func (a *App) SetLoginHooks(h LoginHooks) {
	a.loginHooksMu.Lock()
	a.loginHooks = h
	a.loginHooksMu.Unlock()
}

func (a *App) getLoginHooks() LoginHooks {
	a.loginHooksMu.Lock()
	h := a.loginHooks
	a.loginHooksMu.Unlock()
	if h.OpenAtLogin == nil && h.SetOpenAtLogin == nil && defaultLoginHooksFn != nil {
		return defaultLoginHooksFn()
	}
	return h
}

// SetLaunchAtLogin updates the OS login startup registration and persists LaunchAtLogin.
// On failure, LaunchAtLogin reverts to its previously persisted value and notifies the user.
func (a *App) SetLaunchAtLogin(enable bool) {
	hooks := a.getLoginHooks()
	if hooks.SetOpenAtLogin != nil {
		if err := hooks.SetOpenAtLogin(enable); err != nil {
			prev := a.PM.Settings().LaunchAtLogin
			a.SettingsData.LaunchAtLogin = prev
			a.Notify(a.Tr("设置开机自启动失败: ", "Could not update Launch at Login: ") + err.Error())
			return
		}
	}
	a.SettingsData.LaunchAtLogin = enable
	if err := a.PM.SaveSettings(a.SettingsData); err != nil {
		a.Notify(err.Error())
	}
}

// reconcileHostLocalStateOnStartup reconciles host-local persisted settings against the current
// machine on cold startup:
//   - LaunchAtLogin: auto-restores OS startup registration when enabled in settings.json but absent
//     or pointing to another path; turns off and notifies only if OS registration fails.
//   - MihomoPath / GeoDataDir: resets invalid custom paths from another host back to default.
//   - ActiveProfileID: repairs a missing profile reference to the first available profile.
//   - TUNEnabled: turns off TUN on Windows when neither admin elevation nor a running Core Service
//     is available (Linux/macOS are left untouched to preserve CAP_NET_ADMIN setups).
func (a *App) reconcileHostLocalStateOnStartup() {
	svc := a.CM.InspectService()
	s := a.PM.Settings()

	var (
		dirty             bool
		loginReset        bool
		mihomoPathCleared bool
		geoDirCleared     bool
		profileFixed      bool
		tunDisabled       bool
		adjustedZH        []string
		adjustedEN        []string
	)

	// 1. Launch at Login auto-restore.
	if s.LaunchAtLogin {
		hooks := a.getLoginHooks()
		if hooks.OpenAtLogin != nil && hooks.SetOpenAtLogin != nil && !hooks.OpenAtLogin() {
			if err := hooks.SetOpenAtLogin(true); err != nil {
				s.LaunchAtLogin = false
				dirty = true
				loginReset = true
				a.LogApp("warning", "Failed to auto-restore launch at login; turned off: "+err.Error())
				adjustedZH = append(adjustedZH, "开机自启")
				adjustedEN = append(adjustedEN, "Launch at Login")
			} else {
				a.LogApp("info", "Auto-restored launch-at-login registration for this host")
			}
		}
	}

	// 2. Custom Mihomo binary path / directory existence check.
	if customPath := strings.TrimSpace(s.MihomoPath); customPath != "" && !hostPathExistsOrInPATH(customPath) {
		a.LogApp("warning", "Configured Mihomo path not found on this host; reset to default: "+customPath)
		s.MihomoPath = ""
		dirty = true
		mihomoPathCleared = true
		adjustedZH = append(adjustedZH, "核心路径")
		adjustedEN = append(adjustedEN, "Mihomo Path")
	}

	// 3. Custom GeoData directory existence check.
	if customGeo := strings.TrimSpace(s.GeoDataDir); customGeo != "" && !hostDirExists(customGeo) {
		a.LogApp("warning", "Configured GeoData directory not found on this host; reset to default: "+customGeo)
		s.GeoDataDir = ""
		dirty = true
		geoDirCleared = true
		adjustedZH = append(adjustedZH, "Geo 数据目录")
		adjustedEN = append(adjustedEN, "GeoData Directory")
	}

	// 4. ActiveProfileID validity check.
	if profiles := a.PM.Profiles(); len(profiles) > 0 {
		found := false
		for _, p := range profiles {
			if p.ID == s.ActiveProfileID {
				found = true
				break
			}
		}
		if !found {
			a.LogApp("warning", "Saved active profile ID was missing; switched to "+profiles[0].Name)
			s.ActiveProfileID = profiles[0].ID
			dirty = true
			profileFixed = true
		}
	}

	// 5. Windows TUN / Core Service readiness check.
	if s.TUNEnabled && !core.IsElevated() && svc.State != model.ServiceUnsupported && svc.State != model.ServiceRunning {
		s.TUNEnabled = false
		dirty = true
		tunDisabled = true
		if svc.State == model.ServiceOutdated || svc.State == model.ServiceStopped {
			a.tunPendingServiceRestore.Store(true)
		}
		if svc.State == model.ServiceOutdated {
			a.LogApp("warning", "Core Service requires an update; TUN mode was paused on startup until updated")
		} else {
			a.LogApp("warning", "Core Service is not running; TUN mode was turned off on startup")
		}
		adjustedZH = append(adjustedZH, "TUN 模式")
		adjustedEN = append(adjustedEN, "TUN Mode")
	}

	if dirty {
		_ = a.PM.SaveSettings(s)
	}

	var refreshedCore model.CoreInfo
	if mihomoPathCleared {
		refreshedCore = a.CM.RefreshBinaryInfo("")
	}
	var refreshedGeo []model.GeoFileStatus
	if geoDirCleared {
		a.CM.SetGeoDataDir("")
		refreshedGeo = core.InspectGeoFiles(s, a.PM.DataDir())
	}

	a.UpdateUI(func() {
		a.ServiceInfo = svc
		if loginReset {
			a.SettingsData.LaunchAtLogin = false
		}
		if mihomoPathCleared {
			a.SettingsData.MihomoPath = ""
			a.MihomoPathDraft = ""
			a.CoreInfo = refreshedCore
		}
		if geoDirCleared {
			a.SettingsData.GeoDataDir = ""
			a.GeoDataDirDraft = ""
			a.GeoFiles = refreshedGeo
		}
		if profileFixed {
			a.SettingsData.ActiveProfileID = s.ActiveProfileID
		}
		if tunDisabled {
			a.SettingsData.TUNEnabled = false
		}
		if profileFixed || tunDisabled {
			a.RefreshEffectiveFollowSettings()
		}
		if len(adjustedZH) == 1 && tunDisabled {
			switch svc.State {
			case model.ServiceOutdated:
				a.Notify(a.Tr("提权服务需更新，已暂时关闭 TUN 模式（更新服务后将自动恢复）", "Core Service requires an update; TUN mode paused until updated"))
			case model.ServiceStopped:
				a.Notify(a.Tr("提权服务未运行，已暂时关闭 TUN 模式（启动服务后将自动恢复）", "Core Service is stopped; TUN mode paused until started"))
			default:
				a.Notify(a.Tr("提权服务未安装，已自动关闭 TUN 模式", "Core Service is not installed; TUN mode was turned off"))
			}
		} else if len(adjustedZH) > 0 {
			a.Notify(a.Tr(
				"检测到本机环境变化，已同步调整："+strings.Join(adjustedZH, "、"),
				"Host environment changed; adjusted: "+strings.Join(adjustedEN, ", "),
			))
		}
		if dirty && a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})
}

func hostPathExistsOrInPATH(path string) bool {
	if _, err := os.Stat(path); err == nil {
		return true
	}
	if _, err := exec.LookPath(path); err == nil {
		return true
	}
	return false
}

func hostDirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
