package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/domain"
)

const chatMessageGeometryTestTextSize float32 = 14

var chatMessageGeometryTestAt = time.Date(2026, 12, 25, 12, 56, 0, 0, time.Local)

func chatMessageGeometryTestIncoming(body string) chatMessageData {
	rssi, snr := -120, -10.5
	data := chatMessageData{
		Key:        "p 1",
		Message:    domain.ChatMessage{DeviceMessageID: "1004", ChatKey: "channel:0", Direction: domain.MessageDirectionIn, Body: body, At: chatMessageGeometryTestAt},
		SenderID:   "!a1b2c3d4",
		SenderName: "TTTIIII",
		Transport:  chatTransportRadio,
		HopsKnown:  true,
		Direct:     true,
		RSSI:       &rssi,
		SNR:        &snr,
	}
	data.Actions = chatMessageActionsFor(data)

	return data
}

func chatMessageGeometryTestOutgoing(body string, status domain.MessageStatus) chatMessageData {
	data := chatMessageData{
		Key:        "p 2",
		Message:    domain.ChatMessage{DeviceMessageID: "1002", ChatKey: "channel:0", Direction: domain.MessageDirectionOut, Body: body, At: chatMessageGeometryTestAt, Status: status},
		SenderID:   "!d4c15d14",
		SenderName: "SMP",
	}
	data.Actions = chatMessageActionsFor(data)

	return data
}

func chatMessageGeometryTestQuote(data chatMessageData, sender, text string) chatMessageData {
	data.Quote = &chatQuote{Available: true, Target: "p 0", TargetID: "1000", SenderID: "!d4c15d14", Sender: sender, Text: text, Excerpt: compactWhitespace(text)}
	data.Actions = chatMessageActionsFor(data)

	return data
}

func chatMessageGeometryTestReactions(data chatMessageData, count int) chatMessageData {
	emojis := []string{"👍", "👎", "❤️", "😂", "😮", "😢", "🙏", "🔥", "🤔", "🎉"}
	for i := range count {
		reaction := chatReaction{Emoji: emojis[i%len(emojis)], Voters: []chatVoter{{ID: "!1", Name: "a"}, {ID: "!2", Name: "b"}}, Own: i == 0}
		if i == 1 {
			reaction.Attempt = chatReactionAttempt{Status: domain.MessageStatusFailed, Reason: "TIMEOUT"}
		}
		data.Reactions = append(data.Reactions, reaction)
	}

	return data
}

// Another node may send a whole message as a reaction.
func chatMessageGeometryTestLongReaction() chatMessageData {
	data := chatMessageGeometryTestIncoming("ok")
	text := strings.Repeat("a whole message ", 4)[:62]
	data.Reactions = []chatReaction{{
		Emoji: text, Voters: []chatVoter{{ID: "!1", Name: "a"}, {ID: "!2", Name: "b"}},
		Attempt: chatReactionAttempt{Status: domain.MessageStatusFailed},
	}}

	return data
}

