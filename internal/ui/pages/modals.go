package pages

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// Modals renders app-wide modal dialogs that can be triggered from multiple pages or app actions.
func Modals(a *app.App, p theme.Palette, ts theme.TypeScale) {
	editorModal(a, p, ts)
	qualityModal(a, p, ts)
}

// modalTitle is the look of a modal's title.
func modalTitle(p theme.Palette, ts theme.TypeScale) s.Attr {
	return s.Of(s.FontSize(ts.LG), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
}

// fieldLabel is the look of the label above a field of a modal.
func fieldLabel(p theme.Palette, ts theme.TypeScale) s.Attr {
	return s.Of(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
}

func editorModal(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.ModalShell(a, p, &a.ShowEditorModal, 780, func() {
		isScript := a.EditorKind == app.EditorGlobalScript || a.EditorKind == app.EditorProfileScript
		readOnly := a.EditorReadOnly
		saving := live(a, func() bool { return a.SavingEditor })

		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text(live(a, func() string { return a.EditorTitle })).Style(modalTitle(p, ts), s.Grow(1))
			if isScript {
				components.Checkbox(a, "editor-script-enable", &a.EditorScriptEnabled, a.Tr("启用脚本", "Enable script"), nil).Disabled(saving)
			}
		})
		ui.Show(live(a, func() bool { return a.EditorError != "" }), func() {
			ui.Box().Style(s.Width(s.Fill), s.Background(p.DestructiveSurface), s.Radius(theme.RadiusMD), s.Padding(8, 10)).Children(func() {
				ui.Text(live(a, func() string { return a.EditorError })).
					Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.DestructiveSurfaceFg), s.MaxLines(4))
			})
		})
		ui.Box().Key("editor-box").Style(
			s.Height(420),
			s.Width(s.Fill),
			s.Radius(theme.RadiusXL),
			s.BorderWidth(1),
			s.BorderColor(p.Border),
			s.Overflow(s.Clip),
		).Children(func() {
			// A script imported from a file replaces the editor's state: the view follows it.
			ui.DynamicOn(live(a, func() *editor.State { return a.EditorState }), func(st *editor.State) {
				if st == nil {
					return
				}
				st.ReadOnly = readOnly
				editor.View(st).Key("editor-view").Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		})
		components.ModalActions(func() {
			if isScript {
				components.ActionButton(p, ts, icons.Folder, a.Tr("从文件导入", "Import File")).Key("editor-import-file").
					Disabled(saving).
					OnClick(func() { go a.ImportScriptFileIntoEditor() })
				ui.Spacer()
			}
			components.ActionButton(p, ts, nil, a.Tr("关闭", "Close")).Key("editor-close").OnClick(a.Act(func() {
				a.ShowEditorModal = false
			}))
			if !readOnly {
				label := live(a, func() string {
					if a.SavingEditor {
						return a.Tr("校验中...", "Validating...")
					}
					return a.Tr("校验并保存", "Validate & Save")
				})
				components.PrimaryActionButton(p, ts, icons.Check, label).Key("editor-save").
					Disabled(saving).
					OnClick(a.Act(a.SaveEditorProfileAsync))
			}
		}).Style(s.Width(s.Fill))
	})
}
