package ui

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
)

// animateMapFrames calls step once per frame until stopped.
func animateMapFrames(step func()) (stop func()) {
	animation := &fyne.Animation{
		Duration:    time.Second,
		RepeatCount: fyne.AnimationRepeatForever,
		Tick:        func(float32) { step() },
	}
	animation.Start()

	return animation.Stop
}

// move runs a change asked for by the user, and shows what it did.
func (t *mapTabWidget) move(change func(now time.Time)) {
	t.syncAnimations()
	before := t.motion.View()
	change(t.now())
	t.afterMotion(t.motion.View() != before)
}

// step is one frame. It costs nothing on an idle map, as no frames run then.
func (t *mapTabWidget) step() {
	if t.tilesPending.Swap(false) {
		t.tiles.TilesChanged()
		t.updateTileStatus()
	}
	if t.motion.Active() {
		before := t.motion.View()
		t.motion.Step(t.now())
		t.afterMotion(t.motion.View() != before)
	}
	t.fadeRings()
	if !t.motion.Active() && !t.tilesPending.Load() && !t.ringsFading() {
		t.stopRunningFrames()
	}
}

func (t *mapTabWidget) afterMotion(moved bool) {
	if moved {
		t.markViewMoved()
		t.tooltipManager.Hide(nil)
		t.render()
	} else if t.motion.Active() {
		// The tiles of the target can be loaded before the view moves.
		t.tiles.SetView(t.motion.View(), t.motion.TargetView())
	}
	if t.motion.Active() {
		t.startFrames()
	}
	t.rest()
}

func (t *mapTabWidget) markViewMoved() {
	t.userMoved, t.viewDirty = true, true
	// Nothing is saved during a movement.
	t.cancelViewportSave()
}

// rest does what has to wait until the map stands still: centring on the first
// known position, which must not take the map from the user, and saving.
func (t *mapTabWidget) rest() {
	if t.motion.Active() || t.press.dragging {
		return
	}
	if t.autoCenter() {
		t.render()
	}
	if !t.viewDirty {
		return
	}
	t.viewDirty = false
	t.scheduleViewportSave()
}

// halt ends a drag and any animation at its end.
func (t *mapTabWidget) halt() {
	if t.press.dragging {
		t.motion.DragEnd(t.now())
	}
	t.press = mapPress{}
	if t.motion.Active() {
		before := t.motion.View()
		t.motion.SetView(t.motion.TargetView())
		if t.motion.View() != before {
			t.markViewMoved()
		}
	}
	t.rest()
}

func (t *mapTabWidget) startFrames() {
	if t.stopFrames == nil {
		t.stopFrames = t.frames(t.step)
	}
}

func (t *mapTabWidget) stopRunningFrames() {
	if t.stopFrames != nil {
		t.stopFrames()
		t.stopFrames = nil
	}
}

func (t *mapTabWidget) syncAnimations() {
	animated := fyne.CurrentApp().Settings().ShowAnimations()
	if animated == t.animated {
		return
	}
	t.animated = animated
	before := t.motion.View()
	t.motion.SetAnimated(animated)
	t.afterMotion(t.motion.View() != before)
}

// tilesChangedInBackground runs on the store's workers. Any number of calls
// become one update in the next frame.
func (t *mapTabWidget) tilesChangedInBackground() {
	if t.tilesPending.CompareAndSwap(false, true) {
		t.runOnUI(t.startFrames)
	}
}

func (t *mapTabWidget) fitMotion(size fyne.Size) {
	t.tileSize = t.tiles.TileSize()
	t.motion.SetSize(size, t.tileSize)
}

// render puts the tiles, pins and overlays at the current view. It only moves,
// resizes, shows and hides: a Refresh of a container would upload textures again.
func (t *mapTabWidget) render() {
	size := t.Size()
	if size.Width <= 0 || size.Height <= 0 {
		return
	}
	view := t.motion.View()
	t.tiles.SetView(view, t.motion.TargetView())
	t.placeNodes(view, size)
	t.placeLinks(view, size)
	t.placeWaypoints(view, size)
	t.placeActivity(view, size)
	t.placePopup()
	t.scaleBar.update(view.MetersPerPixel(view.Center().Latitude, t.tileSize))
	t.updateTileStatus()
	canvas.Refresh(t.repaint)
}

func (t *mapTabWidget) updateTileStatus() {
	loaded, failed, total := t.store.Progress()
	switch {
	case total == 0 || loaded > 0:
		t.tilesFailed = false
	case failed == total:
		t.tilesFailed = true
	}

	if t.tilesFailed {
		t.unavailable.Show()
	} else {
		t.unavailable.Hide()
	}
	if t.tilesFailed || loaded+failed >= total {
		t.progress.Hide()

		return
	}
	t.progress.SetValue(float32(loaded+failed) / float32(total))
	t.progress.Show()
}