// chatMessageGeometryTestCases are the cases of the plan's verification section.
func chatMessageGeometryTestCases() map[string]chatMessageData {
	long := "Either my RX signal is very bad or client doesn't work well yet over Bluetooth. Saw reactions on PotatoMesh, so thanks anyway!"
	mqtt := chatMessageGeometryTestIncoming("Testing the bridge.")
	mqtt.Transport, mqtt.Direct, mqtt.Hops = chatTransportMQTT, false, 3
	name := chatMessageGeometryTestIncoming("Hi")
	name.SenderName = strings.Repeat("Very long sender name ", 8)
	bare := chatMessageGeometryTestIncoming("Hello")
	bare.SenderID, bare.SenderName, bare.HopsKnown, bare.Direct = "", "", false, false
	bare.Transport, bare.RSSI, bare.SNR = chatTransportNotRecorded, nil, nil
	bare.Message.At = time.Time{}
	gone := chatMessageGeometryTestIncoming("Works great")
	gone.Quote = &chatQuote{TargetID: "999"}

	signed := chatMessageGeometryTestIncoming("Morning")
	signed.Signed = true
	signedName := name
	signedName.Signed, signedName.Transport, signedName.Direct, signedName.Hops = true, chatTransportMQTT, false, 3
	signedBare := bare
	signedBare.Signed = true

	return map[string]chatMessageData{
		"signed":           signed,
		"signed long name": signedName,
		"signed bare":      signedBare,
		"short outgoing":   chatMessageGeometryTestOutgoing("Morning, btw.", domain.MessageStatusSent),
		"long outgoing":    chatMessageGeometryTestOutgoing(long, domain.MessageStatusAcked),
		"plain incoming":   chatMessageGeometryTestIncoming("Morning"),
		"quoted incoming":  chatMessageGeometryTestQuote(chatMessageGeometryTestIncoming("Morning"), "SMP", "Morning, btw."),
		"long quote":       chatMessageGeometryTestQuote(chatMessageGeometryTestIncoming("ok"), "SMP", long+long),
		"original gone":    gone,
		"unbroken token":   chatMessageGeometryTestIncoming("https://example.org/" + strings.Repeat("x", 180)),
		"long name":        name,
		"CJK":              chatMessageGeometryTestOutgoing("こんにちは！"+strings.Repeat("通信テスト", 20), domain.MessageStatusPending),
		"emoji":            chatMessageGeometryTestIncoming(strings.Repeat("👨‍👩‍👧‍👦🎉", 20)),
		"many reactions":   chatMessageGeometryTestReactions(chatMessageGeometryTestIncoming("ok"), 10),
		"outgoing chips":   chatMessageGeometryTestReactions(chatMessageGeometryTestOutgoing("ok", domain.MessageStatusFailed), 10),
		"no metadata":      bare,
		"mqtt":             mqtt,
		"line breaks":      chatMessageGeometryTestIncoming("one\r\ntwo\n\nfour @!ec09129d"),
		"status unknown":   chatMessageGeometryTestOutgoing("x", 0),
		"mention in token": chatMessageGeometryTestIncoming(strings.Repeat("a", 40) + "@!ec09129d" + strings.Repeat("b", 40)),
		"tabs":             chatMessageGeometryTestIncoming("a\t@!ec09129d\tand\tb @!ec09129d\t\tc"),
		"long reaction":    chatMessageGeometryTestLongReaction(),
	}
}

// chatMessageGeometryTestBoxes are all parts which must not cover each other.
func chatMessageGeometryTestBoxes(t *testing.T, g chatMessageGeometry, textSize float32) map[string]chatMessageGeometryBox {
	t.Helper()
	s := chatMessageGeometrySizesFor(textSize)
	// A text takes what it draws, which may be more than its box.
	drawn := func(text chatMessageGeometryText, size float32, bold bool) chatMessageGeometryBox {
		box := text.Box
		box.W = max(box.W, chatMessageGeometryWidth(text.Text, size, fyne.TextStyle{Bold: bold}))

		return box
	}
	boxes := map[string]chatMessageGeometryBox{
		"name": drawn(g.Name, s.name, true), "transport": g.Transport, "bars": g.Bars,
		"label": drawn(g.Label, s.meta, false), "time": drawn(g.Time, s.meta, false),
		"quote": g.Quote, "status": g.Status, "shield": g.Shield,
	}
	for i, line := range g.Body {
		boxes[fmt.Sprintf("body %d", i)] = drawn(line.chatMessageGeometryText, s.body, false)
		// A part ends where the next one begins.
		for n, part := range line.Parts[:max(len(line.Parts)-1, 0)] {
			if end := part.X + chatMessageGeometryWidth(part.Text, s.body, fyne.TextStyle{}); end > line.Parts[n+1].X+1 {
				t.Fatalf("part %q reaches over %q", part.Text, line.Parts[n+1].Text)
			}
		}
	}
	for i, chip := range g.Chips {
		boxes[fmt.Sprintf("chip %d", i)] = chip.Box
		right := max(chip.Emoji.Box.X+chatMessageGeometryWidth(chip.Emoji.Text, chip.Size, fyne.TextStyle{}),
			chip.Tail.Box.X+chatMessageGeometryWidth(chip.Tail.Text, s.meta, fyne.TextStyle{}))
		if right > chip.Box.X+chip.Box.W+0.5 || (chip.Emoji.Text != "" && chip.Emoji.Box.X < chip.Box.X-0.5) {
			t.Fatalf("chip %d: content leaves %+v", i, chip)
		}
	}
	for name, box := range boxes {
		if box.W <= 0 || box.H <= 0 {
			delete(boxes, name)
		}
	}

	return boxes
}

