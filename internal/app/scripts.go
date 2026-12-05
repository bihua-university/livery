package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"

	"github.com/bihua-university/livery/internal/clashapi"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

// EditorKind distinguishes what buffer is currently loaded in editorModal.
type EditorKind uint8

const (
	EditorNone EditorKind = iota
	EditorProfile
	EditorRuntime
	EditorGlobalScript
	EditorProfileScript
)

// OpenGlobalScriptEditor loads the managed Global Script into the shared code editor modal.
func (a *App) OpenGlobalScriptEditor() {
	src, err := a.PM.ReadGlobalScript()
	if err != nil {
		a.Notify(err.Error())
		return
	}
	if strings.TrimSpace(src) == "" {
		src = profile.DefaultScriptTemplate
	}
	buf := editor.NewBuffer(src)
	buf.SetLanguage(editor.LanguageFor("global_script.js"))
	a.EditorKind = EditorGlobalScript
	a.EditingProfileID = ""
	a.EditorTitle = a.Tr("编辑全局扩展脚本 (JS)", "Edit Global Script (JS)")
	a.EditorReadOnly = false
	a.EditorScriptEnabled = a.SettingsData.GlobalScriptEnabled
	a.EditorError = ""
	a.EditorState = &editor.State{Buffer: buf}
	a.ShowEditorModal = true
}

// OpenProfileScriptEditor loads a profile's managed Profile Script into the shared code editor modal.
func (a *App) OpenProfileScriptEditor(id string) {
	prof, ok := a.FindProfile(id)
	if !ok {
		return
	}
	src, err := a.PM.ReadProfileScript(id)
	if err != nil {
		a.Notify(err.Error())
		return
	}
	if strings.TrimSpace(src) == "" {
		src = profile.DefaultScriptTemplate
	}
	buf := editor.NewBuffer(src)
	buf.SetLanguage(editor.LanguageFor("profile_script.js"))
	a.EditorKind = EditorProfileScript
	a.EditingProfileID = id
	a.EditorTitle = a.Tr("编辑扩展脚本: ", "Edit Profile Script: ") + prof.Name
	a.EditorReadOnly = false
	a.EditorScriptEnabled = prof.ScriptEnabled
	a.EditorError = ""
	a.EditorState = &editor.State{Buffer: buf}
	a.ShowEditorModal = true
}

// ImportScriptFileIntoEditor opens a file picker and loads the chosen .js file into the active editor buffer.
func (a *App) ImportScriptFileIntoEditor() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: a.win,
		Title:  a.Tr("选择 JavaScript 扩展脚本", "Select JavaScript Extension Script"),
		Filters: []mygo.FileFilter{
			{Name: "JavaScript", Extensions: []string{"js"}},
		},
	})
	if err != nil || len(paths) == 0 {
		return
	}
	a.LoadScriptFileIntoEditor(paths[0])
}

// LoadScriptFileIntoEditor copies a local .js file's text into the open script editor buffer without saving it yet.
func (a *App) LoadScriptFileIntoEditor(path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		a.UpdateUI(func() {
			a.Notify(a.Tr("读取脚本失败: ", "Failed to read script: ") + err.Error())
		})
		return
	}
	text := string(raw)
	a.UpdateUI(func() {
		if !a.ShowEditorModal || (a.EditorKind != EditorGlobalScript && a.EditorKind != EditorProfileScript) {
			return
		}
		buf := editor.NewBuffer(text)
		buf.SetLanguage(editor.LanguageFor("script.js"))
		a.EditorState = &editor.State{Buffer: buf}
		a.EditorError = ""
		a.Notify(a.Tr("已载入脚本文件，请校验并保存", "Script file loaded; click Validate & Save to apply"))
	})
}

