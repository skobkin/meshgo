package ui

import (
	"fmt"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/software"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// The row takes no events: the timeline is the only target.
var _ chatRowView = (*chatMessageRow)(nil)

func chatMessageRowTestNew(t *testing.T, data chatMessageData, state chatRowState, width float32) *chatMessageRow {
	t.Helper()
	row := chatMessageRowKind().New().(*chatMessageRow)
	row.Resize(fyne.NewSize(width, chatMessageRowKind().Height(data, width)))
	row.Bind(data, state)

	return row
}

func chatMessageRowTestObjects(row *chatMessageRow) []fyne.CanvasObject {
	return fynetest.WidgetRenderer(row).Objects()
}

func chatMessageRowTestTexts(row *chatMessageRow) string {
	var texts []string
	for _, object := range chatMessageRowTestObjects(row) {
		if text, ok := object.(*canvas.Text); ok && object.Visible() {
			texts = append(texts, text.Text)
		}
	}

	return strings.Join(texts, "|")
}

func chatMessageRowTestSetup(t *testing.T) fyne.App {
	t.Helper()
	app := fynetest.NewTempApp(t)
	refreshFyneCacheClock()

	return app
}

func TestChatMessageRowDrawsInsideItsHeight(t *testing.T) {
	chatMessageRowTestSetup(t)
	for name, data := range chatMessageGeometryTestCases() {
		for _, width := range []float32{230, 415, 687} {
			row := chatMessageRowTestNew(t, data, chatRowState{Hovered: true, Active: true, Highlighted: true}, width)
			bubble, height := row.bubble, row.Size().Height
			if bubble.Position().Y != 0 || bubble.Size().Height != height {
				t.Fatalf("%s at %v: bubble %v high, row %v", name, width, bubble.Size().Height, height)
			}
			left, right := bubble.Position().X, bubble.Position().X+bubble.Size().Width
			// What stands beside the bubble.
			beside := map[fyne.CanvasObject]bool{
				row.highlightBar: true, row.actionsFace: true,
				row.reactIcon.image: true, row.replyIcon.image: true, row.moreIcon.image: true,
			}
			for _, object := range chatMessageRowTestObjects(row) {
				position, size := object.Position(), object.Size()
				outside := position.X < left-0.5 || position.X+size.Width > right+0.5
				if beside[object] {
					outside = position.X < -0.5 || position.X+size.Width > width+0.5
				}
				// The line box of an emoji is higher than its chip.
				slack := float32(0.5)
				if text, ok := object.(*canvas.Text); ok && strings.HasPrefix(text.Text, chatEmojiText("")) {
					slack = 3
				}
				if outside || position.Y < -slack || position.Y+size.Height > height+slack {
					t.Fatalf("%s at %v: %T at %v, %v, bubble %v-%v, height %v", name, width, object, position, size, left, right, height)
				}
			}
		}
	}
}

func TestChatMessageRowReuse(t *testing.T) {
	chatMessageRowTestSetup(t)
	quoted := chatMessageGeometryTestReactions(chatMessageGeometryTestQuote(chatMessageGeometryTestIncoming("Morning"), "SMP", "Morning, btw."), 3)
	plain := chatMessageGeometryTestOutgoing("Bye", domain.MessageStatusSent)
	row := chatMessageRowTestNew(t, quoted, chatRowState{Hovered: true, Highlighted: true}, 687)
	for i, data := range []chatMessageData{plain, quoted, plain} {
		state := chatRowState{}
		row.Resize(fyne.NewSize(687, chatMessageRowKind().Height(data, 687)))
		row.Bind(data, state)
		fresh := chatMessageRowTestNew(t, data, state, 687)
		if got, want := chatMessageRowTestTexts(row), chatMessageRowTestTexts(fresh); got != want {
			t.Fatalf("step %d: texts %q, want %q", i, got, want)
		}
		got, want := chatMessageRowTestObjects(row), chatMessageRowTestObjects(fresh)
		if len(got) != len(want) {
			t.Fatalf("step %d: %d objects, want %d", i, len(got), len(want))
		}
		for n := range got {
			if a, ok := got[n].(*canvas.Text); ok {
				b := want[n].(*canvas.Text)
				if a.Text != b.Text || a.Color != b.Color || a.TextSize != b.TextSize || a.TextStyle != b.TextStyle {
					t.Fatalf("step %d: text %q looks different", i, a.Text)
				}
			}
			if a, ok := got[n].(*canvas.Image); ok {
				if b := want[n].(*canvas.Image); a.Resource.Name() != b.Resource.Name() {
					t.Fatalf("step %d: icon %s, want %s", i, a.Resource.Name(), b.Resource.Name())
				}
			}
			if got[n].Position() != want[n].Position() || got[n].Size() != want[n].Size() {
				t.Fatalf("step %d: object %d %T differs", i, n, got[n])
			}
			if a, ok := got[n].(*canvas.Rectangle); ok {
				b := want[n].(*canvas.Rectangle)
				if a.FillColor != b.FillColor || a.StrokeColor != b.StrokeColor || a.StrokeWidth != b.StrokeWidth ||
					a.CornerRadius != b.CornerRadius || a.TopLeftCornerRadius != b.TopLeftCornerRadius ||
					a.TopRightCornerRadius != b.TopRightCornerRadius {
					t.Fatalf("step %d: object %d looks different", i, n)
				}
			}
		}
	}
}

func TestChatMessageRowHits(t *testing.T) {
	chatMessageRowTestSetup(t)
	data := chatMessageGeometryTestReactions(chatMessageGeometryTestQuote(chatMessageGeometryTestIncoming("Morning"), "SMP", "Morning, btw."), 2)
	out := chatMessageGeometryTestOutgoing("Bye", domain.MessageStatusSent)
	for _, c := range []struct {
		data  chatMessageData
		areas []chatRowArea
	}{
		{data, []chatRowArea{chatRowBubble, chatRowSender, chatRowQuote, chatRowIndicator, chatRowTime, chatRowReaction, chatRowAttempt, chatRowReact, chatRowReply, chatRowMore}},
		{out, []chatRowArea{chatRowBubble, chatRowStatus, chatRowTime, chatRowReact, chatRowReply, chatRowMore}},
	} {
		row := chatMessageRowTestNew(t, c.data, chatRowState{Hovered: true}, 687)
		for _, area := range c.areas {
			hit, ok := row.AreaBounds(area)
			if !ok || hit.Area != area {
				t.Fatalf("no bounds of area %d", area)
			}
			at := hit.Position.AddXY(hit.Size.Width/2, hit.Size.Height/2)
			if area == chatRowBubble {
				at = hit.Position.AddXY(2, hit.Size.Height-2)
			}
			got := row.Hit(at)
			if got.Area != area || got.Position != hit.Position || got.Size != hit.Size || got.Emoji != hit.Emoji {
				t.Fatalf("area %d: hit %+v, bounds %+v", area, got, hit)
			}
			if area != chatRowBubble && got.Tooltip == nil {
				t.Fatalf("area %d: no tooltip", area)
			}
			if got.Tooltip != nil && got.Tooltip() == nil {
				t.Fatalf("area %d: empty tooltip", area)
			}
		}
		if hit := row.Hit(fyne.NewPos(-1, -1)); hit.Area != chatRowNowhere {
			t.Fatalf("outside: %+v", hit)
		}
		if _, ok := row.AreaBounds(chatRowNowhere); ok {
			t.Fatalf("nowhere has no bounds")
		}
	}
}

func TestChatMessageRowActions(t *testing.T) {
	chatMessageRowTestSetup(t)
	data := chatMessageGeometryTestIncoming("Morning")
	row := chatMessageRowTestNew(t, data, chatRowState{}, 687)
	react, ok := row.AreaBounds(chatRowReact)
	if !ok {
		t.Fatalf("the keyboard needs the bounds of actions which are not shown")
	}
	center := react.Position.AddXY(react.Size.Width/2, react.Size.Height/2)
	if hit := row.Hit(center); hit.Area != chatRowNowhere {
		t.Fatalf("hidden actions can't be hit: %+v", hit)
	}
	hidden := len(chatMessageRowTestObjects(row))
	for _, state := range []chatRowState{{Hovered: true}, {Active: true}} {
		row.Bind(data, state)
		if len(chatMessageRowTestObjects(row)) <= hidden || row.Hit(center).Area != chatRowReact {
			t.Fatalf("expected actions for %+v", state)
		}
	}
	row.Bind(data, chatRowState{Hovered: true, SendBlocked: true})
	bubble, _ := row.AreaBounds(chatRowBubble)
	if hit := row.Hit(center); hit.Area != chatRowBubble || hit.Position != bubble.Position || hit.Size != bubble.Size {
		t.Fatalf("a blocked chat can't react: %+v", hit)
	}
	if got := toNRGBA(nodeThemeColor(theme.Current(), row.reactIcon.resource.colorName)); got != toNRGBA(nodeThemeColor(theme.Current(), widgets.WindowColorDisabled)) {
		t.Fatalf("expected a dimmed React, got %v", got)
	}
}

func TestChatMessageRowMarks(t *testing.T) {
	chatMessageRowTestSetup(t)
	data := chatMessageGeometryTestIncoming("Morning")
	row := chatMessageRowTestNew(t, data, chatRowState{}, 687)
	plain := len(chatMessageRowTestObjects(row))
	if row.bubble.StrokeWidth != 0 {
		t.Fatalf("no outline without a mark")
	}
	row.Bind(data, chatRowState{Highlighted: true})
	if row.bubble.StrokeWidth == 0 || len(chatMessageRowTestObjects(row)) <= plain {
		t.Fatalf("a highlight needs a shape, not only a color")
	}
	row.Bind(data, chatRowState{Active: true})
	if row.bubble.StrokeWidth == 0 {
		t.Fatalf("the active message needs an outline")
	}
}

func TestChatMessageRowFollowsThemeAndTextSize(t *testing.T) {
	app := chatMessageRowTestSetup(t)
	data := chatMessageGeometryTestQuote(chatMessageGeometryTestIncoming("Morning"), "SMP", "Morning, btw.")
	row := chatMessageRowTestNew(t, data, chatRowState{}, 687)
	normal := row.Size().Height
	before := row.bubble.FillColor

	// A spare row is out of the tree and hears nothing of the change.
	app.Settings().SetTheme(chatMessageRowTestTheme{Theme: theme.DefaultTheme(), text: 24})
	refreshFyneCacheClock()
	height := chatMessageRowKind().Height(data, 687)
	if height < normal*1.4 {
		t.Fatalf("height %v at a larger text, %v before", height, normal)
	}
	row.Resize(fyne.NewSize(687, height))
	row.Bind(data, chatRowState{})
	if row.bubble.FillColor == before {
		t.Fatalf("expected the colors of the new theme")
	}
	fresh := chatMessageRowTestNew(t, data, chatRowState{}, 687)
	if chatMessageRowTestTexts(row) != chatMessageRowTestTexts(fresh) || row.bubble.Size() != fresh.bubble.Size() ||
		row.body[0].TextSize != 24 {
		t.Fatalf("a reused row differs from a new one")
	}
}

// chatMessageRowTestTheme is a light theme with another text size.
type chatMessageRowTestTheme struct {
	fyne.Theme
	text float32
}

func (t chatMessageRowTestTheme) Size(name fyne.ThemeSizeName) float32 {
	if name == theme.SizeNameText {
		return t.text
	}

	return t.Theme.Size(name)
}

func (t chatMessageRowTestTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	return t.Theme.Color(name, theme.VariantLight)
}

// The emoji of a chip is in its middle and large enough to be read.
func TestChatMessageRowChipEmojiSitsInItsChip(t *testing.T) {
	chatMessageRowTestSetup(t)
	data := chatMessageGeometryTestIncoming("ok")
	data.Reactions = []chatReaction{{Emoji: "🤔", Voters: []chatVoter{{ID: "!1", Name: "a"}}}}
	row := chatMessageRowTestNew(t, data, chatRowState{}, 415)
	window := fynetest.NewTempWindow(t, container.NewWithoutLayout(row))
	window.SetPadded(false)
	window.Resize(row.Size())
	// Enlarged, so that the soft edges don't hide a unit of the emoji.
	window.Canvas().(software.WindowlessCanvas).SetScale(4)
	shot := window.Canvas().Capture()
	chip := row.geometry.Chips[0].Box
	scale := float32(shot.Bounds().Dx()) / window.Canvas().Size().Width

	top, bottom := float32(1e6), float32(0)
	for y := int((chip.Y - 4) * scale); y < int((chip.Y+chip.H+4)*scale); y++ {
		for x := int((chip.X + 2) * scale); x < int((chip.X+chip.W-2)*scale); x++ {
			// The face of the emoji is yellow, unlike the bubble and the chip.
			if c := toNRGBA(shot.At(x, y)); c.R > 200 && c.G > 150 && c.B < 120 {
				top, bottom = min(top, float32(y)/scale), max(bottom, float32(y+1)/scale)
			}
		}
	}
	if bottom-top < 13.5 || top < chip.Y || bottom > chip.Y+chip.H || math.Abs(float64((top+bottom)/2-(chip.Y+chip.H/2))) > 2 {
		t.Fatalf("emoji drawn from %v to %v in a chip from %v to %v", top, bottom, chip.Y, chip.Y+chip.H)
	}
}

func TestChatMessageRowMarksTheHoveredAction(t *testing.T) {
	chatMessageRowTestSetup(t)
	data := chatMessageGeometryTestIncoming("Morning")
	row := chatMessageRowTestNew(t, data, chatRowState{Hovered: true}, 687)
	places := func() []string {
		var out []string
		for _, object := range chatMessageRowTestObjects(row) {
			if object != fyne.CanvasObject(row.hoverMark) {
				out = append(out, fmt.Sprintf("%T %v %v", object, object.Position(), object.Size()))
			}
		}

		return out
	}
	plain := places()
	marked := func() bool { return slices.Contains(chatMessageRowTestObjects(row), fyne.CanvasObject(row.hoverMark)) }
	if marked() {
		t.Fatalf("no mark without a hovered action")
	}
	for _, area := range []chatRowArea{chatRowReact, chatRowReply, chatRowMore} {
		row.Bind(data, chatRowState{Hovered: true, HoverArea: area})
		bounds, _ := row.AreaBounds(area)
		if !marked() || row.hoverMark.Position() != bounds.Position || row.hoverMark.Size() != bounds.Size {
			t.Fatalf("area %d: mark at %v %v, want %+v", area, row.hoverMark.Position(), row.hoverMark.Size(), bounds)
		}
		if !slices.Equal(places(), plain) {
			t.Fatalf("area %d: the mark moved something", area)
		}
		// The icon is above the mark.
		objects := chatMessageRowTestObjects(row)
		if slices.Index(objects, fyne.CanvasObject(row.hoverMark)) > slices.Index(objects, fyne.CanvasObject(row.reactIcon.image)) {
			t.Fatalf("area %d: the mark covers the icons", area)
		}
	}
	for name, state := range map[string]chatRowState{
		"dimmed":        {Hovered: true, HoverArea: chatRowReact, SendBlocked: true},
		"dimmed reply":  {Hovered: true, HoverArea: chatRowReply},
		"not an action": {Hovered: true, HoverArea: chatRowBubble},
		"not shown":     {HoverArea: chatRowMore},
	} {
		shown := data
		shown.Actions.Reply = name != "dimmed reply"
		row.Bind(shown, state)
		if marked() {
			t.Fatalf("%s: expected no mark", name)
		}
	}
}

func TestChatMessageRowDrawsDeliveryTransportAndSignal(t *testing.T) {
	app := chatMessageRowTestSetup(t)
	th := app.Settings().Theme()
	drawn := func(row *chatMessageRow, object fyne.CanvasObject) bool {
		return slices.Contains(chatMessageRowTestObjects(row), object)
	}
	icon := func(t *testing.T, row *chatMessageRow, got chatMessageRowIcon, glyph resources.Glyph, colorName fyne.ThemeColorName) {
		t.Helper()
		if got.image == nil || !drawn(row, got.image) {
			t.Fatal("expected an icon")
		}
		if got.resource.glyph != glyph || got.resource.colorName != colorName {
			t.Fatalf("expected %s in %s, got %s in %s", glyph, colorName, got.resource.glyph, got.resource.colorName)
		}
	}

	statuses := []struct {
		name   string
		status domain.MessageStatus
		glyph  resources.Glyph
		color  fyne.ThemeColorName
	}{
		{"pending", domain.MessageStatusPending, resources.GlyphClock, widgets.ChatColorMetaOut},
		{"sent", domain.MessageStatusSent, resources.GlyphCheck, widgets.WindowColorAccent},
		{"acknowledged", domain.MessageStatusAcked, resources.GlyphDoubleCheck, widgets.WindowColorAccent},
		{"failed", domain.MessageStatusFailed, resources.GlyphWarning, widgets.WindowColorBad},
	}
	for _, tc := range statuses {
		t.Run(tc.name, func(t *testing.T) {
			row := chatMessageRowTestNew(t, chatMessageGeometryTestOutgoing("x", tc.status), chatRowState{}, 687)
			icon(t, row, row.statusIcon, tc.glyph, tc.color)
		})
	}

	transports := []struct {
		name      string
		transport chatTransport
		glyph     resources.Glyph
		color     fyne.ThemeColorName
	}{
		{"radio", chatTransportRadio, resources.GlyphRadio, widgets.WindowColorMuted},
		{"MQTT", chatTransportMQTT, resources.GlyphCloud, widgets.ChatColorAuthor3},
	}
	for _, tc := range transports {
		t.Run(tc.name, func(t *testing.T) {
			data := chatMessageGeometryTestIncoming("x")
			data.Transport = tc.transport
			row := chatMessageRowTestNew(t, data, chatRowState{}, 687)
			icon(t, row, row.transportIcon, tc.glyph, tc.color)
			if !drawn(row, row.nameText) || !row.nameText.TextStyle.Bold {
				t.Fatal("expected the sender in bold")
			}
		})
	}

	t.Run("signature", func(t *testing.T) {
		data := chatMessageGeometryTestIncoming("x")
		data.Signed = true
		row := chatMessageRowTestNew(t, data, chatRowState{}, 687)
		icon(t, row, row.shieldIcon, resources.GlyphShield, widgets.WindowColorGood)
		hit, ok := row.AreaBounds(chatRowIndicator)
		if !ok || hit.Position.X > row.geometry.Shield.X {
			t.Fatalf("the shield is not part of the indicator: %+v %+v", hit, row.geometry.Shield)
		}
		// A reused row must not keep it.
		row.Bind(chatMessageGeometryTestIncoming("x"), chatRowState{})
		if drawn(row, row.shieldIcon.image) {
			t.Fatal("an unsigned message has a shield")
		}
	})

	signals := []struct {
		name  string
		rssi  int
		snr   float64
		bars  int
		color fyne.ThemeColorName
	}{
		{"good", -80, 5, 3, nodeColorGood},
		{"fair", -120, -10, 2, nodeColorFair},
		{"bad", -130, -20, 1, nodeColorBad},
	}
	for _, tc := range signals {
		t.Run(tc.name, func(t *testing.T) {
			data := chatMessageGeometryTestIncoming("x")
			data.RSSI, data.SNR = &tc.rssi, &tc.snr
			row := chatMessageRowTestNew(t, data, chatRowState{}, 687)
			dim := nodeThemeColor(th, widgets.ChatColorSignalDim)
			lit := 0
			for i, bar := range row.bars {
				if !drawn(row, bar) {
					t.Fatalf("expected bar %d", i)
				}
				if bar.FillColor == dim {
					continue
				}
				lit++
				if bar.FillColor != nodeThemeColor(th, tc.color) {
					t.Fatalf("expected bar %d in %s, got %v", i, tc.color, bar.FillColor)
				}
			}
			if lit != tc.bars {
				t.Fatalf("expected %d lit bars, got %d", tc.bars, lit)
			}
		})
	}
}