func chatMessageGeometryTestCheck(t *testing.T, name string, data chatMessageData, width, textSize float32) {
	t.Helper()
	g := chatMessageGeometryFor(data, width, textSize)
	const slack = 0.51
	bubble := g.Bubble
	if bubble.X < chatMessageGeometryGutter-slack || bubble.X+bubble.W > width-chatMessageGeometryGutter+slack ||
		bubble.Y != 0 || bubble.H != g.Height {
		t.Fatalf("%s at %v: bubble %+v, height %v", name, width, bubble, g.Height)
	}
	boxes := chatMessageGeometryTestBoxes(t, g, textSize)
	for part, a := range boxes {
		if a.X < bubble.X-slack || a.X+a.W > bubble.X+bubble.W+slack || a.Y < -slack || a.Y+a.H > g.Height+slack {
			t.Fatalf("%s at %v: %s %+v leaves the bubble %+v", name, width, part, a, bubble)
		}
		for other, b := range boxes {
			if part < other && a.X+slack < b.X+b.W && b.X+slack < a.X+a.W && a.Y+slack < b.Y+b.H && b.Y+slack < a.Y+a.H {
				t.Fatalf("%s at %v: %s %+v covers %s %+v", name, width, part, a, other, b)
			}
		}
	}
	for _, action := range []chatMessageGeometryBox{g.React, g.Reply, g.More} {
		if action.W == 0 {
			continue
		}
		covers := action.X < bubble.X+bubble.W && bubble.X < action.X+action.W
		if covers || action.X < 0 || action.X+action.W > width || action.Y+action.H > g.Height+slack {
			t.Fatalf("%s at %v: action %+v, bubble %+v, height %v", name, width, action, bubble, g.Height)
		}
	}
	// The body is never cut.
	var drawn strings.Builder
	for _, line := range g.Body {
		drawn.WriteString(line.Text)
	}
	squeeze := func(s string) string { return strings.Join(strings.Fields(s), "") }
	if squeeze(drawn.String()) != squeeze(data.Message.Body) {
		t.Fatalf("%s at %v: body %q drawn as %q", name, width, data.Message.Body, drawn.String())
	}
}

func TestChatMessageGeometryNeverOverlaps(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	for name, data := range chatMessageGeometryTestCases() {
		for width := float32(220); width <= 1300; width += 17 {
			chatMessageGeometryTestCheck(t, name, data, width, chatMessageGeometryTestTextSize)
		}
		for _, size := range []float32{18, 24, 30} {
			for width := float32(220); width <= 700; width += 13 {
				chatMessageGeometryTestCheck(t, name, data, width, size)
			}
		}
	}
	// Every length of the last line, also the nearly full ones.
	for _, status := range []domain.MessageStatus{domain.MessageStatusSent, domain.MessageStatusFailed} {
		for n := 1; n <= 200; n++ {
			body := strings.Repeat("ab cd ", 40)[:n]
			chatMessageGeometryTestCheck(t, fmt.Sprintf("out %d", n), chatMessageGeometryTestOutgoing(body, status), 415, chatMessageGeometryTestTextSize)
			chatMessageGeometryTestCheck(t, fmt.Sprintf("in %d", n), chatMessageGeometryTestReactions(chatMessageGeometryTestIncoming(body), 3), 415, chatMessageGeometryTestTextSize)
		}
	}
}

