package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func chatMessageTooltipTestText(lines []chatMessageTooltipLine) string {
	var out []string
	for _, line := range lines {
		var parts []string
		for _, part := range line.parts {
			parts = append(parts, part.text)
		}
		out = append(out, strings.Join(parts, " "))
	}

	return strings.Join(out, "\n")
}

func TestChatMessageTooltipIndicator(t *testing.T) {
	direct := chatMessageGeometryTestIncoming("x")
	lines := chatMessageTooltipIndicator(direct)
	if got := chatMessageTooltipTestText(lines); got != "via Radio · Direct · 0 hops\nRSSI -120 dBm SNR -10.50 dB" {
		t.Errorf("direct: %q", got)
	}
	values := lines[len(lines)-1].parts
	if values[1].color != nodeSignalColorName(signalThemeColorForRSSI(-120)) ||
		values[3].color != nodeSignalColorName(signalThemeColorForSNR(-10.5)) {
		t.Errorf("values need their own colors: %+v", values)
	}

	relayed := direct
	relayed.Direct, relayed.Hops, relayed.RelayByte, relayed.Relay = false, 4, 0x49, "0x49"
	want := "via Radio\nHops: 4\nReceived from: 0x49 (last relay node)\nLast link RSSI -120 dBm SNR -10.50 dB"
	if got := chatMessageTooltipTestText(chatMessageTooltipIndicator(relayed)); got != want {
		t.Errorf("relayed: %q", got)
	}

	signed := relayed
	signed.Signed = true
	if got := chatMessageTooltipTestText(chatMessageTooltipIndicator(signed)); got !=
		"via Radio\nHops: 4\nReceived from: 0x49 (last relay node)\nSigned: verified with the sender's key\n"+
			"Last link RSSI -120 dBm SNR -10.50 dB" {
		t.Errorf("signed: %q", got)
	}

	mqtt := relayed
	mqtt.Transport, mqtt.RSSI, mqtt.SNR, mqtt.Relay = chatTransportMQTT, nil, nil, ""
	if got := chatMessageTooltipTestText(chatMessageTooltipIndicator(mqtt)); got != "via MQTT\nHops: 4\nMQTT involved" {
		t.Errorf("mqtt: %q", got)
	}
}

func TestChatMessageTooltipDelivery(t *testing.T) {
	failed := chatMessageGeometryTestOutgoing("x", domain.MessageStatusFailed)
	for reason, uncertain := range map[string]bool{"MAX_RETRANSMIT": true, "TIMEOUT": true, "NO_RESPONSE": true, "": true, "TOO_LARGE": false} {
		failed.Message.StatusReason = reason
		got := chatMessageTooltipTestText(chatMessageTooltipStatus(failed))
		if !strings.HasPrefix(got, "Sent from PC to device.\nTransmission or delivery failed.") ||
			strings.Contains(got, "Delivery is uncertain.") != uncertain || !strings.Contains(got, reason) {
			t.Errorf("%q: %q", reason, got)
		}
	}
	sent := chatMessageGeometryTestOutgoing("x", domain.MessageStatusSent)
	if got := chatMessageTooltipTestText(chatMessageTooltipStatus(sent)); got != messageStatusSentChannelTooltipText {
		t.Errorf("sent: %q", got)
	}
}

