package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type chatNoticeFixture struct {
	view    *chatNoticeList
	window  fyne.Window
	root    *fyne.Container
	layer   *fyne.Container
	entry   *widget.Entry
	retried []chatNoticeKind
	gone    []chatNoticeKind
	escaped int
}

func newChatNoticeFixture(t *testing.T, width float32) *chatNoticeFixture {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	refreshFyneCacheClock()

	f := &chatNoticeFixture{layer: container.NewWithoutLayout(), entry: widget.NewEntry()}
	f.view = newChatNoticeList(chatNoticeEvents{
		Retry:   func(kind chatNoticeKind) { f.retried = append(f.retried, kind) },
		Dismiss: func(kind chatNoticeKind) { f.gone = append(f.gone, kind) },
		Escape:  func() { f.escaped++ },
	}, widgets.NewHoverTooltipManager(f.layer))
	f.view.now = stepClock()
	// The box has no spacing, which the view without notices would add to.
	box := container.New(layout.NewCustomPaddedVBoxLayout(0), f.view, f.entry)
	f.root = container.NewBorder(nil, box, nil, nil, canvas.NewRectangle(nil))
	f.window = fynetest.NewTempWindow(t, container.NewStack(f.root, f.layer))
	f.window.SetPadded(false)
	f.window.Resize(fyne.NewSize(width, 500))

	return f
}

func (f *chatNoticeFixture) set(notices ...chatNotice) {
	f.view.SetNotices(notices)
	f.root.Refresh()
}

func TestChatNoticeTakesNoSpaceWithoutNotices(t *testing.T) {
	f := newChatNoticeFixture(t, 500)
	bottom := f.root.Objects[1]
	plain := bottom.MinSize().Height
	// It stays visible, or Fyne would not know its canvas to repaint.
	if !f.view.Visible() || !f.view.MinSize().IsZero() || plain != f.entry.MinSize().Height {
		t.Fatalf("an empty view takes space: %v", f.view.MinSize())
	}

	f.set(chatNotice{Text: "Not sent."})
	if bottom.MinSize().Height <= plain {
		t.Fatalf("notice not shown")
	}

	f.set()
	if !f.view.MinSize().IsZero() || bottom.MinSize().Height != plain {
		t.Fatalf("space left: %v", bottom.MinSize().Height)
	}
}

func TestChatNoticeButtons(t *testing.T) {
	f := newChatNoticeFixture(t, 500)
	f.set(
		chatNotice{Kind: chatNoticeReaction, Text: "Reaction was not sent.", Retry: true},
		chatNotice{Kind: chatNoticeMessage, Text: "Delivery is uncertain."},
	)
	message, reaction := f.view.rows[chatNoticeMessage], f.view.rows[chatNoticeReaction]
	if reaction.Position().Y >= message.Position().Y {
		t.Fatalf("expected the order given")
	}
	if message.retry.Visible() || !reaction.retry.Visible() {
		t.Fatalf("Retry: message %v, reaction %v", message.retry.Visible(), reaction.retry.Visible())
	}

	f.window.Canvas().Focus(f.entry)
	fynetest.Tap(reaction.retry)
	fynetest.Tap(message.dismiss)
	if len(f.retried) != 1 || f.retried[0] != chatNoticeReaction || len(f.gone) != 1 || f.gone[0] != chatNoticeMessage {
		t.Fatalf("retried %v, dismissed %v", f.retried, f.gone)
	}

	escape := &fyne.KeyEvent{Name: fyne.KeyEscape}
	reaction.dismiss.KeyDown(escape)
	reaction.dismiss.TypedKey(escape)
	if f.escaped != 1 {
		t.Fatalf("escape %d", f.escaped)
	}
}

func TestChatNoticeChangingSetDropsTheFocus(t *testing.T) {
	f := newChatNoticeFixture(t, 500)
	message := f.view.rows[chatNoticeMessage]
	f.set(chatNotice{Text: "a", Retry: true})
	f.window.Canvas().Focus(message.retry)

	f.set(chatNotice{Text: "b"})
	if f.window.Canvas().Focused() != nil {
		t.Fatalf("the removed Retry kept the focus")
	}

	f.window.Canvas().Focus(message.dismiss)
	f.set(chatNotice{Kind: chatNoticeReaction, Text: "c"})
	if f.window.Canvas().Focused() != nil || message.Visible() {
		t.Fatalf("the removed row kept the focus")
	}

	f.window.Canvas().Focus(f.view.rows[chatNoticeReaction].dismiss)
	f.view.Hide()
	if f.window.Canvas().Focused() != nil {
		t.Fatalf("a hidden view kept the focus")
	}
	f.view.Show()
}

