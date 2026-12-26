package app

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestSaveReportsTheNodesWarnings(t *testing.T) {
	service, node := newSettingsNode(t)
	notify := func(level generated.LogRecord_Level, message string) {
		node.bus.Publish(bus.TopicClientNotification, busmsg.ClientNotification{Level: level, Message: message})
	}
	node.hook = func(sent sentAdmin) bool {
		switch adminKind(sent.message) {
		case "owner":
			notify(generated.LogRecord_INFO, "just so you know")
			notify(generated.LogRecord_WARNING, " rejected\nthe name\x00 ")
			notify(generated.LogRecord_WARNING, " rejected\nthe name\x00 ")
		case "commit":
			notify(generated.LogRecord_ERROR, strings.Repeat("я", 500))
		}

		return false
	}
	ctx, report := WithSaveReport(t.Context())

	if err := service.SaveUserSettings(ctx, mustLocalNodeTarget(), NodeUserSettings{LongName: "n"}); err != nil {
		t.Fatalf("save: %v", err)
	}

	got := report.Warnings()
	want := []string{"rejected the name", strings.Repeat("я", saveWarningMaxRunes) + "…"}
	if !slices.Equal(got, want) {
		t.Fatalf("warnings: %q", got)
	}
	if !utf8.ValidString(got[1]) {
		t.Fatal("cut inside a rune")
	}
}

// Duty cycle and rate limit warnings name the message which caused them; they may
// be about something else than the save.
func TestSaveIgnoresWarningsAboutOtherMessages(t *testing.T) {
	service, node := newSettingsNode(t)
	notify := func(replyID uint32, message string) {
		node.bus.Publish(bus.TopicClientNotification, busmsg.ClientNotification{
			Level: generated.LogRecord_WARNING, Message: message, ReplyID: replyID,
		})
	}
	var first uint32
	node.hook = func(sent sentAdmin) bool {
		switch adminKind(sent.message) {
		case "owner":
			first = sent.id
			notify(9999, "another message")
			notify(sent.id, "this message")
			notify(0, "no message")
		case "commit":
			notify(first, "an earlier message")
		}

		return false
	}
	ctx, report := WithSaveReport(t.Context())

	if err := service.SaveUserSettings(ctx, mustLocalNodeTarget(), NodeUserSettings{LongName: "n"}); err != nil {
		t.Fatalf("save: %v", err)
	}

	want := []string{"this message", "no message", "an earlier message"}
	if got := report.Warnings(); !slices.Equal(got, want) {
		t.Fatalf("warnings: %q", got)
	}
}
