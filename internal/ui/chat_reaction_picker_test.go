package ui

import (
	"image"
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

type chatReactionPickerFixture struct {
	window   fyne.Window
	entry    *widget.Entry
	close    func()
	selected []string
	// events are "selected" and "closed" in the order they came.
	events []string
}

func newChatReactionPickerFixture(t *testing.T, size fyne.Size) *chatReactionPickerFixture {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	refreshFyneCacheClock()

	f := &chatReactionPickerFixture{entry: widget.NewEntry()}
	f.window = fynetest.NewTempWindow(t, container.NewVBox(f.entry))
	f.window.SetPadded(false)
	f.window.Resize(size)
	f.window.Canvas().Focus(f.entry)

	return f
}

func (f *chatReactionPickerFixture) open(at chatAnchor, takeFocus bool) {
	f.close = openChatReactionPicker(f.window.Canvas(), at, takeFocus, func(emoji string) {
		f.selected = append(f.selected, emoji)
		f.events = append(f.events, "selected")
	}, func() { f.events = append(f.events, "closed") })
}

func (f *chatReactionPickerFixture) picker(t *testing.T) (*chatPopup, *chatReactionPickerGrid) {
	t.Helper()
	popup, ok := f.window.Canvas().Overlays().Top().(*chatPopup)
	if !ok {
		t.Fatalf("no picker")
	}
	grid, ok := popup.frame.content.(*chatReactionPickerGrid)
	if !ok {
		t.Fatalf("no emojis")
	}

	return popup, grid
}

func (f *chatReactionPickerFixture) press(t *testing.T, name fyne.KeyName) {
	t.Helper()
	cell, ok := f.window.Canvas().Focused().(*chatButton)
	if !ok {
		t.Fatalf("focus %T", f.window.Canvas().Focused())
	}
	event := &fyne.KeyEvent{Name: name}
	cell.KeyDown(event)
	cell.TypedKey(event)
	// The character of Space follows the key.
	if name == fyne.KeySpace {
		cell.TypedRune(' ')
	}
}

func (f *chatReactionPickerFixture) focused(t *testing.T, grid *chatReactionPickerGrid) int {
	t.Helper()
	cell, ok := f.window.Canvas().Focused().(*chatButton)
	if !ok {
		return -1
	}

	return slices.Index(grid.cells, cell)
}

func (f *chatReactionPickerFixture) assertClosed(t *testing.T, events ...string) {
	t.Helper()
	f.close()
	f.close()
	if len(f.window.Canvas().Overlays().List()) != 0 || !slices.Equal(f.events, events) {
		t.Fatalf("overlays %d, events %v", len(f.window.Canvas().Overlays().List()), f.events)
	}
}

var chatReactionPickerTestAnchor = chatAnchor{Position: fyne.NewPos(100, 100), Size: fyne.NewSize(30, 30)}

func TestChatReactionPickerByMouse(t *testing.T) {
	f := newChatReactionPickerFixture(t, fyne.NewSize(500, 400))
	f.open(chatReactionPickerTestAnchor, false)
	_, grid := f.picker(t)
	if f.window.Canvas().Focused() != nil && f.focused(t, grid) >= 0 {
		t.Fatalf("a picker opened by mouse took the focus")
	}
	if len(grid.cells) != len(defaultReactionEmojis) || len(f.events) != 0 {
		t.Fatalf("%d cells, events %v", len(grid.cells), f.events)
	}

	fynetest.Tap(grid.cells[5])
	// A stale cell must not report again.
	fynetest.Tap(grid.cells[2])

	if !slices.Equal(f.selected, []string{defaultReactionEmojis[5]}) {
		t.Fatalf("selected %v", f.selected)
	}
	f.assertClosed(t, "selected", "closed")
}

func TestChatReactionPickerByKeyboard(t *testing.T) {
	f := newChatReactionPickerFixture(t, fyne.NewSize(500, 400))
	f.open(chatReactionPickerTestAnchor, true)
	_, grid := f.picker(t)
	at := func(want int) {
		t.Helper()
		if got := f.focused(t, grid); got != want {
			t.Fatalf("focus on %d, want %d", got, want)
		}
	}

	at(0)
	f.press(t, fyne.KeyRight)
	at(1)
	f.press(t, fyne.KeyLeft)
	f.press(t, fyne.KeyLeft)
	at(len(grid.cells) - 1)
	f.press(t, fyne.KeyRight)
	at(0)
	f.press(t, fyne.KeyEnd)
	at(len(grid.cells) - 1)
	f.press(t, fyne.KeyHome)
	at(0)
	f.window.Canvas().FocusNext()
	at(1)
	f.window.Canvas().FocusPrevious()
	at(0)
	if len(f.selected) != 0 {
		t.Fatalf("moving chose %v", f.selected)
	}

	f.press(t, fyne.KeyRight)
	f.press(t, fyne.KeySpace)
	if !slices.Equal(f.selected, []string{defaultReactionEmojis[1]}) {
		t.Fatalf("selected %v", f.selected)
	}
	f.assertClosed(t, "selected", "closed")
}

func TestChatReactionPickerEnterChooses(t *testing.T) {
	for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter} {
		f := newChatReactionPickerFixture(t, fyne.NewSize(500, 400))
		f.open(chatReactionPickerTestAnchor, true)
		f.press(t, key)
		if !slices.Equal(f.selected, []string{defaultReactionEmojis[0]}) {
			t.Fatalf("%s selected %v", key, f.selected)
		}
		f.assertClosed(t, "selected", "closed")
	}
}

