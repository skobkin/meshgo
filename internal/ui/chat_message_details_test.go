package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func TestChatMessageDetailsText(t *testing.T) {
	radio := chatMessageGeometryTestIncoming("x")
	relayed := radio
	relayed.Message.DeviceMessageID = "1003"
	relayed.Direct, relayed.Hops, relayed.RelayByte, relayed.Relay = false, 4, 0x49, "0x49"
	resolved := relayed
	resolved.Relay, resolved.RelayResolved = "omavel", true
	mqtt := radio
	mqtt.Transport, mqtt.Direct, mqtt.HopsKnown, mqtt.RSSI, mqtt.SNR = chatTransportMQTT, false, false, nil, nil
	failed := chatMessageGeometryTestQuote(chatMessageGeometryTestOutgoing("x", domain.MessageStatusFailed), "a", "b")
	failed.Message.StatusReason, failed.Message.ReplyToDeviceMessageID = "MAX_RETRANSMIT", "1000"
	// The device reports own packets back with fields which are no delivery path.
	failed.HopsKnown, failed.Hops, failed.Relay, failed.RelayByte = true, 2, "0x49", 0x49
	failed.RSSI, failed.SNR = radio.RSSI, radio.SNR
	signed := radio
	signed.Signed = true
	bare := chatMessageData{Message: domain.ChatMessage{Direction: domain.MessageDirectionIn, Body: "x"}}

	for name, c := range map[string]struct {
		data chatMessageData
		want string
	}{
		"radio": {radio, "Sender: TTTIIII · !a1b2c3d4\nReceived: 25 Dec 2026 · 12:56\nPacket ID: 1004\n" +
			"Transport: Radio\nHops: 0\nDirect signal: -120 dBm · -10.50 dB"},
		"signed": {signed, "Sender: TTTIIII · !a1b2c3d4\nReceived: 25 Dec 2026 · 12:56\nPacket ID: 1004\n" +
			"Transport: Radio\nSigned: Verified with the sender's key\nHops: 0\nDirect signal: -120 dBm · -10.50 dB"},
		"relayed": {relayed, "Sender: TTTIIII · !a1b2c3d4\nReceived: 25 Dec 2026 · 12:56\nPacket ID: 1003\n" +
			"Transport: Radio\nHops: 4\nLast relay: 0x49 · Unresolved\nLast link: -120 dBm · -10.50 dB"},
		"resolved relay": {resolved, "Sender: TTTIIII · !a1b2c3d4\nReceived: 25 Dec 2026 · 12:56\nPacket ID: 1003\n" +
			"Transport: Radio\nHops: 4\nLast relay: omavel · 0x49\nLast link: -120 dBm · -10.50 dB"},
		"mqtt": {mqtt, "Sender: TTTIIII · !a1b2c3d4\nReceived: 25 Dec 2026 · 12:56\nPacket ID: 1004\nTransport: MQTT"},
		"outgoing failed": {failed, "Sender: SMP · !d4c15d14\nSent: 25 Dec 2026 · 12:56\nPacket ID: 1002\nReply to: 1000\n" +
			"Delivery: Failed\nReason: No acknowledgment (MAX_RETRANSMIT).\nNote: Delivery is uncertain."},
		"no metadata": {bare, ""},
	} {
		want := "Packet details"
		if c.want != "" {
			want += "\n" + c.want
		}
		if got := chatMessageDetailsText(chatMessageDetailsRows(c.data)); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestChatMessageDetailsDeliveryStates(t *testing.T) {
	for _, c := range []struct {
		chat   string
		status domain.MessageStatus
		want   string
	}{
		{"channel:0", domain.MessageStatusPending, "Waiting for mesh confirmation"},
		{"channel:0", domain.MessageStatusSent, "Heard by at least one neighbor node"},
		{"dm:!0acb125c", domain.MessageStatusSent, "Relayed in mesh; waiting target ack"},
		{"channel:0", domain.MessageStatusAcked, "Mesh ack received"},
		{"dm:!0acb125c", domain.MessageStatusAcked, "Delivered to target node"},
		{"channel:0", 0, ""},
	} {
		if got := chatMessageDetailsDelivery(domain.ChatMessage{ChatKey: c.chat, Status: c.status}); got != c.want {
			t.Errorf("%s %d: %q, want %q", c.chat, c.status, got, c.want)
		}
	}
}

func TestChatMessageDetailsPopup(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	entry := widget.NewEntry()
	window := fynetest.NewTempWindow(t, container.NewVBox(entry))
	window.Resize(fyne.NewSize(500, 500))
	window.Canvas().Focus(entry)
	data := chatMessageGeometryTestIncoming("x")
	closed := 0

	open := func(takeFocus bool) func() {
		closeDetails, _ := chatMessageDetailsOpen(window.Canvas(), chatPopupTestAnchor, takeFocus, data, func() { closed++ })

		return closeDetails
	}
	closeDetails := open(false)
	if popup, ok := window.Canvas().Overlays().Top().(*chatPopup); !ok || popup.frame.padding != 16 {
		t.Fatalf("the details want more room than a compact pop-up has")
	}
	// The canvas tells the focus of the top layer: the pop-up must not take it,
	// and the entry below must keep it.
	if len(window.Canvas().Overlays().List()) != 1 || window.Canvas().Focused() != nil {
		t.Fatalf("a pointer must not move the focus, got %v", window.Canvas().Focused())
	}
	closeDetails()
	if window.Canvas().Focused() != fyne.Focusable(entry) {
		t.Fatalf("the entry lost the focus, got %v", window.Canvas().Focused())
	}

	open(true)
	focused, ok := window.Canvas().Focused().(*chatButton)
	if !ok || focused.label != "Copy details" {
		t.Fatalf("expected Copy details focused, got %v", window.Canvas().Focused())
	}
	for _, key := range []fyne.KeyName{fyne.KeyReturn} {
		focused.KeyDown(&fyne.KeyEvent{Name: key})
		focused.TypedKey(&fyne.KeyEvent{Name: key})
	}
	if got := fyne.CurrentApp().Clipboard().Content(); got != chatMessageDetailsText(chatMessageDetailsRows(data)) {
		t.Fatalf("copied %q", got)
	}
	if focused.look.Text != "Copied" {
		t.Fatalf("expected a sign of the copy, got %q", focused.look.Text)
	}
	focused.KeyDown(&fyne.KeyEvent{Name: fyne.KeyEscape})
	focused.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if len(window.Canvas().Overlays().List()) != 0 || closed != 2 {
		t.Fatalf("Escape on a button must close: %d calls", closed)
	}
}

func TestChatMessageDetailsSeparatorFollowsTheTheme(t *testing.T) {
	app := fynetest.NewTempApp(t)
	line := newChatMessageDetailsLine()
	drawn := fynetest.WidgetRenderer(line).Objects()[0].(*canvas.Rectangle)
	check := func() {
		t.Helper()
		if toNRGBA(drawn.FillColor) != toNRGBA(nodeThemeColor(theme.Current(), widgets.ChatColorDialogLine)) {
			t.Fatalf("separator color %v", drawn.FillColor)
		}
	}
	check()
	before := drawn.FillColor
	app.Settings().SetTheme(chatMessageRowTestTheme{Theme: theme.DefaultTheme(), text: 14})
	line.Refresh()
	check()
	if drawn.FillColor == before {
		t.Fatalf("the light theme has another color")
	}
}

func TestChatMessageDetailsBesideABubble(t *testing.T) {
	fynetest.NewTempApp(t)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	window.Resize(fyne.NewSize(900, 500))
	data := chatMessageGeometryTestIncoming("x")
	edge := theme.Padding()
	tests := []struct {
		name   string
		bubble fyne.Position
		left   bool
		// wantX is from the face's width.
		wantX func(width float32) float32
	}{
		{name: "right of an incoming one", bubble: fyne.NewPos(20, 40), wantX: func(float32) float32 { return 220 + edge }},
		{name: "left of an outgoing one", bubble: fyne.NewPos(600, 40), left: true, wantX: func(w float32) float32 { return 600 - edge - w }},
		{name: "no room", bubble: fyne.NewPos(600, 40), wantX: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			size := fyne.NewSize(200, 40)
			at := chatAnchor{Position: tc.bubble, Size: size, Beside: &chatBubbleSide{Position: tc.bubble, Size: size, Left: tc.left}}
			closeDetails, _ := chatMessageDetailsOpen(window.Canvas(), at, false, data, func() {})
			defer closeDetails()
			popup, ok := window.Canvas().Overlays().Top().(*chatPopup)
			if !ok {
				t.Fatal("expected the details")
			}
			got := popup.frame.Position()
			if tc.wantX == nil {
				if got.Y < tc.bubble.Y+size.Height {
					t.Fatalf("expected the details below the message, got %v", got)
				}

				return
			}
			if want := fyne.NewPos(tc.wantX(popup.frame.Size().Width), tc.bubble.Y); got != want {
				t.Fatalf("expected %v, got %v", want, got)
			}
		})
	}
}

func TestChatMessageDetailsReactions(t *testing.T) {
	data := chatMessageData{
		Message: domain.ChatMessage{Direction: domain.MessageDirectionIn, Body: "x", ChatKey: "channel:0"},
		Reactions: []chatReaction{
			{Emoji: "👍", Voters: []chatVoter{{ID: "!1", Name: "a\n b"}, {ID: "!2", Name: "Me"}}, Own: true},
			{Emoji: "🔥", Attempt: chatReactionAttempt{Status: domain.MessageStatusFailed, Reason: "TIMEOUT"}},
			{
				Emoji: "👎", Voters: []chatVoter{{ID: "!3", Name: "c"}},
				Attempt: chatReactionAttempt{Status: domain.MessageStatusFailed, Reason: "NO_CHANNEL"},
			},
			{Emoji: "🤔", Attempt: chatReactionAttempt{Status: domain.MessageStatusPending}},
		},
	}
	want := "Packet details\n" +
		"Reaction 👍: a b, Me\n  Including you\n" +
		"Reaction 🔥: Your reaction failed\n  No acknowledgment (TIMEOUT).\n  Delivery is uncertain.\n" +
		"Reaction 👎: c\n  Your reaction failed\n  Reason: NO_CHANNEL.\n" +
		"Reaction 🤔: Your reaction is pending\n  Sent from PC to device.\n  Waiting for mesh confirmation."
	if got := chatMessageDetailsText(chatMessageDetailsRows(data)); got != want {
		t.Errorf("channel: %q", got)
	}

	data.Message.ChatKey = "dm:!00000002"
	got := chatMessageDetailsText(chatMessageDetailsRows(data))
	if !strings.Contains(got, "No acknowledgment from the target node (TIMEOUT).") {
		t.Errorf("direct: %q", got)
	}
}

// Every reaction is in the details, and keys alone reach and copy them all.
func TestChatMessageDetailsManyReactions(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	stopIdleTimersAtEnd(t)
	app := fynetest.NewTempApp(t)
	window := app.NewWindow("details")
	t.Cleanup(window.Close)
	window.SetContent(widget.NewLabel(""))
	// The smallest window, too low for all of them.
	window.Resize(fyne.NewSize(510, 312))
	data := chatMessageData{Message: domain.ChatMessage{Direction: domain.MessageDirectionIn, Body: "x"}}
	for _, emoji := range []string{"👍", "👎", "🔥", "🤔", "😂", "😢", "a word"} {
		data.Reactions = append(data.Reactions, chatReaction{Emoji: emoji, Voters: []chatVoter{{ID: "!1", Name: "Voter of " + emoji}}})
	}

	// A peer chooses these texts, and none may widen the pop-up.
	long, spaced := strings.Repeat("x", 190), strings.TrimSpace(strings.Repeat("word ", 38))
	data.Reactions = append(data.Reactions,
		chatReaction{Emoji: long, Voters: []chatVoter{{ID: "!2", Name: long}}},
		chatReaction{Emoji: spaced, Voters: []chatVoter{{ID: "!3", Name: spaced}}},
		chatReaction{Emoji: "one\ntwo\r\nthree\u2028four", Voters: []chatVoter{{ID: "!4", Name: "a\nb"}}},
	)
	data.SenderID, data.SenderName = "!"+long, long
	data.RelayByte, data.Relay, data.RelayResolved = 0x2a, long, true
	data.TransportName = long
	data.Message.Status, data.Message.StatusReason = domain.MessageStatusFailed, long

	chatMessageDetailsOpen(window.Canvas(), chatAnchor{}, true, data, nil)

	var frame *chatPopupFrame
	texts, pictures := map[string]bool{}, 0
	for _, object := range fynetest.LaidOutObjects(window.Canvas().Overlays().Top()) {
		switch o := object.(type) {
		case *chatPopupFrame:
			frame = o
		case *themedText:
			texts[o.Text] = true
		case *canvas.Image:
			// The glyphs of the buttons are images too.
			if slices.ContainsFunc(data.Reactions, func(r chatReaction) bool { return o.Resource == chatEmojiResource(r.Emoji) }) {
				pictures++
			}
		}
	}
	if pictures != 6 || !texts["a word"] || !texts["Voter of 😢"] {
		t.Fatalf("expected six pictures and the other emoji as text, got %d and %v", pictures, texts)
	}
	if content, view := frame.content.MinSize().Width, frame.scroll.Size().Width; content > view {
		t.Fatalf("expected the content to fit %v, got %v", view, content)
	}
	if right := frame.Position().X + frame.Size().Width; right > window.Canvas().Size().Width {
		t.Fatalf("expected the pop-up inside the window, got %v", right)
	}
	for _, want := range []string{"one two three four", "a b"} {
		if !texts[want] {
			t.Fatalf("expected %q on one line, got %v", want, texts)
		}
	}
	button, ok := window.Canvas().Focused().(*chatButton)
	if !ok || button.label != "Copy details" {
		t.Fatalf("expected Copy focused, got %T", window.Canvas().Focused())
	}
	press := func(name fyne.KeyName) {
		button.KeyDown(&fyne.KeyEvent{Name: name})
		button.TypedKey(&fyne.KeyEvent{Name: name})
		button.KeyUp(&fyne.KeyEvent{Name: name})
	}
	top := frame.scroll.Offset.Y
	press(fyne.KeyDown)
	if got := frame.scroll.Offset.Y; got != top+chatMessageDetailsScrollStep {
		t.Fatalf("expected Down to scroll from %v, got %v", top, got)
	}
	press(fyne.KeyUp)
	if got := frame.scroll.Offset.Y; got != top {
		t.Fatalf("expected Up to scroll back to %v, got %v", top, got)
	}

	press(fyne.KeyReturn)

	got := app.Clipboard().Content()
	for _, want := range []string{
		"Reaction 😢: Voter of 😢",
		"Reaction " + long + ": " + long,
		"Reaction one\n  two\r\n  three\u2028four: a b",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected the reactions copied in full, got %q", got)
		}
	}

	// The keys scroll from Close as well.
	for _, object := range fynetest.LaidOutObjects(window.Canvas().Overlays().Top()) {
		if b, isButton := object.(*chatButton); isButton && b.label == "Close" {
			button = b
		}
	}
	window.Canvas().Focus(button)
	top = frame.scroll.Offset.Y
	press(fyne.KeyDown)
	if got := frame.scroll.Offset.Y; button.label != "Close" || got != top+chatMessageDetailsScrollStep {
		t.Fatalf("expected Down on Close to scroll from %v, got %v", top, got)
	}
	press(fyne.KeyUp)
	if got := frame.scroll.Offset.Y; got != top {
		t.Fatalf("expected Up on Close to scroll back to %v, got %v", top, got)
	}
}

