package ui

import (
	"image/color"
	"math"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func nodeWidgetTestRenderer[R fyne.WidgetRenderer](t *testing.T, w fyne.Widget) R {
	t.Helper()
	renderer, ok := fynetest.TempWidgetRenderer(t, w).(R)
	if !ok {
		t.Fatalf("unexpected renderer of %T", w)
	}

	return renderer
}

func TestNodeWidgetsFollowThemeSwitch(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := newTracerouteTestApp(t, 1)
	text := newThemedText("name", theme.ColorNamePlaceHolder)
	bars := newNodeSignalBars(domain.SignalFair)
	battery := newNodeBattery(nodePowerView{Kind: nodePowerPercent, Percent: 50})
	local, infra := newNodeTag(nodeTagLocal), newNodeTag(nodeTagInfra)
	badge, localBadge := newNodeShortBadge(false), newNodeShortBadge(true)
	badge.set("ALEX", false)
	localBadge.set("smp", true)
	card := newNodeCard(widget.NewLabel("content"), 15, 12)
	window := fynetest.NewTempWindow(t, container.NewVBox(text, bars, battery, local, infra, badge, localBadge, card))
	window.Resize(fyne.NewSize(300, 400))

	textDrawn := themedTextDrawn(t, text)
	barsDrawn := nodeWidgetTestRenderer[*nodeSignalBarsRenderer](t, bars)
	batteryDrawn := nodeWidgetTestRenderer[*nodeBatteryRenderer](t, battery)
	localDrawn := nodeWidgetTestRenderer[*nodeTagRenderer](t, local)
	infraDrawn := nodeWidgetTestRenderer[*nodeTagRenderer](t, infra)
	badgeDrawn := nodeWidgetTestRenderer[*nodeShortBadgeRenderer](t, badge)
	localBadgeDrawn := nodeWidgetTestRenderer[*nodeShortBadgeRenderer](t, localBadge)
	cardDrawn := nodeWidgetTestRenderer[*nodeCardRenderer](t, card)
	baseBadge := badge.MinSize()

	for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
		palette := nodePaletteDark
		if variant == theme.VariantLight {
			palette = nodePaletteLight
		}
		th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1.5}
		app.Settings().SetTheme(th)
		themed := func(name fyne.ThemeColorName) color.Color { return th.Color(name, variant) }
		window := func(name fyne.ThemeColorName) color.Color { return nodeThemeColor(th, name) }
		size := th.Size(theme.SizeNameText)

		if textDrawn.Color != toNRGBA(themed(theme.ColorNamePlaceHolder)) || textDrawn.TextSize != size {
			t.Errorf("variant %d: text %v %v", variant, textDrawn.Color, textDrawn.TextSize)
		}
		if barsDrawn.bars[1].FillColor != toNRGBA(nodeThemeColor(th, nodeColorFair)) {
			t.Errorf("variant %d: lit bar %v", variant, barsDrawn.bars[1].FillColor)
		}
		if barsDrawn.bars[2].FillColor != window(widgets.WindowColorDivider) {
			t.Errorf("variant %d: unused bar %v", variant, barsDrawn.bars[2].FillColor)
		}
		if batteryDrawn.level.FillColor != toNRGBA(nodeThemeColor(th, nodeColorMuted)) {
			t.Errorf("variant %d: battery %v", variant, batteryDrawn.level.FillColor)
		}
		if localDrawn.label.Color != toNRGBA(window(widgets.WindowColorAccent)) ||
			localDrawn.background.StrokeColor != window(widgets.WindowColorLocalBorder) {
			t.Errorf("variant %d: local tag %v", variant, localDrawn.label.Color)
		}
		if infraDrawn.label.Color != toNRGBA(palette.infraText) || infraDrawn.background.FillColor != toNRGBA(palette.infraFill) {
			t.Errorf("variant %d: INFRA tag %v", variant, infraDrawn.label.Color)
		}
		if badgeDrawn.background.FillColor != toNRGBA(window(widgets.WindowColorHeader)) || badgeDrawn.label.Color != toNRGBA(window(widgets.WindowColorText)) {
			t.Errorf("variant %d: badge %v", variant, badgeDrawn.label.Color)
		}
		if localBadgeDrawn.background.FillColor != toNRGBA(window(widgets.WindowColorSelected)) ||
			localBadgeDrawn.label.Color != toNRGBA(window(widgets.WindowColorAccent)) {
			t.Errorf("variant %d: local badge %v", variant, localBadgeDrawn.label.Color)
		}
		if cardDrawn.background.FillColor != toNRGBA(palette.cardFill) || cardDrawn.background.StrokeColor != toNRGBA(palette.cardBorder) {
			t.Errorf("variant %d: card %v", variant, cardDrawn.background.FillColor)
		}
		if got := badge.MinSize(); got.Width != baseBadge.Width*1.5 {
			t.Errorf("variant %d: badge doesn't grow with text: %v", variant, got)
		}
	}
}