func TestChatMessageGeometrySizes(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	cases := chatMessageGeometryTestCases()
	height := func(name string) float32 {
		return chatMessageGeometryFor(cases[name], 687, chatMessageGeometryTestTextSize).Height
	}
	for name, want := range map[string]float32{"short outgoing": 35, "plain incoming": 54, "quoted incoming": 80} {
		if got := height(name); got < want-2 || got > want+2 {
			t.Errorf("%s: height %v, want about %v", name, got, want)
		}
	}

	short := chatMessageGeometryFor(cases["short outgoing"], 687, chatMessageGeometryTestTextSize)
	if short.Bubble.W > 220 || short.Bubble.X+short.Bubble.W != 687-chatMessageGeometryGutter {
		t.Errorf("short outgoing: bubble %+v", short.Bubble)
	}
	if short.Time.Box.Y >= short.Body[0].Box.Y+short.Body[0].Box.H {
		t.Errorf("short outgoing: time below the text")
	}
	for _, c := range []struct{ width, max float32 }{{687, 524}, {1300, 640}, {415, 319}} {
		got := chatMessageGeometryFor(cases["unbroken token"], c.width, chatMessageGeometryTestTextSize).Bubble.W
		if got > c.max+0.5 || got < c.max-40 {
			t.Errorf("width %v: bubble %v, want about %v", c.width, got, c.max)
		}
	}
	if got := chatMessageGeometryFor(cases["long quote"], 1300, chatMessageGeometryTestTextSize).Bubble.W; got > 420 {
		t.Errorf("a long quote widens a short message to %v", got)
	}
}

func TestChatMessageGeometryActionsGiveWay(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	data := chatMessageGeometryTestIncoming(strings.Repeat("word ", 40))
	wide := chatMessageGeometryFor(data, 900, chatMessageGeometryTestTextSize)
	if wide.React.W == 0 || wide.Reply.W == 0 || wide.More.W == 0 || wide.React.X < wide.Bubble.X+wide.Bubble.W {
		t.Fatalf("wide: %+v %+v %+v", wide.React, wide.Reply, wide.More)
	}
	narrow := chatMessageGeometryFor(data, 415, chatMessageGeometryTestTextSize)
	if narrow.Reply.W != 0 || narrow.React.W == 0 || narrow.More.W == 0 {
		t.Fatalf("narrow: %+v %+v %+v", narrow.React, narrow.Reply, narrow.More)
	}
	tiny := chatMessageGeometryFor(data, 230, chatMessageGeometryTestTextSize)
	if tiny.Reply.W != 0 || tiny.React.W != 0 || tiny.More.W == 0 {
		t.Fatalf("tiny: %+v %+v %+v", tiny.React, tiny.Reply, tiny.More)
	}
	out := chatMessageGeometryFor(chatMessageGeometryTestOutgoing("hi", domain.MessageStatusSent), 900, chatMessageGeometryTestTextSize)
	if out.More.X+out.More.W > out.Bubble.X {
		t.Fatalf("outgoing actions must be left of the bubble: %+v %+v", out.More, out.Bubble)
	}
}

