package app

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
)

// serviceState holds elevated Core Service status and single-flight operation guards.
type serviceState struct {
	ServiceInfo              model.ServiceInfo
	ServiceBusy              bool
	serviceOpBusy            atomic.Bool
	tunPendingServiceRestore atomic.Bool
}

const serviceOpTimeout = 45 * time.Second

// SetTUNMode toggles TUN mode. On Windows, enabling TUN while unprivileged and without a
// running Core Service immediately prompts UAC to install or start the service; canceling
// keeps TUN off so no half-enabled state is persisted.
func (a *App) SetTUNMode(enable bool) {
	a.tunPendingServiceRestore.Store(false)
	if !enable {
		s := a.PM.Settings()
		s.TUNEnabled = false
		_ = a.PM.SaveSettings(s)
		a.SettingsData.TUNEnabled = false
		a.RefreshEffectiveFollowSettings()
		a.RefreshTray()
		if a.CoreInfo.Status == model.CoreRunning {
			go a.RestartCore()
		}
		return
	}

	if core.IsElevated() {
		a.enableTUNAndRestart("")
		return
	}

	if a.ServiceInfo.State == model.ServiceUnsupported {
		a.UpdateUI(func() {
			a.Notify(a.Tr("提示：TUN 模式需要管理员/Root（或 CAP_NET_ADMIN）权限", "Note: TUN mode requires root (or CAP_NET_ADMIN) privileges"))
		})
		a.enableTUNAndRestart("")
		return
	}

	if !a.serviceOpBusy.CompareAndSwap(false, true) {
		return
	}
	a.UpdateUI(func() {
		a.ServiceBusy = true
	})

	go func() {
		defer func() {
			a.serviceOpBusy.Store(false)
			a.UpdateUI(func() {
				a.ServiceBusy = false
				if a.onTrayRefresh != nil {
					a.onTrayRefresh()
				}
			})
		}()

		svc := a.CM.InspectService()
		justPrepared := false
		if svc.State != model.ServiceRunning {
			ctx, cancel := context.WithTimeout(context.Background(), serviceOpTimeout)
			var err error
			if svc.State == model.ServiceStopped {
				err = a.CM.StartService(ctx)
			} else {
				err = a.CM.InstallService(ctx)
			}
			cancel()
			svc = a.CM.InspectService()
			if err != nil || svc.State != model.ServiceRunning {
				msg := a.formatServiceError(err, true)
				a.LogApp("warning", "TUN activation did not complete: "+msg)
				a.UpdateUI(func() {
					a.ServiceInfo = svc
					a.SettingsData.TUNEnabled = false
					a.Notify(msg)
				})
				return
			}
			justPrepared = true
		}

		a.UpdateUI(func() {
			a.ServiceInfo = svc
		})
		toast := ""
		if justPrepared {
			toast = a.Tr("提权服务已就绪，已开启 TUN 模式", "Core Service ready; TUN mode enabled")
		}
		a.enableTUNAndRestart(toast)
	}()
}

func (a *App) enableTUNAndRestart(toast string) {
	s := a.PM.Settings()
	s.TUNEnabled = true
	_ = a.PM.SaveSettings(s)
	wasRunning := a.CM.Info().Status == model.CoreRunning
	a.UpdateUI(func() {
		a.SettingsData.TUNEnabled = true
		a.RefreshEffectiveFollowSettings()
		if toast != "" {
			a.Notify(toast)
		}
		if a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})
	if wasRunning {
		go a.RestartCore()
	}
}

// reconcileTUNServiceOnStartup reconciles host-local startup state (including Windows Core Service TUN readiness).
func (a *App) reconcileTUNServiceOnStartup() {
	a.reconcileHostLocalStateOnStartup()
}

// RefreshServiceInfo updates ServiceInfo asynchronously from the platform Core Service backend.
func (a *App) RefreshServiceInfo() {
	go func() {
		svc := a.CM.InspectService()
		a.UpdateUI(func() {
			a.ServiceInfo = svc
		})
	}()
}

// InstallCoreService installs, upgrades, or reinstalls and starts the Windows Core Service via UAC.
func (a *App) InstallCoreService() {
	if !a.serviceOpBusy.CompareAndSwap(false, true) {
		return
	}
	a.UpdateUI(func() {
		a.ServiceBusy = true
	})

	go func() {
		defer func() {
			a.serviceOpBusy.Store(false)
			a.UpdateUI(func() {
				a.ServiceBusy = false
			})
		}()

		info := a.CM.Info()
		wasManagedRunning := info.Status == model.CoreRunning && !info.External

		ctx, cancel := context.WithTimeout(context.Background(), serviceOpTimeout)
		err := a.CM.InstallService(ctx)
		cancel()
		svc := a.CM.InspectService()

		if err != nil || svc.State != model.ServiceRunning {
			msg := a.formatServiceError(err, false)
			a.LogApp("warning", "Core Service install failed: "+msg)
			a.UpdateUI(func() {
				a.ServiceInfo = svc
				a.Notify(msg)
			})
			return
		}

		restoreTUN := a.tunPendingServiceRestore.Swap(false)
		if restoreTUN {
			s := a.PM.Settings()
			s.TUNEnabled = true
			_ = a.PM.SaveSettings(s)
		}

		a.LogApp("info", "Core Service installed and running")
		a.UpdateUI(func() {
			a.ServiceInfo = svc
			if restoreTUN {
				a.SettingsData.TUNEnabled = true
				a.RefreshEffectiveFollowSettings()
				a.Notify(a.Tr("提权服务已就绪，已自动恢复 TUN 模式", "Core Service is ready; TUN mode restored"))
			} else {
				a.Notify(a.Tr("提权服务已就绪", "Core Service is ready"))
			}
			if a.onTrayRefresh != nil {
				a.onTrayRefresh()
			}
		})
		if wasManagedRunning && !a.shuttingDown.Load() {
			a.resumeManagedCore()
		}
	}()
}