func TestNodeBatteryLevel(t *testing.T) {
	newTracerouteTestApp(t, 1)
	battery := newNodeBattery(nodePowerView{})
	drawn := nodeWidgetTestRenderer[*nodeBatteryRenderer](t, battery)
	battery.Resize(battery.MinSize())
	if drawn.level.Visible() {
		t.Error("unknown power has a level")
	}
	battery.setPower(nodePower(new(uint32(100))))
	full := drawn.level.Size().Width
	battery.setPower(nodePower(new(uint32(10))))
	if !drawn.level.Visible() || drawn.level.Size().Width >= full/2 || drawn.level.FillColor != toNRGBA(nodeThemeColor(battery.Theme(), nodeColorBad)) {
		t.Errorf("low level: width %v of %v, color %v", drawn.level.Size().Width, full, drawn.level.FillColor)
	}
	battery.setPower(nodePower(new(uint32(0))))
	if drawn.level.Visible() {
		t.Error("0% has a level")
	}
}

func TestNodeShortBadgeCutsLongNames(t *testing.T) {
	newTracerouteTestApp(t, 1)
	badge := newNodeShortBadge(false)
	drawn := nodeWidgetTestRenderer[*nodeShortBadgeRenderer](t, badge)
	badge.Resize(badge.MinSize())
	badge.set("WWWWWWWW", false)

	if drawn.label.Text == "WWWWWWWW" || drawn.label.MinSize().Width > nodeBadgeSize.Width {
		t.Errorf("not cut: %q", drawn.label.Text)
	}
	if badge.MinSize() != nodeBadgeSize {
		t.Errorf("size %v", badge.MinSize())
	}
}

func TestNodeSignalBarsQuality(t *testing.T) {
	newTracerouteTestApp(t, 1)
	bars := newNodeSignalBars(domain.SignalUnknown)
	drawn := nodeWidgetTestRenderer[*nodeSignalBarsRenderer](t, bars)
	lit := func() int {
		count := 0
		for _, bar := range drawn.bars {
			if bar.FillColor != nodeThemeColor(bars.Theme(), widgets.WindowColorDivider) {
				count++
			}
		}

		return count
	}
	for quality, want := range map[domain.SignalQuality]int{
		domain.SignalGood: 3, domain.SignalBad: 1, domain.SignalFair: 2, domain.SignalUnknown: 0,
	} {
		bars.setQuality(quality)
		if got := lit(); got != want {
			t.Errorf("quality %v: %d lit bars, want %d", quality, got, want)
		}
	}
}

func TestNodeShortBadgeFitsFourWideCharacters(t *testing.T) {
	app := newTracerouteTestApp(t, 1)
	for _, textScale := range []float32{1, 1.5} {
		app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: textScale})
		for _, large := range []bool{false, true} {
			badge := newNodeShortBadge(large)
			drawn := nodeWidgetTestRenderer[*nodeShortBadgeRenderer](t, badge)
			badge.Resize(badge.MinSize())
			for _, name := range []string{"WWWW", "MMMM", "WMWM", "ALEX"} {
				badge.set(name, false)
				if drawn.label.Text != name || drawn.label.MinSize().Width > badge.MinSize().Width {
					t.Errorf("scale %v, large %v: %q drawn as %q, %v wide", textScale, large, name, drawn.label.Text, drawn.label.MinSize().Width)
				}
			}
			// The smaller size doesn't stick to a name that fits.
			badge.set("ab", false)
			if drawn.label.TextSize != badge.look().textSize {
				t.Errorf("scale %v, large %v: size %v kept", textScale, large, drawn.label.TextSize)
			}
		}
	}
}

// nodeColorTestContrast is the WCAG contrast ratio of two opaque colors.
func nodeColorTestContrast(a, b color.Color) float64 {
	luminance := func(c color.Color) float64 {
		n := toNRGBA(c)
		linear := func(v uint8) float64 {
			s := float64(v) / 0xff
			if s <= 0.04045 {
				return s / 12.92
			}

			return math.Pow((s+0.055)/1.055, 2.4)
		}

		return 0.2126*linear(n.R) + 0.7152*linear(n.G) + 0.0722*linear(n.B)
	}
	high, low := luminance(a), luminance(b)
	if high < low {
		high, low = low, high
	}

	return (high + 0.05) / (low + 0.05)
}

func TestNodeColors(t *testing.T) {
	app := newTracerouteTestApp(t, 1)
	for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
		th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1}
		app.Settings().SetTheme(th)
		backgrounds := map[string]color.Color{
			"card":                  currentNodePalette(th).cardFill,
			"highlighted local row": nodesRowHighlight(th, true),
		}
		for _, name := range []fyne.ThemeColorName{
			widgets.WindowColorContent, widgets.WindowColorHeader, widgets.WindowColorSelected,
			widgets.WindowColorSidebar, widgets.WindowColorHover,
		} {
			backgrounds[string(name)] = nodeThemeColor(th, name)
		}
		for _, name := range []fyne.ThemeColorName{
			widgets.WindowColorText, widgets.WindowColorAccent,
			nodeColorGood, nodeColorFair, nodeColorBad, nodeColorMuted,
		} {
			for where, background := range backgrounds {
				if ratio := nodeColorTestContrast(nodeThemeColor(th, name), background); ratio < 4.5 {
					t.Errorf("variant %d: %s on %s: contrast %.2f", variant, name, where, ratio)
				}
			}
		}
	}
}

