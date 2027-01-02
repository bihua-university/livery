package pages

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
	"github.com/bihua-university/livery/internal/uwploopback"
)

const uwpApplyTimeout = 2 * time.Minute

// UWPLoopbackState holds Settings-page-local UI state for the Windows UWP Loopback
// Exemption modal. AppContainer metadata is loaded lazily on open and released on close.
type UWPLoopbackState struct {
	Backend uwploopback.Backend

	Open     *ui.Signal[bool]
	Search   *ui.Signal[string]
	Filter   *ui.Signal[int] // 0=All, 1=Exempt, 2=Not Exempt
	Loading  *ui.Signal[bool]
	Saving   *ui.Signal[bool]
	Error    *ui.Signal[string]
	Apps     *ui.Signal[[]uwploopback.AppContainer]
	Selected *ui.Set[string]

	loadGen atomic.Uint64
}

// NewUWPLoopbackState constructs default state backed by the host OS backend.
func NewUWPLoopbackState() *UWPLoopbackState {
	return &UWPLoopbackState{
		Backend:  uwploopback.DefaultBackend(),
		Open:     ui.NewSignal(false),
		Search:   ui.NewSignal(""),
		Filter:   ui.NewSignal(0),
		Loading:  ui.NewSignal(false),
		Saving:   ui.NewSignal(false),
		Error:    ui.NewSignal(""),
		Apps:     ui.NewSignalFunc([]uwploopback.AppContainer(nil), nil),
		Selected: ui.NewSet[string](),
	}
}

func (st *UWPLoopbackState) backend() uwploopback.Backend {
	if st.Backend != nil {
		return st.Backend
	}
	return uwploopback.DefaultBackend()
}

// OpenModal resets filters, opens the dialog, and loads the live Windows UWP list off the UI thread.
func (st *UWPLoopbackState) OpenModal(a *app.App) {
	st.Search.Set("")
	st.Filter.Set(0)
	st.Error.Set("")
	st.Open.Set(true)
	st.Refresh(a)
}

// Refresh reloads installed UWP AppContainers and their current loopback exemption flags asynchronously.
func (st *UWPLoopbackState) Refresh(a *app.App) {
	if st.Saving.Peek() {
		return
	}
	gen := st.loadGen.Add(1)
	st.Loading.Set(true)
	st.Error.Set("")
	be := st.backend()

	go func() {
		apps, err := be.List()
		a.UpdateUI(func() {
			if st.loadGen.Load() != gen || !st.Open.Peek() {
				return
			}
			st.Loading.Set(false)
			if err != nil {
				st.Error.Set(err.Error())
				return
			}
			exemptSIDs := make([]string, 0, len(apps))
			for _, item := range apps {
				if item.Exempt {
					exemptSIDs = append(exemptSIDs, item.SID)
				}
			}
			st.Apps.Set(apps)
			st.Selected.Replace(exemptSIDs...)
		})
	}()
}

// Release drops cached UWP package metadata once the dialog closes.
func (st *UWPLoopbackState) Release() {
	st.loadGen.Add(1)
	st.Loading.Set(false)
	st.Error.Set("")
	st.Apps.Set(nil)
	st.Selected.Clear()
}

func (st *UWPLoopbackState) setMany(items []uwploopback.AppContainer, exempt bool) {
	for _, item := range items {
		st.Selected.Set(item.SID, exempt)
	}
}

func (st *UWPLoopbackState) selectedMap(keys []string) map[string]bool {
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k] = true
	}
	return out
}

func (st *UWPLoopbackState) filtered(apps []uwploopback.AppContainer, query string, filter int) []uwploopback.AppContainer {
	q := strings.ToLower(strings.TrimSpace(query))
	var sel map[string]bool
	if filter == 1 || filter == 2 {
		sel = st.selectedMap(st.Selected.Keys())
	}
	out := make([]uwploopback.AppContainer, 0, len(apps))
	for _, item := range apps {
		if filter == 1 && !sel[item.SID] {
			continue
		}
		if filter == 2 && sel[item.SID] {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(item.DisplayName), q) &&
			!strings.Contains(strings.ToLower(item.Name), q) &&
			!strings.Contains(strings.ToLower(item.PackageName), q) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func (st *UWPLoopbackState) save(a *app.App) {
	if st.Saving.Peek() || st.Loading.Peek() {
		return
	}
	changes := uwploopback.DiffApps(st.Apps.Peek(), st.selectedMap(st.Selected.PeekKeys()))
	if changes.Empty() {
		return
	}
	st.Saving.Set(true)
	st.Error.Set("")
	be := st.backend()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), uwpApplyTimeout)
		err := be.Apply(ctx, changes)
		cancel()
		a.UpdateUI(func() {
			st.Saving.Set(false)
			if err != nil {
				if errors.Is(err, uwploopback.ErrCanceled) {
					a.Notify(a.Tr("已取消管理员授权，UWP 回环设置未修改", "Administrator approval canceled; UWP loopback unchanged"))
				} else {
					st.Error.Set(err.Error())
					a.Notify(a.Tr("保存 UWP 回环豁免失败：", "Failed to apply UWP loopback exemptions: ") + err.Error())
				}
				if !st.Open.Peek() {
					st.Release()
				}
				return
			}
			a.Notify(a.Tr("UWP 回环豁免已更新", "UWP loopback exemptions updated"))
			st.Open.Set(false)
			st.Release()
		})
	}()
}