// SetGlobalScriptEnabled toggles the Global Script with pre-validation and live reload so failures never interrupt a running core.
func (a *App) SetGlobalScriptEnabled(enabled bool) {
	if a.SavingScript || a.IsCoreBusy() {
		return
	}
	if model.NormalizeCoreType(a.SettingsData.CoreType) != model.CoreMihomo {
		a.Notify(a.Tr("扩展脚本仅在 Mihomo 核心模式下生效", "Extension scripts only apply in Mihomo mode"))
		return
	}
	a.SavingScript = true
	coreInfo := a.CoreInfo
	client := a.APIClient()

	go func() {
		settings := a.PM.Settings()
		settings.GlobalScriptEnabled = enabled
		var err error

		var livePayload []byte
		if coreInfo.Status == model.CoreRunning && !coreInfo.External && coreInfo.CoreType == model.CoreMihomo {
			livePayload, err = a.reloadMihomoWithRender(client, coreInfo.StartedAt, func() ([]byte, error) {
				payload, rErr := a.PM.RenderActive(settings)
				if rErr != nil {
					return nil, rErr
				}
				if enabled && coreInfo.Found {
					if cErr := a.checkCompiledConfig(settings.CoreType, payload); cErr != nil {
						return nil, cErr
					}
				}
				return payload, nil
			})
		} else if enabled {
			if _, ok := a.PM.ActiveProfile(); ok {
				var checkPayload []byte
				checkPayload, err = a.PM.RenderActive(settings)
				if err == nil && coreInfo.Found {
					err = a.checkCompiledConfig(settings.CoreType, checkPayload)
				}
			}
		}

		if err == nil {
			err = a.PM.UpdateSettings(func(s *model.AppSettings) {
				s.GlobalScriptEnabled = enabled
			})
		}
		if err == nil && livePayload != nil {
			a.recordLiveConfig(livePayload)
		}

		a.UpdateUI(func() {
			a.SavingScript = false
			if err != nil {
				a.SettingsData.GlobalScriptEnabled = a.PM.Settings().GlobalScriptEnabled
				a.LogApp("error", "Global Script toggle failed: "+err.Error())
				a.Notify(a.Tr("全局扩展脚本校验失败，已保持原状态：", "Global Script failed; previous state kept: ") + err.Error())
				return
			}
			a.SettingsData.GlobalScriptEnabled = enabled
			a.ReloadRulesFromActiveProfile()
			if livePayload != nil {
				a.forgetExitMeasures()
			}
			if enabled {
				a.Notify(a.Tr("已启用全局扩展脚本", "Global Script enabled"))
			} else {
				a.Notify(a.Tr("已停用全局扩展脚本", "Global Script disabled"))
			}
		})
	}()
}

func (a *App) saveEditorScriptAsync() {
	kind := a.EditorKind
	profileID := a.EditingProfileID
	wantEnabled := a.EditorScriptEnabled
	source := a.EditorState.Buffer.String()
	coreInfo := a.CoreInfo
	client := a.APIClient()

	a.SavingEditor = true
	a.EditorError = ""

	go func() {
		settings := a.PM.Settings()
		isMihomo := model.NormalizeCoreType(settings.CoreType) == model.CoreMihomo

		var targetID string
		var oldEnabled bool
		var err error

		if kind == EditorGlobalScript {
			oldEnabled = settings.GlobalScriptEnabled
			if active, ok := a.PM.ActiveProfile(); ok {
				targetID = active.ID
			}
		} else {
			targetID = profileID
			for _, p := range a.PM.Profiles() {
				if p.ID == profileID {
					oldEnabled = p.ScriptEnabled
					break
				}
			}
		}

		// Live-reload before persisting when this change affects the running managed Mihomo core.
		var livePayload []byte
		activeID := settings.ActiveProfileID
		if active, ok := a.PM.ActiveProfile(); ok {
			activeID = active.ID
		}
		affectsActive := isMihomo && (kind == EditorGlobalScript || profileID == activeID) && (wantEnabled || oldEnabled)
		runningManagedMihomo := coreInfo.Status == model.CoreRunning && !coreInfo.External && coreInfo.CoreType == model.CoreMihomo

		// Always validate the candidate script as enabled (including disabled drafts) before persisting.
		// When enabling/updating the active running Mihomo profile, the live-reload render below validates in one pass.
		needSeparateDryRun := isMihomo && targetID != "" && !(affectsActive && wantEnabled && runningManagedMihomo)
		if needSeparateDryRun {
			dryOpts := profile.RenderOptions{IncludeProbe: false, LogOutput: true}
			on := true
			if kind == EditorGlobalScript {
				dryOpts.GlobalEnabled = &on
				dryOpts.GlobalSource = &source
			} else {
				dryOpts.ProfileEnabled = &on
				dryOpts.ProfileSource = &source
			}
			var compiled []byte
			compiled, err = a.PM.RenderProfileByID(targetID, settings, dryOpts)
			if err == nil && coreInfo.Found {
				err = a.checkCompiledConfig(settings.CoreType, compiled)
			}
		}

		if err == nil && affectsActive && runningManagedMihomo {
			liveOpts := profile.RenderOptions{IncludeProbe: true, LogOutput: true}
			if kind == EditorGlobalScript {
				liveOpts.GlobalEnabled = &wantEnabled
				liveOpts.GlobalSource = &source
			} else {
				liveOpts.ProfileEnabled = &wantEnabled
				liveOpts.ProfileSource = &source
			}
			livePayload, err = a.reloadMihomoWithRender(client, coreInfo.StartedAt, func() ([]byte, error) {
				payload, rErr := a.PM.RenderProfileByID(activeID, settings, liveOpts)
				if rErr != nil {
					return nil, rErr
				}
				if coreInfo.Found {
					if cErr := a.checkCompiledConfig(settings.CoreType, payload); cErr != nil {
						return nil, cErr
					}
				}
				return payload, nil
			})
		}

		if err == nil {
			if kind == EditorGlobalScript {
				if err = a.PM.WriteGlobalScript(source); err == nil {
					err = a.PM.UpdateSettings(func(s *model.AppSettings) {
						s.GlobalScriptEnabled = wantEnabled
					})
				}
			} else {
				if err = a.PM.WriteProfileScript(profileID, source); err == nil {
					err = a.PM.SetProfileScriptEnabled(profileID, wantEnabled)
				}
			}
		}
		if err == nil && livePayload != nil {
			a.recordLiveConfig(livePayload)
		}

		a.UpdateUI(func() {
			a.SavingEditor = false
			if err != nil {
				if a.EditorKind == kind && a.EditingProfileID == profileID {
					a.EditorError = err.Error()
				}
				a.LogApp("error", "Script validation/save failed: "+err.Error())
				return
			}
			a.SettingsData = a.PM.Settings()
			a.Profiles = a.PM.Profiles()
			if a.EditorKind == kind && a.EditingProfileID == profileID {
				a.ShowEditorModal = false
			}
			a.ReloadRulesFromActiveProfile()
			if livePayload != nil {
				a.forgetExitMeasures()
			}
			if kind == EditorGlobalScript {
				a.Notify(a.Tr("全局扩展脚本已保存", "Global Script saved"))
			} else {
				a.Notify(a.Tr("配置扩展脚本已保存", "Profile Script saved"))
			}
		})
	}()
}