// Opened by pointer, nothing is focused, and the keys still reach the details.
func TestChatMessageDetailsKeysWithoutFocus(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	stopIdleTimersAtEnd(t)
	app := fynetest.NewTempApp(t)
	window := app.NewWindow("details")
	t.Cleanup(window.Close)
	window.SetContent(widget.NewLabel(""))
	window.Resize(fyne.NewSize(510, 160))
	var under []fyne.KeyName
	window.Canvas().SetOnTypedKey(func(event *fyne.KeyEvent) { under = append(under, event.Name) })
	closed := 0

	chatMessageDetailsOpen(window.Canvas(), chatAnchor{}, false, chatMessageGeometryTestIncoming("x"), func() { closed++ })

	popup, ok := window.Canvas().Overlays().Top().(*chatPopup)
	if !ok || window.Canvas().Focused() != nil {
		t.Fatalf("expected the details with nothing focused, got %v", window.Canvas().Focused())
	}
	press := func(name fyne.KeyName) { window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: name}) }
	press(fyne.KeyDown)
	if got := popup.frame.scroll.Offset.Y; got != chatMessageDetailsScrollStep || window.Canvas().Focused() != nil {
		t.Fatalf("expected Down to scroll and focus nothing, got %v", got)
	}
	press(fyne.KeyUp)
	if got := popup.frame.scroll.Offset.Y; got != 0 {
		t.Fatalf("expected Up to scroll back, got %v", got)
	}

	// Under another dialog they stay as they are.
	over := widget.NewLabel("over")
	window.Canvas().Overlays().Add(over)
	press(fyne.KeyDown)
	if got := popup.frame.scroll.Offset.Y; got != 0 {
		t.Fatalf("expected the covered details to stay, got %v", got)
	}
	window.Canvas().Overlays().Remove(over)

	press(fyne.KeyEscape)
	if closed != 1 || window.Canvas().Overlays().Top() != nil {
		t.Fatalf("expected Escape to close, got %d", closed)
	}
	under = nil
	press(fyne.KeyDown)
	if !slices.Equal(under, []fyne.KeyName{fyne.KeyDown}) {
		t.Fatalf("expected the handler found back, got %v", under)
	}
}