// uwpListViewKind switches the modal body cleanly between loading, error, empty, and list states.
type uwpListViewKind uint8

const (
	uwpViewList uwpListViewKind = iota
	uwpViewLoading
	uwpViewError
	uwpViewEmpty
)

func settingsUWPLoopbackRow(a *app.App, st *UWPLoopbackState, p theme.Palette, ts theme.TypeScale) {
	if st == nil || !st.backend().Supported() {
		return
	}
	components.SettingItem(p, ts,
		a.Tr("UWP 应用回环豁免", "UWP Loopback Exemption"),
		a.Tr("允许 Microsoft Store、Xbox 等 Windows UWP 应用通过本地系统代理端口联网", "Allow Microsoft Store, Xbox, and other Windows UWP apps to access the local system proxy"),
		nil,
		func() {
			components.ActionButton(p, ts, icons.Shield, a.Tr("配置豁免", "Configure")).Key("open-uwp-loopback").
				OnClick(func() { st.OpenModal(a) })
		},
	)
}

func uwpLoopbackModal(a *app.App, st *UWPLoopbackState, p theme.Palette, ts theme.TypeScale) {
	if st == nil || !st.backend().Supported() {
		return
	}
	// Release cached package slices whenever the modal closes (via Cancel, Escape, backdrop, or Save).
	ui.Watch(st.Open.Get, func(open, prev bool) {
		if prev && !open && !st.Saving.Peek() {
			st.Release()
		}
	})

	components.SignalModalShell(p, st.Open, 580, func() {
		saving := st.Saving.Get
		loading := st.Loading.Get
		busy := func() bool { return st.Saving.Get() || st.Loading.Get() }

		filtered := ui.NewMemoFunc(func() []uwploopback.AppContainer {
			return st.filtered(st.Apps.Get(), st.Search.Get(), st.Filter.Get())
		}, nil)

		dirty := ui.NewMemo(func() bool {
			return !uwploopback.DiffApps(st.Apps.Get(), st.selectedMap(st.Selected.Keys())).Empty()
		})

		// Header: title, selected counter, and unsaved badge.
		ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(a.Tr("UWP 应用回环豁免", "UWP Loopback Exemption")).Style(modalTitle(p, ts))
			unsavedHint(a, p, ts, "uwp-unsaved", dirty.Get)
			ui.Spacer()
			ui.Text(func() string {
				apps := st.Apps.Get()
				if len(apps) == 0 {
					return ""
				}
				return fmt.Sprintf(a.Tr("已豁免 %d / %d", "%d / %d exempt"), st.Selected.Len(), len(apps))
			}).Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		})

		// Toolbar: search input, filter segmented control, and scoped batch actions.
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.SearchField(st.Search).
				Placeholder(a.Tr("搜索应用名或包名...", "Search app or package...")).
				Key("uwp-search").
				Style(s.Grow(1), s.MinWidth(160), s.Height(28))

			components.Segmented(p, ts, st.Filter, []string{
				a.Tr("全部", "All"),
				a.Tr("已豁免", "Exempt"),
				a.Tr("未豁免", "Blocked"),
			}).Key("uwp-filter-seg")
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center)).Children(func() {
			batchBtn := func(key, label string, onClick func()) {
				ui.ButtonBase().Key(key).Style(
					s.Height(26),
					s.Padding(0, 8),
					s.Radius(theme.RadiusMD),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(canvasRowHover)),
					s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
				).Disabled(func() bool { return busy() || len(filtered.Get()) == 0 }).
					OnClick(onClick).
					Children(func() {
						ui.Text(label).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
					})
			}
			batchBtn("uwp-select-all", a.Tr("全选当前列表", "Select Visible"), func() {
				st.setMany(filtered.Peek(), true)
			})
			batchBtn("uwp-clear-all", a.Tr("取消当前列表", "Clear Visible"), func() {
				st.setMany(filtered.Peek(), false)
			})
			ui.Spacer()
			ui.ButtonBase().Key("uwp-refresh").
				Label(a.Tr("刷新列表", "Refresh")).
				Tooltip(a.Tr("刷新列表", "Refresh")).
				Style(
					s.Width(26), s.Height(26),
					s.NoShrink(true),
					s.Radius(theme.RadiusMD),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(canvasRowHover)),
					s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
				).
				Disabled(busy).
				OnClick(func() { st.Refresh(a) }).
				Children(func() {
					ui.Icon(icons.Refresh).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
				})
		})

		// Inline error notice (shown while keeping already-loaded list accessible when Apply fails).
		ui.Show(func() bool { return st.Error.Get() != "" && len(st.Apps.Get()) > 0 }, func() {
			ui.Box().Style(s.Width(s.Fill), s.Background(p.DestructiveSurface), s.Radius(theme.RadiusMD), s.Padding(8, 10)).Children(func() {
				ui.Text(st.Error.Get).Style(s.FontSize(ts.XS), s.TextColor(p.DestructiveSurfaceFg), s.MaxLines(3))
			})
		})

		// Virtualized container list inside a single hairline frame.
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(324),
			s.Radius(theme.RadiusXL),
			s.BorderWidth(1),
			s.BorderColor(p.Border),
			s.Background(p.Surface),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.DynamicOn(func() uwpListViewKind {
				if loading() && len(st.Apps.Get()) == 0 {
					return uwpViewLoading
				}
				if st.Error.Get() != "" && len(st.Apps.Get()) == 0 {
					return uwpViewError
				}
				if len(filtered.Get()) == 0 {
					return uwpViewEmpty
				}
				return uwpViewList
			}, func(kind uwpListViewKind) {
				switch kind {
				case uwpViewLoading:
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
						ui.Spinner()
						ui.Text(a.Tr("正在读取 UWP 应用列表...", "Loading Windows UWP apps...")).
							Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
					})
				case uwpViewError:
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(16)).Children(func() {
						ui.Text(st.Error.Get).Style(s.FontSize(ts.SM), s.TextColor(p.Destructive), s.MaxLines(3))
						components.ActionButton(p, ts, icons.Refresh, a.Tr("重试", "Retry")).OnClick(func() { st.Refresh(a) })
					})
				case uwpViewEmpty:
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(a.Tr("没有匹配的 UWP 应用", "No matching UWP apps")).
							Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
					})
				default:
					uwpAppList(st, p, ts, filtered, saving)
				}
			})
		})

		// Footer: UAC hint on left, Cancel + Save on right.
		components.ModalActions(func() {
			if !st.backend().IsElevated() {
				ui.Row().Style(s.Gap(5), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
					ui.Icon(icons.Shield).Style(s.FontSize(12), s.TextColor(p.ForegroundSubtle), s.NoShrink(true))
					ui.Text(a.Tr("保存时将请求管理员授权 (UAC)", "Requires Administrator approval (UAC) to save")).
						Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				})
				ui.Spacer()
			}
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).Key("uwp-cancel").
				Disabled(saving).
				OnClick(func() { st.Open.Set(false) })
			saveLabel := func() string {
				if saving() {
					return a.Tr("保存中...", "Saving...")
				}
				return a.Tr("保存修改", "Save Changes")
			}
			saveActive := func() bool { return dirty.Get() && !busy() }
			components.EmphasizedActionButton(p, ts, icons.Check, saveLabel, saveActive).Key("uwp-save").
				Disabled(func() bool { return busy() || !dirty.Get() }).
				OnClick(func() { st.save(a) })
		}).Style(s.Width(s.Fill))
	})
}

