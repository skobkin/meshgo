package ui

import (
	"slices"
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
)

// A reply, reaction or resend would send a plain text, which isn't what the line
// of a waypoint stands for.
func TestWaypointLineAllowsNoReplyReactionOrResend(t *testing.T) {
	for name, message := range map[string]domain.ChatMessage{
		"received":   {Direction: domain.MessageDirectionIn, Status: domain.MessageStatusSent},
		"failed own": {Direction: domain.MessageDirectionOut, Status: domain.MessageStatusFailed},
	} {
		t.Run(name, func(t *testing.T) {
			message.DeviceMessageID, message.ChatKey, message.Body = "5", "channel:0", "📍 Camp"
			message.MetaJSON = `{"from":"!00000002","waypoint_id":7}`
			data := chatMessageData{Message: message}
			data.Actions = chatMessageActionsFor(data)

			if data.Actions.Reply || data.Actions.React || data.Actions.Resend {
				t.Fatalf("unexpected actions: %+v", data.Actions)
			}
			if !data.Actions.CopyText || !data.Actions.Details {
				t.Fatalf("expected copy and details: %+v", data.Actions)
			}
			if latestReplyTarget([]domain.ChatMessage{message}) != nil {
				t.Fatal("expected no reply target")
			}
			menu := newChatMessageMenu(data, false, chatMessageMenuHandlers{
				Resend: func(chatMessageData) {}, Reply: func(chatMessageData) {}, React: func(chatMessageData) {},
			})
			var enabled []string
			for _, item := range menu.Items {
				if !item.Disabled {
					enabled = append(enabled, item.Label)
				}
			}
			if slices.Contains(enabled, "Reply") || slices.Contains(enabled, "Add reaction") || slices.Contains(enabled, "Resend") {
				t.Fatalf("unexpected menu entries: %v", enabled)
			}
		})
	}
}