func TestChatNoticeWrapsLongText(t *testing.T) {
	long := "Message to MediumFast was not sent: " + strings.Repeat("the reason goes on ", 30)
	f := newChatNoticeFixture(t, 700)
	f.set(chatNotice{Text: "short"})
	short := f.view.MinSize().Height

	f.set(chatNotice{Text: long, Retry: true})
	row := f.view.rows[chatNoticeMessage]
	lines := row.text.lines(row.text.Size().Width)
	if len(lines) != chatNoticeMaxLines || !strings.HasSuffix(lines[len(lines)-1], textEllipsis) {
		t.Fatalf("lines %q", lines)
	}
	if f.view.MinSize().Height <= short || f.view.Size().Height != f.view.MinSize().Height {
		t.Fatalf("height %v, minimum %v", f.view.Size().Height, f.view.MinSize().Height)
	}
	if end := row.text.Position().X + row.text.Size().Width; end > row.retry.Position().X {
		t.Fatalf("text runs under Retry")
	}

	row.text.MouseIn(&desktop.MouseEvent{})
	if len(f.layer.Objects) != 1 {
		t.Fatalf("no tooltip with the full text")
	}
	row.text.MouseOut()

	medium := "Message was not sent: the node is not connected right now."
	f.set(chatNotice{Text: medium})
	one := f.view.MinSize().Height
	f.window.Resize(fyne.NewSize(260, 500))
	f.root.Refresh()
	f.root.Refresh()
	if f.view.MinSize().Height <= one || f.view.Size().Height != f.view.MinSize().Height {
		t.Fatalf("narrow: %v, was %v", f.view.MinSize().Height, one)
	}
	if f.view.MinSize().Width > 260 {
		t.Fatalf("too wide: %v", f.view.MinSize().Width)
	}
}

func TestChatNoticeCutTextIsReadByKeyboard(t *testing.T) {
	long := "Message was not sent: " + strings.Repeat("the reason goes on ", 30) + "to the end."
	f := newChatNoticeFixture(t, 500)
	row := f.view.rows[chatNoticeMessage]
	tip := func() string {
		t.Helper()
		f.window.Canvas().Unfocus()
		f.window.Canvas().Focus(row.dismiss)
		if len(f.layer.Objects) != 1 {
			t.Fatalf("no tooltip on Dismiss")
		}
		var text string
		for _, object := range fynetest.LaidOutObjects(f.layer.Objects[0]) {
			if label, ok := object.(*widget.Label); ok {
				text = label.Text
			}
		}

		return text
	}

	f.set(chatNotice{Text: long})
	got := tip()
	if !strings.HasPrefix(got, "Dismiss\n") || strings.Join(strings.Fields(got), " ") != "Dismiss "+long {
		t.Fatalf("tooltip %q", got)
	}

	f.set(chatNotice{Text: "short"})
	if got := tip(); got != "Dismiss" {
		t.Fatalf("tooltip of a whole text %q", got)
	}
}

func TestChatNoticeGapToTheComposer(t *testing.T) {
	f := newChatNoticeFixture(t, 500)
	f.set(chatNotice{Text: "short"})
	row := f.view.rows[chatNoticeMessage]
	below := f.view.Size().Height - row.Position().Y - row.Size().Height
	// With the composer's own inset it makes 16.
	if gap := below + chatComposerInsetTop; gap != 16 {
		t.Fatalf("notice to frame %v", gap)
	}
}

func TestChatNoticeRetryIsBold(t *testing.T) {
	f := newChatNoticeFixture(t, 500)
	f.set(chatNotice{Text: "Not sent.", Retry: true})
	if look := f.view.rows[chatNoticeMessage].retry.look; !look.Bold || look.TextSizeOffset != -1 || look.TextSize != 0 {
		t.Fatalf("look %+v", look)
	}
}