// Open details follow their message, in place.
func TestChatsTabOpenDetailsFollowTheMessage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		height float32
		// scroll is how far down the details are when the message changes.
		scroll float32
	}{
		{name: "too low for all", height: 150, scroll: 20},
		// Above the anchor, where a new placement would move them up.
		{name: "above the message", height: 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			message := incomingMessage("channel:0", "own", "mine", time.Now().Add(time.Hour))
			message.Direction, message.Status = domain.MessageDirectionOut, domain.MessageStatusPending
			h.add(t, message)
			h.window.Resize(fyne.NewSize(900, tc.height))
			parts := h.parts()
			at := chatAnchor{Position: fyne.NewPos(300, tc.height-60), Size: fyne.NewSize(100, 20)}
			parts.openDetails(parts.messages[len(parts.messages)-1], at, true)
			popup, ok := h.window.Canvas().Overlays().Top().(*chatPopup)
			if !ok {
				t.Fatal("expected the packet details")
			}
			button, ok := h.window.Canvas().Focused().(*chatButton)
			if !ok {
				t.Fatal("expected a focused button")
			}
			popup.frame.scroll.ScrollToOffset(fyne.NewPos(0, tc.scroll))
			place, height := popup.frame.Position(), popup.frame.Size().Height
			if got := popup.frame.scroll.Offset.Y; got != tc.scroll {
				t.Fatalf("expected to be scrolled by %v, got %v", tc.scroll, got)
			}
			button.actByKey()

			// Another message changes nothing of this one.
			h.add(t, incomingMessage("channel:0", "other", "theirs", time.Now().Add(2*time.Hour)))
			if button.look.Text != "Copied" {
				t.Fatalf("expected the details left alone, got %q", button.look.Text)
			}

			h.store.UpdateMessageStatusByDeviceID("own", domain.MessageStatusFailed, "no route")
			// Looking at the objects would lay the pop-up out, so wait for the data.
			h.ui.waitFor(t, func() bool {
				return slices.ContainsFunc(parts.messages, func(m chatMessageData) bool { return m.Message.StatusReason == "no route" })
			})

			if h.window.Canvas().Overlays().Top() != fyne.CanvasObject(popup) || h.window.Canvas().Focused() != fyne.Focusable(button) {
				t.Fatalf("expected the same pop-up and focus, got %T", h.window.Canvas().Focused())
			}
			if got := popup.frame.scroll.Offset.Y; got != tc.scroll {
				t.Errorf("expected the scroll position kept, got %v", got)
			}
			if got := popup.frame.Position(); tc.scroll == 0 && (got != place || popup.frame.Size().Height <= height) {
				t.Errorf("expected higher details at %v, got %v at %v", place, popup.frame.Size().Height, got)
			}
			if bottom := popup.frame.Position().Y + popup.frame.Size().Height; bottom > tc.height {
				t.Errorf("expected the details inside the window, got %v", bottom)
			}
			if button.look.Text != "Copy details" {
				t.Errorf("expected Copy offered again, got %q", button.look.Text)
			}
			button.actByKey()
			if got := fyne.CurrentApp().Clipboard().Content(); !strings.Contains(got, "no route") {
				t.Errorf("expected the new state copied, got %q", got)
			}

			// Nothing of it is left to show.
			parts.messages = nil
			parts.refreshDetails()
			if h.window.Canvas().Overlays().Top() != nil || parts.popup != nil {
				t.Fatal("expected the details closed")
			}
		})
	}
}

// A sender who gets another name is shown by it.
func TestChatsTabOpenDetailsFollowNodeNames(t *testing.T) {
	name := "Ann"
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)
	h := newMovesTestTab(t, movesTabOptions{nodeName: func(string) string { return name }, messageBus: messageBus})
	message := incomingMessage("channel:0", "theirs", "from ann", time.Now().Add(time.Hour))
	message.MetaJSON = `{"from":"!00000002"}`
	h.add(t, message)
	parts := h.parts()
	parts.openDetails(parts.messages[len(parts.messages)-1], chatAnchor{}, false)
	popup, ok := h.window.Canvas().Overlays().Top().(*chatPopup)
	if !ok || !strings.Contains(detailsText(popup), "Ann") {
		t.Fatal("expected the details with the sender")
	}

	name = "Bea"
	parts.refreshNodeLabels()

	if got := detailsText(popup); !strings.Contains(got, "Bea") {
		t.Fatalf("expected the new name, got %q", got)
	}
}

func detailsText(popup *chatPopup) string {
	var text []string
	for _, object := range fynetest.LaidOutObjects(popup) {
		if line, ok := object.(*themedText); ok {
			text = append(text, line.Text)
		}
	}

	return strings.Join(text, "\n")
}