func uwpAppList(st *UWPLoopbackState, p theme.Palette, ts theme.TypeScale, items *ui.Memo[[]uwploopback.AppContainer], disabled func() bool) {
	rowStyle := s.Of(
		s.Width(s.Fill),
		s.Height(46),
		s.Padding(0, 12),
		s.Gap(10),
		s.Align(s.Center),
		s.Hover(s.Background(p.SurfaceHover)),
	)
	nameStyle := s.Of(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
	pkgStyle := s.Of(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))

	ui.List(items.Get, func(item uwploopback.AppContainer) string { return item.SID }, func(item uwploopback.AppContainer, _ ui.ListRow) {
		sid := item.SID
		checked := ui.NewSignal(st.Selected.PeekHas(sid))
		ui.Watch(func() bool { return st.Selected.Has(sid) }, func(v, _ bool) {
			checked.Set(v)
		})
		ui.Row().Style(rowStyle).Children(func() {
			ui.Checkbox(checked, "").
				Key("uwp-cb-" + sid).
				Label(item.DisplayName).
				Disabled(disabled).
				OnChange(func() { st.Selected.Set(sid, checked.Peek()) })

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(item.DisplayName).Style(nameStyle)
				if item.Name != "" && !strings.EqualFold(item.Name, item.DisplayName) {
					ui.Text(item.Name).Style(pkgStyle).Tooltip(item.Name)
				}
			})
		})
	}).Key("uwp-list").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0))
}
