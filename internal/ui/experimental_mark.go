package ui

import (
	"image/color"
	"runtime"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// experimentalFeature is a feature without enough testing in practice. Once it is
// proven, delete its variable: the compiler then lists every mark to remove.
type experimentalFeature struct {
	status  string   // a sentence for the tooltip
	systems []string // GOOS values it concerns; empty means all
}

func (f experimentalFeature) appliesTo(goos string) bool {
	return len(f.systems) == 0 || slices.Contains(f.systems, goos)
}

var (
	// Untested with real hardware.
	experimentalWindowsBluetooth = experimentalFeature{
		status:  "Bluetooth on Windows hasn't been tested with real hardware yet.",
		systems: []string{"windows"},
	}
	// Untested with a real node.
	experimentalMQTTProxy = experimentalFeature{status: "MeshGo's MQTT proxy is an experimental implementation."}
	// Untested with a real node.
	experimentalLANSearch = experimentalFeature{status: "The network search is an experimental implementation."}
	// Untested with a real node and with files from the Android app.
	experimentalProfiles = experimentalFeature{status: "Profile import and export is an experimental implementation."}
	// Untested with a real node and with the Android app.
	experimentalWaypoints = experimentalFeature{status: "Waypoints are an experimental implementation."}
	// Untested with signed messages over real radio.
	experimentalPacketAuthenticity = experimentalFeature{status: "Packet authenticity is an experimental implementation."}
	// Untested with a real mesh.
	experimentalConnections = experimentalFeature{status: "Connections on the map are an experimental implementation."}
)

const (
	experimentalMarkTitle = "Experimental"
	// The log hint is needed: by default there is no log file and no debug output.
	experimentalMarkAdvice = "It may not work as expected. Please report problems with a debug log: " +
		"in App > Maintenance set Log Level to debug, turn on \"Log to file\", press Save. " +
		"To report, open the Source link in App > About."
	experimentalMarkEmoji                   = "🛠️"
	experimentalMarkPictureSize     float32 = 18
	experimentalMarkPadding         float32 = 3
	experimentalMarkTooltipIdleTime         = 15 * time.Second // the text takes a while to read
)

// experimentalMark stands beside the control of an experimental feature and
// tells about it in a tooltip, on hover and on keyboard focus.
type experimentalMark struct {
	widget.BaseWidget

	feature  experimentalFeature
	tooltips *widgets.HoverTooltipManager
	// onEscape is for a mark in a panel which Escape closes; it may be nil.
	onEscape func()

	hovered, focused bool
}

var (
	_ fyne.Focusable    = (*experimentalMark)(nil)
	_ fyne.Accessible   = (*experimentalMark)(nil)
	_ desktop.Hoverable = (*experimentalMark)(nil)
)

// newExperimentalMark makes the mark, hidden where the feature isn't
// experimental on this system.
func newExperimentalMark(dep RuntimeDependencies, feature experimentalFeature) *experimentalMark {
	m := &experimentalMark{feature: feature, tooltips: dep.tooltips}
	m.ExtendBaseWidget(m)
	goos := dep.Platform.OS
	if goos == "" {
		goos = runtime.GOOS
	}
	if !feature.appliesTo(goos) {
		m.Hide()
	}

	return m
}

func (m *experimentalMark) AccessibilityLabel() string {
	return experimentalMarkTitle + "\n" + m.feature.status + "\n" + experimentalMarkAdvice
}

func (m *experimentalMark) AccessibilityRole() fyne.AccessibleRole { return fyne.AccessibleRoleText }

// Hide also drops the focus and tooltip, which would otherwise outlive the mark.
func (m *experimentalMark) Hide() {
	m.tooltips.Hide(m)
	m.hovered = false
	if app := fyne.CurrentApp(); app != nil {
		if c := app.Driver().CanvasForObject(m); c != nil && c.Focused() == fyne.Focusable(m) {
			c.Unfocus()
		}
	}
	m.BaseWidget.Hide()
}

func (m *experimentalMark) FocusGained() {
	m.focused = true
	m.Refresh()
	m.showTooltip()
}

func (m *experimentalMark) FocusLost() {
	m.focused = false
	m.Refresh()
	m.hideTooltipIfLeft()
}

func (m *experimentalMark) TypedRune(rune) {}

func (m *experimentalMark) TypedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyEscape {
		m.tooltips.Hide(m)
		if m.onEscape != nil {
			m.onEscape()
		}
	}
}

