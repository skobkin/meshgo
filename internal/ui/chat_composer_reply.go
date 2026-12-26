//nolint:unused // The tab of the later stages uses it.
package ui

import (
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatComposerStripHeight float32 = 23
	chatComposerBarWidth    float32 = 3
	chatComposerIconSize    float32 = 16
	chatComposerCancelWidth float32 = 28
	chatComposerTipWidth    float32 = 320
	chatComposerUnavailable         = "Original message unavailable"
)

// chatComposerStrip shows what is being replied to, above the entry.
type chatComposerStrip struct {
	widget.BaseWidget

	reply    chatComposerReply
	tooltips *widgets.HoverTooltipManager

	bar          *canvas.Rectangle
	icon         *nodeGlyphIcon
	sender, text *themedText
	cancel       *chatButton
}

var _ desktop.Hoverable = (*chatComposerStrip)(nil)

func newChatComposerStrip(composer *chatComposer, tooltips *widgets.HoverTooltipManager) *chatComposerStrip {
	s := &chatComposerStrip{
		tooltips: tooltips,
		bar:      canvas.NewRectangle(color.Transparent),
		icon:     newNodeGlyphIcon(resources.GlyphReply, widgets.WindowColorMuted),
		sender:   newThemedText("", widgets.WindowColorMuted),
		text:     newThemedText("", widgets.WindowColorMuted),
	}
	s.sender.SizeOffset, s.text.SizeOffset = -1, -1
	s.sender.Style = fyne.TextStyle{Bold: true}
	s.sender.Truncate, s.text.Truncate = true, true
	s.cancel = newChatButton("Cancel reply", chatButtonLook{
		Glyph:     resources.GlyphClose,
		GlyphSize: chatComposerIconSize,
		Size:      fyne.NewSize(chatComposerCancelWidth, chatComposerStripHeight),
	}, func(fyne.Focusable) {
		if composer.Visible() && composer.events.CancelReply != nil {
			composer.events.CancelReply()
		}
		composer.Focus()
	})
	s.cancel.onEscape = composer.escape
	s.cancel.SetTooltips(tooltips)
	s.ExtendBaseWidget(s)

	return s
}

// Hide also closes the tooltip, which Fyne would leave.
func (s *chatComposerStrip) Hide() {
	s.tooltips.Hide(s)
	s.BaseWidget.Hide()
}

func (s *chatComposerStrip) bind(reply chatComposerReply) {
	s.tooltips.Hide(s)
	s.reply = reply
	s.sender.Text = reply.Sender
	s.text.Text = compactWhitespace(reply.Text)
	if !reply.Available {
		s.text.Text = chatComposerUnavailable
	}
	s.sender.ColorName = s.accent()
	s.sender.Refresh()
	s.text.Refresh()
	s.Refresh()
}

func (s *chatComposerStrip) accent() fyne.ThemeColorName {
	if !s.reply.Available || s.reply.SenderID == "" {
		return widgets.WindowColorMuted
	}

	return widgets.ChatAuthorColor(s.reply.SenderID)
}

func (s *chatComposerStrip) tip() string {
	text := s.text.Text
	if s.reply.Available {
		text = s.reply.Text
	}
	if s.reply.Sender != "" {
		text = s.reply.Sender + "\n" + text
	}

	return text
}

func (s *chatComposerStrip) MouseIn(*desktop.MouseEvent) {
	s.showTooltip()
}

func (s *chatComposerStrip) MouseMoved(*desktop.MouseEvent) {
	s.tooltips.PointerMoved(s, s.showTooltip)
}

func (s *chatComposerStrip) MouseOut() { s.tooltips.Hide(s) }

func (s *chatComposerStrip) showTooltip() {
	s.tooltips.Show(s, chatComposerTooltip(s.tip(), s.Theme()))
	s.tooltips.HideWhenIdle(s)
}

// chatComposerTooltip wraps the text of a tooltip. A wrapping label would make
// the bubble as narrow as it can.
func chatComposerTooltip(text string, th fyne.Theme) fyne.CanvasObject {
	return widget.NewLabel(chatComposerTooltipText(text, th))
}

func chatComposerTooltipText(text string, th fyne.Theme) string {
	lines := wrapChatText(text, chatComposerTipWidth, th.Size(theme.SizeNameText), fyne.TextStyle{})
	shown := make([]string, len(lines))
	for i, line := range lines {
		shown[i] = line.Text
	}

	return strings.Join(shown, "\n")
}

func (s *chatComposerStrip) CreateRenderer() fyne.WidgetRenderer {
	r := &chatComposerStripRenderer{strip: s}
	r.Refresh()

	return r
}

type chatComposerStripRenderer struct {
	strip *chatComposerStrip
}

func (r *chatComposerStripRenderer) Destroy() {}

func (r *chatComposerStripRenderer) Objects() []fyne.CanvasObject {
	s := r.strip

	return []fyne.CanvasObject{s.bar, s.icon, s.sender, s.text, s.cancel}
}

func (r *chatComposerStripRenderer) MinSize() fyne.Size {
	height := max(chatComposerStripHeight, r.strip.text.MinSize().Height)

	return fyne.NewSize(4*chatComposerCancelWidth, height)
}

func (r *chatComposerStripRenderer) Layout(size fyne.Size) {
	s := r.strip
	s.bar.Resize(fyne.NewSize(chatComposerBarWidth, size.Height))
	s.cancel.Resize(fyne.NewSize(chatComposerCancelWidth, size.Height))
	s.cancel.Move(fyne.NewPos(size.Width-chatComposerCancelWidth, 0))

	x := chatComposerBarWidth + chatComposerGap
	s.icon.Resize(fyne.NewSquareSize(chatComposerIconSize))
	s.icon.Move(fyne.NewPos(x, (size.Height-chatComposerIconSize)/2))
	x += chatComposerIconSize + 2*theme.Padding()
	room := max(size.Width-chatComposerCancelWidth-theme.Padding()-x, 0)

	sender := float32(0)
	if s.sender.Text != "" {
		width := func(t *themedText) float32 {
			size := t.Theme().Size(theme.SizeNameText) + t.SizeOffset

			return fyne.MeasureText(t.Text, size, t.Style).Width + 1
		}
		// A long name gets what a short text leaves, and half of the line
		// otherwise.
		sender = min(width(s.sender), max(room/2, room-chatComposerGap-width(s.text)))
	}
	s.sender.Move(fyne.NewPos(x, 0))
	s.sender.Resize(fyne.NewSize(sender, size.Height))
	if sender > 0 {
		x += sender + chatComposerGap
		room -= sender + chatComposerGap
	}
	s.text.Move(fyne.NewPos(x, 0))
	s.text.Resize(fyne.NewSize(max(room, 0), size.Height))
}

func (r *chatComposerStripRenderer) Refresh() {
	s := r.strip
	s.bar.FillColor = nodeThemeColor(s.Theme(), s.accent())
	s.bar.CornerRadius = 1
	s.bar.Refresh()
	s.icon.Refresh()
	s.sender.Refresh()
	s.text.Refresh()
	s.cancel.Refresh()
	r.Layout(s.Size())
}