func TestChatReactionPickerClosesWithoutChoosing(t *testing.T) {
	ways := map[string]func(*testing.T, *chatReactionPickerFixture){
		"escape on a cell": func(t *testing.T, f *chatReactionPickerFixture) { f.press(t, fyne.KeyEscape) },
		"click outside": func(_ *testing.T, f *chatReactionPickerFixture) {
			fynetest.TapCanvas(f.window.Canvas(), fyne.NewPos(490, 390))
		},
		"the tab": func(_ *testing.T, f *chatReactionPickerFixture) { f.close() },
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			f := newChatReactionPickerFixture(t, fyne.NewSize(500, 400))
			f.open(chatReactionPickerTestAnchor, true)
			_, grid := f.picker(t)
			way(t, f)
			fynetest.Tap(grid.cells[0])
			f.assertClosed(t, "closed")
		})
	}
}

func TestChatReactionPickerStaysInsideTheCanvas(t *testing.T) {
	canvasSize := fyne.NewSize(500, 400)
	anchors := map[string]fyne.Position{
		"top left":     fyne.NewPos(0, 0),
		"top right":    fyne.NewPos(470, 0),
		"bottom left":  fyne.NewPos(0, 370),
		"bottom right": fyne.NewPos(470, 370),
		"middle":       fyne.NewPos(100, 100),
	}
	for name, position := range anchors {
		t.Run(name, func(t *testing.T) {
			f := newChatReactionPickerFixture(t, canvasSize)
			f.open(chatAnchor{Position: position, Size: fyne.NewSize(30, 30)}, false)
			popup, _ := f.picker(t)
			at, size := popup.frame.Position(), popup.frame.Size()
			if at.X < 0 || at.Y < 0 || at.X+size.Width > canvasSize.Width || at.Y+size.Height > canvasSize.Height {
				t.Fatalf("at %v of size %v", at, size)
			}
			// Next to the anchor, not over it.
			below := at.Y >= position.Y+30
			above := at.Y+size.Height <= position.Y
			if !below && !above {
				t.Fatalf("over the anchor: %v", at)
			}
		})
	}
}

