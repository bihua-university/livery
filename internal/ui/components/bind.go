package components

import (
	"github.com/egoist/mygo/ui"
)

// Tracker is the App as views see it: state in plain fields, whose changes a signal counts
// (see app/uistate.go).
type Tracker interface {
	// Track makes the running binding, memo or watch follow the state.
	Track()
	// Rev returns the count of changes, followed as Track is.
	Rev() uint64
	// Touch wakes what follows the state after the main thread changed it.
	Touch()
}

// Live returns fn as a binding of the state: it reads the App's fields, and runs again after
// they change.
func Live[T any](t Tracker, fn func() T) func() T {
	return func() T {
		t.Track()
		return fn()
	}
}

// Mirror returns a signal for a widget to edit, holding what get reads of the App's state: the
// signal takes the state's value again whenever the state changes, so that an edit the App
// did not take (a switch it could not turn on) shows as it is.
func Mirror[T comparable](t Tracker, get func() T) *ui.Signal[T] {
	sig := ui.NewSignal(ui.Untrack(get)) // its first value, which the watch below keeps up
	type seen struct {
		rev uint64
		v   T
	}
	ui.Watch(func() seen { return seen{t.Rev(), get()} }, func(v, _ seen) { sig.Set(v.v) })
	return sig
}

// Synced returns a signal two-way bound to the App's field *ptr, for widgets that set their
// signal without telling OnChange, as a dialog closing or a table sorted or selected: what they
// set reaches the field and wakes the views, and the App's writes show in the widget.
func Synced[T comparable](t Tracker, ptr *T) *ui.Signal[T] {
	sig := Mirror(t, func() T { return *ptr })
	ui.Watch(sig.Get, func(v, _ T) {
		if *ptr != v {
			*ptr = v
			t.Touch()
		}
	})
	return sig
}

// onUserChange runs fn, if any, after the user changes what el edits, then wakes the views.
func onUserChange(t Tracker, el ui.Element, fn func()) {
	if fn != nil {
		el.OnChange(func() {
			fn()
			t.Touch()
		})
	}
}

// Field returns a signal for a widget to edit the App's field *ptr, and the commit to give the
// widget's OnChange first: it writes the user's edit to the field, before later OnChange
// handlers read it, and wakes the views.
func Field[T comparable](t Tracker, ptr *T) (*ui.Signal[T], func()) {
	sig := Mirror(t, func() T { return *ptr })
	return sig, func() {
		*ptr = sig.Peek()
		t.Touch()
	}
}