func TestChatMessageGeometryContents(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	cases := chatMessageGeometryTestCases()
	g := func(name string, width float32) chatMessageGeometry {
		return chatMessageGeometryFor(cases[name], width, chatMessageGeometryTestTextSize)
	}
	for name, want := range map[string]string{"plain incoming": "Direct", "mqtt": "MQTT · 3 hops", "no metadata": ""} {
		if got := g(name, 687).Label.Text; got != want {
			t.Errorf("%s: label %q, want %q", name, got, want)
		}
	}
	named := g("long name", 415)
	if !strings.HasSuffix(named.Name.Text, textEllipsis) || named.Label.Text != "Direct" || named.Time.Text != "12:56" {
		t.Errorf("long name: %q %q %q", named.Name.Text, named.Label.Text, named.Time.Text)
	}
	if got := g("original gone", 687).QuoteText.Text; got != "Original message unavailable" {
		t.Errorf("quote: %q", got)
	}
	var mentions []string
	for _, name := range []string{"line breaks", "mention in token"} {
		for _, line := range g(name, 300).Body {
			for _, part := range line.Parts {
				if part.Mention {
					mentions = append(mentions, part.Text)
				}
			}
		}
	}
	if strings.Join(mentions, "") != "@!ec09129d@!ec09129d" {
		t.Errorf("mentions: %q", mentions)
	}
	chips := g("many reactions", 687).Chips
	if len(chips) != 11 || chips[0].Count != "2" || !chips[0].Own || !chips[2].Attempt || chips[2].Label != "Failed" {
		t.Errorf("chips: %+v", chips)
	}
	if g("status unknown", 687).Status.W != 0 {
		t.Errorf("an unknown status must stay neutral")
	}
}

// The shield tells more than the transport icon, so it is the last to go.
func TestChatMessageGeometryShield(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	cases := chatMessageGeometryTestCases()
	at := chatMessageGeometryFor
	wide := at(cases["signed"], 687, chatMessageGeometryTestTextSize)
	if wide.Shield.W == 0 || wide.Shield.X+wide.Shield.W > wide.Transport.X {
		t.Errorf("wide: shield %+v, transport %+v", wide.Shield, wide.Transport)
	}
	if got := at(cases["signed bare"], 687, chatMessageGeometryTestTextSize); got.Shield.W == 0 {
		t.Errorf("no shield without anything else known")
	}
	for _, name := range []string{"plain incoming", "short outgoing"} {
		if got := at(cases[name], 687, chatMessageGeometryTestTextSize); got.Shield.W != 0 {
			t.Errorf("%s: unexpected shield %+v", name, got.Shield)
		}
	}
	for width := float32(60); width <= 400; width++ {
		g := at(cases["signed"], width, 30)
		if g.Shield.W == 0 && (g.Transport.W > 0 || g.Bars.W > 0) {
			t.Fatalf("width %v: the shield went first: %+v %+v", width, g.Transport, g.Bars)
		}
	}
}

func TestChatMessageGeometryShowsTheReferenceQuotesWhole(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	for name, data := range map[string]chatMessageData{
		"1007": chatMessageGeometryTestQuote(chatMessageGeometryTestIncoming("I had really bad connection in Kentron last week"),
			"Alik's Meshpocket V2", "Works great in Arabkir and Kentron"),
		"1008": chatMessageGeometryTestQuote(chatMessageGeometryTestOutgoing("There are a lot of buildings, so not surprised.", domain.MessageStatusSent),
			"TTTIIII", "I had really bad connection in Kentron last week"),
	} {
		g := chatMessageGeometryFor(data, 687, chatMessageGeometryTestTextSize)
		if g.QuoteText.Text != data.Quote.Excerpt || g.QuoteSender.Text != data.Quote.Sender {
			t.Errorf("%s: quote cut to %q %q", name, g.QuoteSender.Text, g.QuoteText.Text)
		}
	}
}

func TestChatMessageGeometryShortensALongReaction(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	data := chatMessageGeometryTestLongReaction()
	g := chatMessageGeometryFor(data, 415, chatMessageGeometryTestTextSize)
	if len(g.Chips) != 2 {
		t.Fatalf("chips: %+v", g.Chips)
	}
	for _, chip := range g.Chips {
		// Words at the size of an emoji would crowd the chip.
		if chip.Size != chatMessageGeometryTestTextSize-2 {
			t.Errorf("chip text size %v", chip.Size)
		}
		if chip.Raw != data.Reactions[0].Emoji || !strings.HasSuffix(chip.Emoji.Text, textEllipsis) || chip.Box.W > 200 {
			t.Errorf("chip: %+v", chip)
		}
	}
}