func (m *experimentalMark) MouseIn(*desktop.MouseEvent) {
	m.hovered = true
	m.showTooltip()
}

func (m *experimentalMark) MouseMoved(*desktop.MouseEvent) {
	m.tooltips.PointerMoved(m, m.showTooltip)
	m.tooltips.HideAfter(m, experimentalMarkTooltipIdleTime)
}

func (m *experimentalMark) MouseOut() {
	m.hovered = false
	m.hideTooltipIfLeft()
}

// showTooltip starts the timer also with the focus, which a mark can keep for as
// long as the window is open.
func (m *experimentalMark) showTooltip() {
	lines := []chatMessageTooltipLine{chatMessageTooltipColored(experimentalMarkTitle, widgets.WindowColorText, true)}
	lines = append(lines, chatMessageTooltipWrapped(m.feature.status)...)
	lines = append(lines, chatMessageTooltipWrapped(experimentalMarkAdvice)...)
	m.tooltips.Show(m, chatMessageTooltipContent(lines))
	m.tooltips.HideAfter(m, experimentalMarkTooltipIdleTime)
}

// hideTooltipIfLeft keeps the tooltip while the pointer or the focus is on the mark.
func (m *experimentalMark) hideTooltipIfLeft() {
	if !m.hovered && !m.focused {
		m.tooltips.Hide(m)
	}
}

func (m *experimentalMark) CreateRenderer() fyne.WidgetRenderer {
	r := &experimentalMarkRenderer{mark: m, ring: canvas.NewRectangle(color.Transparent)}
	if picture := chatEmojiResource(experimentalMarkEmoji); picture != nil {
		image := canvas.NewImageFromResource(picture)
		image.FillMode = canvas.ImageFillContain
		r.picture = image
	} else {
		// A build without the emoji font.
		r.picture = newNodeGlyphIcon(resources.GlyphWarning, widgets.WindowColorWarn)
	}
	r.Refresh()

	return r
}

type experimentalMarkRenderer struct {
	mark    *experimentalMark
	ring    *canvas.Rectangle
	picture fyne.CanvasObject
}

func (r *experimentalMarkRenderer) Destroy() {}

func (r *experimentalMarkRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.ring, r.picture}
}

// MinSize is as high as a one-line control.
func (r *experimentalMarkRenderer) MinSize() fyne.Size {
	th := r.mark.Theme()
	// A button is as high as its text or icon, whichever is more.
	line := max(
		fyne.MeasureText("M", th.Size(theme.SizeNameText), fyne.TextStyle{}).Height,
		th.Size(theme.SizeNameInlineIcon),
	)

	return fyne.NewSize(
		experimentalMarkPictureSize+2*experimentalMarkPadding,
		max(line+2*th.Size(theme.SizeNameInnerPadding), experimentalMarkPictureSize),
	)
}

func (r *experimentalMarkRenderer) Layout(size fyne.Size) {
	r.ring.Resize(size)
	r.picture.Resize(fyne.NewSquareSize(experimentalMarkPictureSize))
	r.picture.Move(fyne.NewPos(
		(size.Width-experimentalMarkPictureSize)/2, (size.Height-experimentalMarkPictureSize)/2,
	))
}

func (r *experimentalMarkRenderer) Refresh() {
	r.ring.StrokeColor = nodeThemeColor(r.mark.Theme(), widgets.WindowColorFocusBorder)
	r.ring.StrokeWidth = 0
	if r.mark.focused {
		r.ring.StrokeWidth = 2
	}
	r.ring.CornerRadius = chatButtonRadius
	r.ring.Refresh()
	if glyph, ok := r.picture.(*nodeGlyphIcon); ok {
		glyph.sync()
	}
}

// newTooltipScroll is a vertical scroll for a page with marks. Scrolling moves a
// mark away from its open tooltip, so it closes that until the pointer moves.
func newTooltipScroll(tooltips *widgets.HoverTooltipManager, content fyne.CanvasObject) *container.Scroll {
	scroll := container.NewVScroll(content)
	scroll.OnScrolled = func(fyne.Position) { tooltips.Expire() }

	return scroll
}
