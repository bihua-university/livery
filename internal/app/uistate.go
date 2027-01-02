package app

import (
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// uiBridgeState holds the window handle, tray refresh callback, toast queue,
// reactive revision signal, and main-thread dispatch queue for App.
type uiBridgeState struct {
	win              atomic.Pointer[mygo.Window]
	onTrayRefresh    func()
	PendingToasts    []string
	Maximized        bool
	WindowHidden     atomic.Bool
	rev              *ui.Signal[uint64]
	uiPost           atomic.Pointer[func(func())]
	logWakePending   atomic.Bool
	mainRunner       func(func())
	mainQueueMu      sync.Mutex
	mainQueue        []func()
	mainQueueRunning bool
}

// The App keeps its state in plain fields, written on the main thread. MyGo views run once and
// follow signals, so the App counts its changes in one signal, rev: a binding, memo or watch
// that reads App fields calls Track first, and runs again after the next change. Whatever writes
// those fields on the main thread calls Touch once it is done: UpdateUI does so for the work
// goroutines post, and the views' handlers through Act.

// AttachUI connects the window's view made with c: changes posted from goroutines go through c
// while it lasts, and wake what it shows. Call it from the view; it detaches as the view goes.
func (a *App) AttachUI(c *ui.Context) {
	post := c.Post
	a.uiPost.Store(&post)
	ui.OnCleanup(func() { a.uiPost.CompareAndSwap(&post, nil) })
}

// Track makes the binding, memo or watch running follow the App's state: it runs again after
// the next Touch.
func (a *App) Track() { a.rev.Get() }

// Rev returns the count of the App's changes, followed as Track is.
func (a *App) Rev() uint64 { return a.rev.Get() }

// Touch wakes the views showing the App's state after the main thread changed it.
func (a *App) Touch() {
	if a.uiPost.Load() == nil {
		return // no view to wake, and possibly not the main thread (tests)
	}
	a.rev.Set(a.rev.Peek() + 1)
}

// Act returns a handler that runs fn, which changes the App's state, and then wakes the views.
func (a *App) Act(fn func()) func() {
	return func() {
		fn()
		a.Touch()
	}
}

// wakeLogsView has the Logs page look again at the log store, at most once per frame however
// many entries arrive meanwhile.
func (a *App) wakeLogsView() {
	if !a.logWakePending.CompareAndSwap(false, true) {
		return
	}
	a.UpdateUI(func() { a.logWakePending.Store(false) })
}

// SetMaximized records whether the main window is maximized, which the workspace's frame follows.
func (a *App) SetMaximized(maximized bool) {
	a.UpdateUI(func() { a.Maximized = maximized })
}

// Refresh wakes the views after the App's state changed outside them and outside UpdateUI, as
// the tray's menu changes it.
func (a *App) Refresh() { a.UpdateUI(func() {}) }
