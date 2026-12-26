package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// chatTimelineTheme is the app's theme without the shadows, which Fyne's scroll
// draws at its edges and offers no way to turn off.
type chatTimelineTheme struct{}

func (chatTimelineTheme) base() fyne.Theme { return fyne.CurrentApp().Settings().Theme() }

func (t chatTimelineTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNameShadow {
		return color.Transparent
	}

	return t.base().Color(name, variant)
}

func (t chatTimelineTheme) Font(style fyne.TextStyle) fyne.Resource { return t.base().Font(style) }

func (t chatTimelineTheme) Icon(name fyne.ThemeIconName) fyne.Resource { return t.base().Icon(name) }

func (t chatTimelineTheme) Size(name fyne.ThemeSizeName) float32 { return t.base().Size(name) }

func (t *chatTimeline) refreshSurface() {
	placing := t.placing
	t.placing = true
	t.surface.Refresh()
	t.placing = placing
}

// keepShadowsOff brings the theme back, which Fyne drops after a widget was
// hidden for a minute.
func (t *chatTimeline) keepShadowsOff() {
	variant := fyne.CurrentApp().Settings().ThemeVariant()
	if _, _, _, a := theme.CurrentForWidget(t.scroll).Color(theme.ColorNameShadow, variant).RGBA(); a != 0 {
		t.refreshSurface()
	}
}

// chatTimelineWheel lies over the scroll to learn of wheel turns which move
// nothing, of which the scroll tells nobody.
type chatTimelineWheel struct {
	widget.BaseWidget

	timeline *chatTimeline
}

var _ fyne.Scrollable = (*chatTimelineWheel)(nil)

func newChatTimelineWheel(t *chatTimeline) *chatTimelineWheel {
	w := &chatTimelineWheel{timeline: t}
	w.ExtendBaseWidget(w)

	return w
}

func (w *chatTimelineWheel) Scrolled(event *fyne.ScrollEvent) {
	t := w.timeline
	before := t.scroll.Offset
	t.scroll.Scrolled(event)
	// A scroll which moved has told already.
	if t.scroll.Offset == before {
		t.interacted()
	}
}

func (w *chatTimelineWheel) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(&fyne.Container{})
}