func TestChatReactionPickerWrapsInANarrowWindow(t *testing.T) {
	f := newChatReactionPickerFixture(t, fyne.NewSize(200, 400))
	f.open(chatReactionPickerTestAnchor, true)
	popup, grid := f.picker(t)
	columns := grid.columns()
	if columns < 2 || columns >= len(grid.cells) {
		t.Fatalf("%d columns", columns)
	}
	edge := theme.Padding()
	for i, cell := range grid.cells {
		end := cell.Position().X + cell.Size().Width
		if end > popup.frame.Size().Width-2*edge {
			t.Fatalf("cell %d is clipped: %v of %v", i, end, popup.frame.Size())
		}
	}
	if grid.cells[columns].Position().Y <= grid.cells[0].Position().Y {
		t.Fatalf("no second row")
	}

	f.press(t, fyne.KeyDown)
	if got := f.focused(t, grid); got != columns {
		t.Fatalf("Down went to %d of %d columns", got, columns)
	}
	f.press(t, fyne.KeyUp)
	f.press(t, fyne.KeyUp)
	if got := f.focused(t, grid); got != 0 {
		t.Fatalf("Up went to %d", got)
	}
}

// The emoji sits in the middle of its cell, large enough to tell apart.
func TestChatReactionPickerEmojiSitsInItsCell(t *testing.T) {
	f := newChatReactionPickerFixture(t, fyne.NewSize(500, 400))
	f.open(chatReactionPickerTestAnchor, false)
	_, grid := f.picker(t)
	img := f.window.Canvas().Capture()
	for i, cell := range grid.cells {
		// The fallback font of the test painter lacks this one.
		if chatEmojiResource(defaultReactionEmojis[i]) == nil {
			continue
		}
		at := fyne.CurrentApp().Driver().AbsolutePositionForObject(cell)
		face := img.At(int(at.X)+3, int(at.Y)+3)
		var ink image.Rectangle
		for y := int(at.Y); y < int(at.Y+cell.Size().Height); y++ {
			for x := int(at.X); x < int(at.X+cell.Size().Width); x++ {
				if !chatComposerTestSame(img.At(x, y), face) {
					ink = ink.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		dx := float32(ink.Min.X+ink.Max.X)/2 - at.X - cell.Size().Width/2
		dy := float32(ink.Min.Y+ink.Max.Y)/2 - at.Y - cell.Size().Height/2
		if dx < -3 || dx > 3 || dy < -3 || dy > 3 {
			t.Errorf("emoji %d is off the middle by %v, %v", i, dx, dy)
		}
		if ink.Dx() < 13 || ink.Dy() < 13 || ink.Dx() > 24 || ink.Dy() > 24 {
			t.Errorf("emoji %d is drawn %dx%d", i, ink.Dx(), ink.Dy())
		}
	}
}

// Emoji are pictures, so that none is cut, and text where there is no picture.
func TestChatReactionPickerDrawsPictures(t *testing.T) {
	f := newChatReactionPickerFixture(t, fyne.NewSize(500, 400))
	f.open(chatReactionPickerTestAnchor, false)
	_, grid := f.picker(t)
	pictures := 0
	for i, emoji := range defaultReactionEmojis {
		picture, text := grid.pictures[i], grid.cells[i].look.Text
		if resource := chatEmojiResource(emoji); resource != nil {
			pictures++
			if picture.Resource != resource || !picture.Visible() || text != "" {
				t.Errorf("%s: picture %v, text %q", emoji, picture.Resource, text)
			}
		} else if picture.Visible() || text != "\u200b"+emoji {
			t.Errorf("%s: picture %v, text %q", emoji, picture.Resource, text)
		}
		if got := grid.cells[i].AccessibilityLabel(); got != "React with "+emoji {
			t.Errorf("label %q", got)
		}
	}
	if pictures < 13 {
		t.Fatalf("%d pictures", pictures)
	}
	// A click on the picture is one on its cell.
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(grid.cells[5])
	fynetest.TapCanvas(f.window.Canvas(), at.AddXY(grid.cells[5].Size().Width/2, grid.cells[5].Size().Height/2))
	if !slices.Equal(f.selected, []string{defaultReactionEmojis[5]}) {
		t.Fatalf("selected %v", f.selected)
	}
}
