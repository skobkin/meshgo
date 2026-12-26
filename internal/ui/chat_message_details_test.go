package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

var _ chatDetailsOpener = chatMessageDetailsOpen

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
	bare := chatMessageData{Message: domain.ChatMessage{Direction: domain.MessageDirectionIn, Body: "x"}}

	for name, c := range map[string]struct {
		data chatMessageData
		want string
	}{
		"radio": {radio, "Sender: TTTIIII · !a1b2c3d4\nReceived: 25 Dec 2026 · 12:56\nPacket ID: 1004\n" +
			"Transport: Radio\nHops: 0\nDirect signal: -120 dBm · -10.50 dB"},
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
		return chatMessageDetailsOpen(window.Canvas(), chatPopupTestAnchor, takeFocus, data, func() { closed++ })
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
			closeDetails := chatMessageDetailsOpen(window.Canvas(), at, false, data, func() {})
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