func TestChatMessageGeometryLeftAlignsWrappedChips(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	for name, data := range map[string]chatMessageData{
		"incoming": chatMessageGeometryTestReactions(chatMessageGeometryTestIncoming("ok"), 10),
		"outgoing": chatMessageGeometryTestReactions(chatMessageGeometryTestOutgoing("ok", domain.MessageStatusSent), 10),
	} {
		g := chatMessageGeometryFor(data, 415, chatMessageGeometryTestTextSize)
		first := g.Chips[0].Box.Y
		lowest := first
		for _, chip := range g.Chips {
			lowest = max(lowest, chip.Box.Y)
		}
		if lowest == first {
			t.Fatalf("%s: expected wrapped chips", name)
		}
		for i, chip := range g.Chips {
			if chip.Box.Y > first+1 && chip.Box.Y > g.Chips[i-1].Box.Y+1 && chip.Box.X != g.Body[0].Box.X {
				t.Errorf("%s: row begins at %v, not at %v", name, chip.Box.X, g.Body[0].Box.X)
			}
		}
		// The status and time stay at the right edge, where they always are.
		if right := g.Bubble.X + g.Bubble.W - chatMessageGeometryInsetX; data.outgoing() && g.Time.Box.X+g.Time.Box.W != right {
			t.Errorf("%s: time ends at %v, not at %v", name, g.Time.Box.X+g.Time.Box.W, right)
		}
	}
}

func TestChatMessageGeometryChipsShowPicturesAndSmallWords(t *testing.T) {
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()
	chip := func(text string) chatMessageGeometryChip {
		data := chatMessageGeometryTestIncoming("ok")
		data.Reactions = []chatReaction{{Emoji: text, Voters: []chatVoter{{ID: "!1", Name: "a"}}}}

		return chatMessageGeometryFor(data, 415, chatMessageGeometryTestTextSize).Chips[0]
	}
	if got := chip("👍"); got.Picture == nil || got.Emoji.Text != "" || got.Emoji.Box.W != 17 || got.Emoji.Box.H != 17 ||
		got.Emoji.Box.Y < got.Box.Y || got.Emoji.Box.Y+got.Emoji.Box.H > got.Box.Y+got.Box.H {
		t.Errorf("picture: %+v", got)
	}
	for _, word := range []string{"LOL", "+1", "1", "好"} {
		if got := chip(word); got.Picture != nil || got.Size != chatMessageGeometryTestTextSize-2 || got.Emoji.Text != word {
			t.Errorf("%q: %+v", word, got)
		}
	}
	// Emoji which the emoji font has no single picture of stay emoji.
	for _, emoji := range []string{"🫡", "🤷‍♂️"} {
		if got := chip(emoji); got.Picture != nil || got.Size != chatMessageRowEmojiSize || got.Emoji.Text != chatEmojiText(emoji) {
			t.Errorf("%q: %+v", emoji, got)
		}
	}
}

func BenchmarkChatMessageGeometry(b *testing.B) {
	app := fynetest.NewApp()
	defer app.Quit()
	data := chatMessageGeometryTestReactions(chatMessageGeometryTestQuote(
		chatMessageGeometryTestIncoming(strings.Repeat("A longer message which wraps. ", 7)), "SMP", "Morning, btw."), 3)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		// A new width each step, as while the window is resized.
		chatMessageGeometryFor(data, float32(415+i%300), chatMessageGeometryTestTextSize)
	}
}

func TestMessageTimeLabel(t *testing.T) {
	if got := messageTimeLabel(time.Date(2026, 2, 11, 8, 7, 0, 0, time.Local)); got != "08:07" {
		t.Fatalf("unexpected time label: %q", got)
	}
	// A message without a time shows none.
	if got := messageTimeLabel(time.Time{}); got != "" {
		t.Fatalf("unexpected zero time label: %q", got)
	}
}