// activateProfileLiveMihomo validates and live-reloads a newly selected profile without stopping Mihomo.
func (a *App) activateProfileLiveMihomo(id string) {
	session := a.CoreInfo.StartedAt
	coreFound := a.CoreInfo.Found
	client := a.APIClient()

	go func() {
		settings := a.PM.Settings()
		var livePayload []byte
		var err error

		livePayload, err = a.reloadMihomoWithRender(client, session, func() ([]byte, error) {
			compiled, rErr := a.PM.RenderProfileByID(id, settings, profile.RenderOptions{IncludeProbe: true, LogOutput: true})
			if rErr != nil {
				return nil, rErr
			}
			if coreFound {
				if cErr := a.checkCompiledConfig(settings.CoreType, compiled); cErr != nil {
					return nil, cErr
				}
			}
			return compiled, nil
		})
		if err == nil {
			if err = a.PM.SetActive(id); err == nil {
				a.recordLiveConfig(livePayload)
			}
		}

		a.UpdateUI(func() {
			if err != nil {
				a.LogApp("error", "Profile activation failed (keeping current running profile): "+err.Error())
				a.Notify(a.Tr("切换配置失败，已保持当前核心运行：", "Profile switch failed; keeping active core: ") + err.Error())
				return
			}
			a.SettingsData = a.PM.Settings()
			a.ReloadRulesFromActiveProfile()
			a.forgetExitMeasures()
			a.Notify(a.Tr("已切换配置", "Profile activated"))
		})
	}()
}