// A theme change doesn't reach widgets out of the tree, so binding the values
// they already have must redraw them.
func TestNodeWidgetsRebindAfterDetachedThemeChange(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := newTracerouteTestApp(t, 1)
	power := nodePower(new(uint32(50)))
	text := newThemedText("name", nodeColorMuted)
	bars := newNodeSignalBars(domain.SignalGood)
	battery := newNodeBattery(power)
	tag := newNodeTag(nodeTagInfra)
	badge := newNodeShortBadge(false)
	badge.set("ALEX", false)
	icon := newNodeGlyphIcon(resources.GlyphPlug, nodeColorMuted)
	window := fynetest.NewTempWindow(t, container.NewVBox(text, bars, battery, tag, badge, icon))
	window.Resize(fyne.NewSize(300, 400))
	textDrawn := themedTextDrawn(t, text)
	barsDrawn := nodeWidgetTestRenderer[*nodeSignalBarsRenderer](t, bars)
	batteryDrawn := nodeWidgetTestRenderer[*nodeBatteryRenderer](t, battery)
	tagDrawn := nodeWidgetTestRenderer[*nodeTagRenderer](t, tag)
	badgeDrawn := nodeWidgetTestRenderer[*nodeShortBadgeRenderer](t, badge)
	iconDrawn := nodeWidgetTestRenderer[*nodeGlyphIconRenderer](t, icon)

	window.SetContent(widget.NewLabel("elsewhere"))
	th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight, textScale: 1.5}
	app.Settings().SetTheme(th)
	muted := toNRGBA(nodeThemeColor(th, nodeColorMuted))
	if textDrawn.Color == muted {
		t.Fatal("the theme switch reached a detached widget")
	}
	// A resize before the rebind must not spoil the cache for the new color.
	icon.Resize(icon.Size().AddWidthHeight(4, 4))

	text.SetText("name")
	bars.setQuality(domain.SignalGood)
	battery.setPower(power)
	tag.sync()
	badge.set("ALEX", false)
	icon.sync()

	size := th.Size(theme.SizeNameText)
	if textDrawn.Color != muted || textDrawn.TextSize != size {
		t.Errorf("text %v %v", textDrawn.Color, textDrawn.TextSize)
	}
	if barsDrawn.bars[0].FillColor != toNRGBA(nodeThemeColor(th, nodeColorGood)) {
		t.Errorf("bars %v", barsDrawn.bars[0].FillColor)
	}
	if batteryDrawn.level.FillColor != muted {
		t.Errorf("battery %v", batteryDrawn.level.FillColor)
	}
	if tagDrawn.label.Color != toNRGBA(nodePaletteLight.infraText) || tagDrawn.label.TextSize != size-3 {
		t.Errorf("tag %v %v", tagDrawn.label.Color, tagDrawn.label.TextSize)
	}
	if badgeDrawn.background.FillColor != toNRGBA(nodeThemeColor(th, widgets.WindowColorHeader)) || badgeDrawn.label.TextSize != size-1 {
		t.Errorf("badge %v %v", badgeDrawn.background.FillColor, badgeDrawn.label.TextSize)
	}
	nodeGlyphTestCheck(t, "rebound icon", iconDrawn.image.Image, muted)
	fresh := canvas.NewImageFromResource(newNodeGlyph(resources.GlyphPlug, nodeColorMuted))
	fresh.Resize(icon.Size())
	fresh.Refresh()
	nodeGlyphTestCheck(t, "fresh image", fresh.Image, muted)
}

// Fyne drops the renderers of widgets unused for a while, and makes new ones
// without a layout of an unchanged size.
func TestNodeWidgetsRecreatedRendererDraws(t *testing.T) {
	newTracerouteTestApp(t, 1)
	text := newThemedText("A rather long node name", "")
	text.Truncate = true
	text.Resize(fyne.NewSize(60, 20))
	card := newNodeCard(widget.NewLabel("content"), 15, 12)
	card.Resize(fyne.NewSize(200, 80))
	var first []fyne.WidgetRenderer
	// The subtest's end destroys the renderers.
	t.Run("first", func(t *testing.T) {
		first = []fyne.WidgetRenderer{fynetest.TempWidgetRenderer(t, text), fynetest.TempWidgetRenderer(t, card)}
	})

	textRenderer := nodeWidgetTestRenderer[*themedTextRenderer](t, text)
	cardRenderer := nodeWidgetTestRenderer[*nodeCardRenderer](t, card)
	if textRenderer == first[0] || cardRenderer == first[1] {
		t.Fatal("renderers were not recreated")
	}
	if drawn := textRenderer.drawn; !strings.HasSuffix(drawn.Text, "…") || drawn.Size().Width != 60 {
		t.Errorf("text %q, width %v", drawn.Text, drawn.Size().Width)
	}
	if got := cardRenderer.background.Size(); got != card.Size() {
		t.Errorf("card background %v", got)
	}
}