func TestChatMessageTooltipOthers(t *testing.T) {
	data := chatMessageGeometryTestReactions(chatMessageGeometryTestQuote(chatMessageGeometryTestIncoming("x"), "SMP", "line one\nline two"), 2)
	check := func(name string, lines []chatMessageTooltipLine, want string) {
		t.Helper()
		if got := chatMessageTooltipTestText(lines); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	check("sender", chatMessageTooltipSender(data), "TTTIIII\n!a1b2c3d4")
	check("quote", chatMessageTooltipQuote(data), "SMP\nline one\nline two")
	check("time", chatMessageTooltipTime(data), "25 December 2026, 12:56:00")
	check("voters", chatMessageTooltipChip(data, "👍", false), "👍 2\na\nb\nIncluding you")
	check("attempt", chatMessageTooltipChip(data, "👎", true), "Your reaction failed\nNo acknowledgment (TIMEOUT).\nDelivery is uncertain.")
	data.Reactions[1].Attempt = chatReactionAttempt{Status: domain.MessageStatusPending}
	check("pending", chatMessageTooltipChip(data, "👎", true), "Your reaction is pending\n"+messageStatusPendingTooltipText)
	data.Quote = &chatQuote{TargetID: "9"}
	check("gone", chatMessageTooltipQuote(data), "Original message unavailable")
}

func TestChatMessageTooltipNamesOnOneLine(t *testing.T) {
	data := chatMessageGeometryTestQuote(chatMessageGeometryTestIncoming("x"), "two\nlines", "text")
	data.Reactions = []chatReaction{{Emoji: "👍", Voters: []chatVoter{{ID: "!1", Name: "a\n\tb"}}}}
	if got := chatMessageTooltipTestText(chatMessageTooltipQuote(data)); got != "two lines\ntext" {
		t.Errorf("quote: %q", got)
	}
	if got := chatMessageTooltipTestText(chatMessageTooltipChip(data, "👍", false)); got != "👍 1\na b" {
		t.Errorf("voters: %q", got)
	}
}

func TestChatMessageTooltipShowsALongReaction(t *testing.T) {
	data := chatMessageGeometryTestLongReaction()
	lines := chatMessageTooltipChip(data, data.Reactions[0].Emoji, false)
	var head []string
	for _, line := range lines[:len(lines)-2] {
		head = append(head, line.parts[0].text)
	}
	if len(head) < 2 || strings.Join(strings.Fields(strings.Join(head, " ")), " ") != compactWhitespace(data.Reactions[0].Emoji+" 2") {
		t.Errorf("reaction: %q", head)
	}
}

func TestChatMessageTooltipDrawsTheReactionAsPicture(t *testing.T) {
	data := chatMessageGeometryTestIncoming("x")
	data.Reactions = []chatReaction{{Emoji: "👍", Voters: []chatVoter{{ID: "!1", Name: "a"}}}}
	head := chatMessageTooltipChip(data, "👍", false)[0].parts
	if len(head) != 2 || head[0].picture != chatEmojiResource("👍") || head[1].text != "1" {
		t.Errorf("head: %+v", head)
	}
}

func TestChatMessageTooltipMissingAck(t *testing.T) {
	cases := []struct {
		reason string
		direct bool
		want   string
	}{
		{"MAX_RETRANSMIT", true, "No acknowledgment from the target node (MAX_RETRANSMIT)."},
		{"TIMEOUT", true, "No acknowledgment from the target node (TIMEOUT)."},
		{"MAX_RETRANSMIT", false, "No acknowledgment (MAX_RETRANSMIT)."},
		{"TIMEOUT", false, "No acknowledgment (TIMEOUT)."},
		{"NO_CHANNEL", true, "Reason: NO_CHANNEL."},
		{"NO_RESPONSE", false, "Reason: NO_RESPONSE."},
	}
	for _, tc := range cases {
		var words []string
		for _, line := range chatMessageTooltipFailure(tc.reason, tc.direct) {
			words = append(words, line.parts[0].text)
		}
		if got := strings.Join(words, " "); !strings.HasPrefix(got, tc.want) {
			t.Fatalf("%s, direct %v: got %q", tc.reason, tc.direct, got)
		}
	}
}

// The face of the message tooltips keeps the text off the frame.
func TestChatMessageTooltipPadding(t *testing.T) {
	nodesRowTestApp(t)
	bubble := widgets.NewTooltipBubble(chatMessageTooltipContent(
		[]chatMessageTooltipLine{chatMessageTooltipPlain("text")}))
	bubble.Resize(bubble.MinSize())
	fynetest.NewTempWindow(t, container.NewWithoutLayout(bubble))

	var text *canvas.Text
	walkRenderedObjects(bubble, func(o fyne.CanvasObject) {
		if found, ok := o.(*canvas.Text); ok {
			text = found
		}
	})
	if text == nil {
		t.Fatal("no text")
	}
	driver := fyne.CurrentApp().Driver()
	at := driver.AbsolutePositionForObject(text).Subtract(driver.AbsolutePositionForObject(bubble))
	if at != fyne.NewPos(12, 8) {
		t.Fatalf("expected the text 12 and 8 off the frame, got %v", at)
	}
	right := bubble.Size().Width - at.X - text.Size().Width
	bottom := bubble.Size().Height - at.Y - text.Size().Height
	if right != 12 || bottom != 8 {
		t.Fatalf("expected the same on the other sides, got %v and %v", right, bottom)
	}
}

// A direct message names who did not acknowledge it.
func TestChatMessageMissingAckInADirectChat(t *testing.T) {
	const want = "No acknowledgment from the target node (TIMEOUT)."
	data := chatMessageGeometryTestReactions(chatMessageGeometryTestOutgoing("x", domain.MessageStatusFailed), 2)
	data.Message.ChatKey, data.Message.StatusReason = "dm:!00000002", "TIMEOUT"
	data.Reactions[1].Attempt = chatReactionAttempt{Status: domain.MessageStatusFailed, Reason: "TIMEOUT"}

	for name, got := range map[string]string{
		"status":  chatMessageTooltipTestText(chatMessageTooltipStatus(data)),
		"chip":    chatMessageTooltipTestText(chatMessageTooltipChip(data, data.Reactions[1].Emoji, true)),
		"details": chatMessageDetailsText(chatMessageDetailsRows(data)),
	} {
		if !strings.Contains(strings.ReplaceAll(got, "\n", " "), want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
