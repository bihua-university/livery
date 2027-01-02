package pages

import (
	s "github.com/egoist/mygo/style"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/ui/components"
)

// pageStyle is the look of a page's outer column.
var pageStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12), s.MinHeight(0))

// toolbarStyle is the look of a page's row of controls above its content.
var toolbarStyle = s.Of(s.Gap(10), s.Wrap(true))

// ShellState holds UI state owned by individual pages across tab switches, language changes,
// and hide-to-tray window recreation so page-local filters, scroll offsets, drafts, and modals
// stay out of app.App without losing user state.
type ShellState struct {
	Proxies     *ProxiesState
	Profiles    *ProfilesState
	Connections *ConnectionsState
	Rules       *RulesState
	Logs        *LogsState
	Settings    *SettingsState
}

// NewShellState initializes persistent page UI state.
func NewShellState(a *app.App) *ShellState {
	return &ShellState{
		Proxies:     NewProxiesState(),
		Profiles:    NewProfilesState(),
		Connections: NewConnectionsState(),
		Rules:       NewRulesState(),
		Logs:        NewLogsState(),
		Settings:    NewSettingsState(a),
	}
}

// SyncBeforeShow reconciles settings that changed while no window was open and closes
// transient connection detail dialogs before a window mounts. Call on the main thread
// outside any view build.
func (st *ShellState) SyncBeforeShow(a *app.App) {
	if st == nil {
		return
	}
	st.Connections.ShowDetail.Set(false)
	if st.Settings != nil && st.Settings.UWP != nil && !st.Settings.UWP.Saving.Peek() {
		st.Settings.UWP.Open.Set(false)
		st.Settings.UWP.Release()
	}
	if st.Rules != nil && st.Rules.Diag != nil && !st.Rules.Diag.Running.Peek() {
		st.Rules.Diag.Open.Set(false)
		st.Rules.Diag.Release()
	}
	st.Settings.SyncExternal(a)
}

// live returns fn as a binding of the App's state: it runs again after the state changes.
func live[T any](a *app.App, fn func() T) func() T { return components.Live(a, fn) }
