package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/theme"
)

// testState is a Tracker for tests: state in plain fields whose changes rev counts, as the App's.
type testState struct{ rev *ui.Signal[uint64] }

func newTestState() *testState { return &testState{rev: ui.NewSignal(uint64(0))} }

func (t *testState) Track()      { t.rev.Get() }
func (t *testState) Rev() uint64 { return t.rev.Get() }
func (t *testState) Touch()      { t.rev.Set(t.rev.Peek() + 1) }

func TestSegmentedValueSelectionAndDisabled(t *testing.T) {
	type mode string
	const (
		modeRule   mode = "rule"
		modeGlobal mode = "global"
		modeDirect mode = "direct"
	)

	st := newTestState()
	current := mode("unknown")
	disabled := false
	var changes []mode

	opts := []SegmentOption[mode]{
		{Value: modeRule, Label: "Rule"},
		{Value: modeGlobal, Label: "Global"},
		{Value: modeDirect, Label: "Direct"},
	}

	tester := ui.NewTester(func() {
		p := theme.Colors()
		ts := theme.Scale(14)
		ui.Current().SetThemes(theme.BuildUIThemes(14))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(8)).Children(func() {
			SegmentedValue(st, p, ts, func() mode { return current }, opts, func(next mode) {
				current = next
				changes = append(changes, next)
			}).Key("mode-seg").Disabled(Live(st, func() bool { return disabled })).Style(s.Grow(1))
			ui.Text(Live(st, func() string { return "selected:" + string(current) }))
		})
	}, 420, 140)

	// Clicking "Global" should invoke onChange with modeGlobal and update the rendered text.
	if err := tester.Click("Global"); err != nil {
		t.Fatalf("Click(Global): %v", err)
	}
	if current != modeGlobal || len(changes) != 1 || changes[0] != modeGlobal {
		t.Fatalf("expected current=global and 1 change, got current=%q changes=%v", current, changes)
	}
	if !tester.HasText("selected:global") {
		t.Fatalf("expected updated text selected:global, texts=%v", tester.Texts())
	}

	// Additional frames must not re-fire onChange.
	tester.Frame()
	if len(changes) != 1 {
		t.Fatalf("extra frame re-fired onChange: %v", changes)
	}

	// Disabling the control must block clicks and onChange.
	disabled = true
	st.Touch()
	tester.Frame()
	if err := tester.Click("Direct"); err != nil {
		t.Fatalf("Click(Direct) while disabled: %v", err)
	}
	if current != modeGlobal || len(changes) != 1 {
		t.Fatalf("expected disabled SegmentedValue to ignore click, got current=%q changes=%v", current, changes)
	}

	// Re-enabling allows subsequent selection changes.
	disabled = false
	st.Touch()
	tester.Frame()
	if err := tester.Click("Direct"); err != nil {
		t.Fatalf("Click(Direct) after re-enable: %v", err)
	}
	if current != modeDirect || len(changes) != 2 || changes[1] != modeDirect {
		t.Fatalf("expected current=direct after re-enable, got current=%q changes=%v", current, changes)
	}

	// The control shows the value the state holds, as the state changes it.
	current = modeRule
	st.Touch()
	tester.Frame()
	if !tester.Checked("Rule") || tester.Checked("Direct") {
		t.Fatal("the control should follow the value the state set")
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}

func TestSegmentedValueEmptyOptions(t *testing.T) {
	st := newTestState()
	called := false
	tester := ui.NewTester(func() {
		SegmentedValue(st, theme.Colors(), theme.Scale(14), func() string { return "" }, []SegmentOption[string]{}, func(string) {
			called = true
		}).Key("empty-seg")
	}, 200, 100)
	tester.Frame()
	if called {
		t.Fatal("expected empty SegmentedValue not to fire onChange")
	}
}

func TestFieldWritesUserEditsAndFollowsTheState(t *testing.T) {
	st := newTestState()
	on := false
	var seen []bool
	tester := ui.NewTester(func() {
		Checkbox(st, "cb", &on, "Enabled", func() { seen = append(seen, on) })
	}, 200, 100)

	// The user's edit reaches the field before onChange reads it.
	if err := tester.Click("Enabled"); err != nil {
		t.Fatalf("Click(Enabled): %v", err)
	}
	if !on || len(seen) != 1 || !seen[0] {
		t.Fatalf("on = %v, onChange saw %v; want the edit in the field first", on, seen)
	}

	// A change of the state shows without calling onChange.
	on = false
	st.Touch()
	tester.Frame()
	if tester.Checked("Enabled") {
		t.Fatal("the check box should follow the field the state set")
	}
	if len(seen) != 1 {
		t.Fatalf("the state's own change should not call onChange: %v", seen)
	}
}