// StartCoreService starts an already-installed Windows Core Service via UAC.
func (a *App) StartCoreService() {
	if !a.serviceOpBusy.CompareAndSwap(false, true) {
		return
	}
	a.UpdateUI(func() {
		a.ServiceBusy = true
	})

	go func() {
		defer func() {
			a.serviceOpBusy.Store(false)
			a.UpdateUI(func() {
				a.ServiceBusy = false
			})
		}()

		info := a.CM.Info()
		wasManagedRunning := info.Status == model.CoreRunning && !info.External

		ctx, cancel := context.WithTimeout(context.Background(), serviceOpTimeout)
		err := a.CM.StartService(ctx)
		cancel()
		svc := a.CM.InspectService()

		if err != nil || svc.State != model.ServiceRunning {
			msg := a.formatServiceError(err, false)
			a.LogApp("warning", "Core Service start failed: "+msg)
			a.UpdateUI(func() {
				a.ServiceInfo = svc
				a.Notify(msg)
			})
			return
		}

		restoreTUN := a.tunPendingServiceRestore.Swap(false)
		if restoreTUN {
			s := a.PM.Settings()
			s.TUNEnabled = true
			_ = a.PM.SaveSettings(s)
		}

		a.LogApp("info", "Core Service started")
		a.UpdateUI(func() {
			a.ServiceInfo = svc
			if restoreTUN {
				a.SettingsData.TUNEnabled = true
				a.RefreshEffectiveFollowSettings()
				a.Notify(a.Tr("提权服务已启动，已自动恢复 TUN 模式", "Core Service started; TUN mode restored"))
			} else {
				a.Notify(a.Tr("提权服务已启动", "Core Service started"))
			}
			if a.onTrayRefresh != nil {
				a.onTrayRefresh()
			}
		})
		if wasManagedRunning && !a.shuttingDown.Load() {
			a.resumeManagedCore()
		}
	}()
}

// UninstallCoreService stops and removes the Windows Core Service via UAC, turning off TUN
// if no elevated privileges remain.
func (a *App) UninstallCoreService() {
	if !a.serviceOpBusy.CompareAndSwap(false, true) {
		return
	}
	a.UpdateUI(func() {
		a.ServiceBusy = true
	})

	go func() {
		defer func() {
			a.serviceOpBusy.Store(false)
			a.UpdateUI(func() {
				a.ServiceBusy = false
				if a.onTrayRefresh != nil {
					a.onTrayRefresh()
				}
			})
		}()

		info := a.CM.Info()
		wasManagedRunning := info.Status == model.CoreRunning && !info.External

		ctx, cancel := context.WithTimeout(context.Background(), serviceOpTimeout)
		err := a.CM.UninstallService(ctx)
		cancel()
		svc := a.CM.InspectService()

		if err != nil {
			msg := a.formatServiceError(err, false)
			a.LogApp("warning", "Core Service uninstall failed: "+msg)
			a.UpdateUI(func() {
				a.ServiceInfo = svc
				a.Notify(msg)
			})
			return
		}

		a.tunPendingServiceRestore.Store(false)
		tunReset := false
		s := a.PM.Settings()
		if s.TUNEnabled && !core.IsElevated() {
			s.TUNEnabled = false
			_ = a.PM.SaveSettings(s)
			tunReset = true
		}

		a.LogApp("info", "Core Service uninstalled")
		a.UpdateUI(func() {
			a.ServiceInfo = svc
			if tunReset {
				a.SettingsData.TUNEnabled = false
				a.RefreshEffectiveFollowSettings()
				a.Notify(a.Tr("提权服务已卸载，已自动关闭 TUN 模式", "Core Service uninstalled; TUN mode was turned off"))
			} else {
				a.Notify(a.Tr("提权服务已卸载", "Core Service uninstalled"))
			}
		})
		if wasManagedRunning && !a.shuttingDown.Load() {
			a.resumeManagedCore()
		}
	}()
}

func (a *App) resumeManagedCore() {
	if a.CM.Info().Status == model.CoreRunning {
		a.RestartCore()
	} else {
		a.StartCore()
	}
}

func (a *App) sampleCoreMemory(info model.CoreInfo, apiPort int) int64 {
	if info.ManagedByService {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		mem := a.CM.CoreServiceMemory(ctx)
		cancel()
		if mem > 0 {
			return mem
		}
	}
	return sampleCoreProcessMemory(info, apiPort)
}

func (a *App) formatServiceError(err error, forTUN bool) string {
	switch {
	case errors.Is(err, core.ErrElevationCanceled):
		if forTUN {
			return a.Tr("已取消管理员授权，TUN 模式未开启", "Administrator authorization canceled; TUN mode remains off")
		}
		return a.Tr("已取消管理员授权", "Administrator authorization canceled")
	case errors.Is(err, core.ErrServiceBinaryMissing):
		return a.Tr("未找到提权服务程序 (livery-service.exe)", "Core Service binary (livery-service.exe) not found")
	case err != nil:
		return a.Tr("提权服务操作失败: ", "Core Service error: ") + err.Error()
	default:
		if forTUN {
			return a.Tr("提权服务未就绪，TUN 模式未开启", "Core Service is not running; TUN mode remains off")
		}
		return a.Tr("提权服务未处于运行状态", "Core Service is not running")
	}
}
