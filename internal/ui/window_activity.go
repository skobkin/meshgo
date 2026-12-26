package ui

import (
	"sync/atomic"

	"fyne.io/fyne/v2"
)

// windowActivity tells whether the app's window is in the foreground. Fyne has
// one callback for each change of that, so all who care share this one.
type windowActivity struct {
	inBackground atomic.Bool
	// activated is called, also off the UI thread, when the window comes to the
	// front. It is filled before the app runs.
	activated []func()
}

// newWindowActivity takes the callbacks. A platform which reports nothing leaves
// the window active, unless it was never shown.
func newWindowActivity(fyApp fyne.App, startHidden bool) *windowActivity {
	a := &windowActivity{}
	a.inBackground.Store(startHidden)
	lifecycle := fyApp.Lifecycle()
	lifecycle.SetOnEnteredForeground(func() {
		a.inBackground.Store(false)
		for _, fn := range a.activated {
			fn()
		}
	})
	lifecycle.SetOnExitedForeground(func() {
		a.inBackground.Store(true)
	})

	return a
}

// active is true without an activity to ask.
func (a *windowActivity) active() bool { return a == nil || !a.inBackground.Load() }

func (a *windowActivity) onActivated(fn func()) {
	if a != nil {
		a.activated = append(a.activated, fn)
	}
}