// applyRefreshedActiveProfile compiles and applies a freshly fetched active Mihomo subscription.
// If an enabled extension script fails against the refreshed subscription, the failing script
// toggle is automatically disabled (preserving its source) so updated node addresses still apply.
func (a *App) applyRefreshedActiveProfile(updated model.Profile) {
	settings := a.PM.Settings()
	if model.NormalizeCoreType(settings.CoreType) != model.CoreMihomo {
		if a.CM.Info().Status == model.CoreRunning {
			go a.RestartCore()
		}
		return
	}

	info := a.CM.Info()
	renderAndCheck := func(s model.AppSettings, profScriptOn bool) ([]byte, error) {
		pOn := profScriptOn
		gOn := s.GlobalScriptEnabled
		payload, err := a.PM.RenderProfileByID(updated.ID, s, profile.RenderOptions{
			IncludeProbe:   true,
			LogOutput:      true,
			GlobalEnabled:  &gOn,
			ProfileEnabled: &pOn,
		})
		if err != nil {
			return nil, err
		}
		if info.Found {
			if err := a.checkCompiledConfig(s.CoreType, payload); err != nil {
				return nil, err
			}
		}
		return payload, nil
	}

	globalOn := settings.GlobalScriptEnabled
	profileOn := updated.ScriptEnabled
	var disabledGlobal, disabledProfile bool
	var firstScriptErr error

	payload, err := renderAndCheck(settings, profileOn)
	for err != nil && (globalOn || profileOn) {
		if firstScriptErr == nil {
			firstScriptErr = err
		}
		var sErr *profile.ScriptError
		switch {
		case errors.As(err, &sErr) && sErr.Scope == profile.ScriptScopeGlobal && globalOn:
			globalOn = false
			disabledGlobal = true
		case errors.As(err, &sErr) && sErr.Scope == profile.ScriptScopeProfile && profileOn:
			profileOn = false
			disabledProfile = true
		case profileOn:
			profileOn = false
			disabledProfile = true
		case globalOn:
			globalOn = false
			disabledGlobal = true
		default:
			break
		}
		settings.GlobalScriptEnabled = globalOn
		payload, err = renderAndCheck(settings, profileOn)
	}

	if err != nil {
		a.LogApp("error", "Refreshed subscription failed validation: "+err.Error())
		a.UpdateUI(func() {
			a.Profiles = a.PM.Profiles()
			a.Notify(a.Tr("订阅已拉取但校验失败，已保持当前核心运行：", "Subscription fetched but validation failed; keeping active core: ") + err.Error())
		})
		return
	}

	if disabledGlobal {
		_ = a.PM.UpdateSettings(func(s *model.AppSettings) { s.GlobalScriptEnabled = false })
	}
	if disabledProfile {
		_ = a.PM.SetProfileScriptEnabled(updated.ID, false)
	}

	var reloadErr error
	reloaded := false
	if info.Status == model.CoreRunning && !info.External && info.CoreType == model.CoreMihomo {
		a.coreOpMu.Lock()
		cur := a.CM.Info()
		if !a.shuttingDown.Load() && !cur.External && cur.Status == model.CoreRunning && cur.StartedAt == info.StartedAt {
			reloadErr = a.APIClient().ReloadConfig(context.Background(), payload)
			if reloadErr == nil {
				a.recordLiveConfig(payload)
				reloaded = true
			}
		}
		a.coreOpMu.Unlock()
	}

	a.UpdateUI(func() {
		a.SettingsData = a.PM.Settings()
		a.Profiles = a.PM.Profiles()
		a.ReloadRulesFromActiveProfile()
		if reloaded {
			a.forgetExitMeasures()
		}
		if reloadErr != nil {
			a.LogApp("error", "Live reload after subscription refresh failed: "+reloadErr.Error())
			a.Notify(a.Tr("订阅已更新，但热重载失败：", "Subscription updated, but live reload failed: ") + reloadErr.Error())
			return
		}
		if firstScriptErr != nil {
			a.LogApp("error", "Extension script failed on refreshed subscription and was automatically disabled: "+firstScriptErr.Error())
			a.Notify(a.Tr("订阅已更新，扩展脚本执行失败已自动关闭：", "Subscription updated; failing extension script was auto-disabled: ") + firstScriptErr.Error())
			return
		}
		a.Notify(a.Tr("订阅已更新: ", "Updated: ") + updated.Name)
	})
}

func (a *App) reloadMihomoWithRender(client *clashapi.Client, session time.Time, render func() ([]byte, error)) ([]byte, error) {
	a.coreOpMu.Lock()
	defer a.coreOpMu.Unlock()
	info := a.CM.Info()
	if a.shuttingDown.Load() || info.External || info.Status != model.CoreRunning || info.StartedAt != session {
		return nil, fmt.Errorf("core session changed")
	}
	payload, err := render()
	if err != nil {
		return nil, err
	}
	if err := client.ReloadConfig(context.Background(), payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func (a *App) checkCompiledConfig(coreType model.CoreType, compiled []byte) error {
	pattern := "livery-check-*.yaml"
	if model.NormalizeCoreType(coreType) == model.CoreSingBox {
		pattern = "livery-check-*.json"
	}
	tmp, err := os.CreateTemp("", pattern)
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(compiled); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return a.CM.CheckConfig(tmpPath)
}

func (a *App) activeEffectiveMixedPort(s model.AppSettings) int {
	if model.NormalizeCoreType(s.CoreType) == model.CoreMihomo {
		if p := int(a.activeMixedPort.Load()); p > 0 && p <= 65535 {
			return p
		}
	}
	return effectiveMixedPort(s)
}

func (a *App) recordActiveMixedPort(compiled []byte, s model.AppSettings) {
	if model.NormalizeCoreType(s.CoreType) != model.CoreMihomo || len(compiled) == 0 {
		return
	}
	port := profile.EffectiveMihomoMixedPort(compiled, s.MixedPort)
	prev := int(a.activeMixedPort.Swap(int32(port)))
	if s.SystemProxyEnabled && !a.shuttingDown.Load() && prev != port {
		go a.syncMixedPort()
	}
}
