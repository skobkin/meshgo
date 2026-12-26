package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
)

// openDetailsOn opens the packet details of a shown message the way its menu
// does, and tells where the bubble and the pop-up are.
func (h *movesTestTab) openDetailsOn(t *testing.T, body string) (bubble, details chatAnchor) {
	t.Helper()
	timeline := timelineOf(h.tab)
	data := shownMessage(t, h.tab, body).data
	bubble, ok := timeline.bubbleAnchor(data.Key)
	if !ok {
		t.Fatalf("no bubble of %q", body)
	}
	h.parts().openDetails(data, bubble, false)
	popup, ok := h.window.Canvas().Overlays().Top().(*chatPopup)
	if !ok {
		t.Fatal("expected the details")
	}

	return bubble, chatAnchor{Position: popup.frame.Position(), Size: popup.frame.Size()}
}

func TestChatsTabDetailsOpenBesideTheBubble(t *testing.T) {
	tests := []struct {
		name      string
		width     float32
		direction domain.MessageDirection
		// filled puts the message at the bottom of the window.
		filled, beside bool
	}{
		{name: "room beside", width: 1200, direction: domain.MessageDirectionIn, beside: true},
		{name: "narrow window", width: 480, direction: domain.MessageDirectionIn},
		{name: "near the bottom", width: 1200, direction: domain.MessageDirectionOut, filled: true, beside: true},
		{name: "outgoing", width: 1200, direction: domain.MessageDirectionOut, beside: true},
		{name: "outgoing in a narrow window", width: 440, direction: domain.MessageDirectionOut},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			h.window.Resize(fyne.NewSize(tc.width, 600))
			if tc.filled {
				h.fillHistory(t)
			}
			body := "a message which is long enough to need some room"
			h.store.AppendMessage(domain.ChatMessage{
				ChatKey: "channel:0", DeviceMessageID: "900", Body: body, Direction: tc.direction, At: time.Now().Add(time.Hour),
				// A failure makes the details tall.
				Status: domain.MessageStatusFailed, StatusReason: "TIMEOUT",
			})
			h.ui.waitFor(t, func() bool { return hasMessage(h.tab, body) })
			timelineOf(h.tab).ScrollToEnd()
			h.ui.run()

			bubble, details := h.openDetailsOn(t, body)

			window, edge := h.window.Canvas().Size(), theme.Padding()
			right := bubble.Position.X + bubble.Size.Width + edge
			if tc.direction == domain.MessageDirectionOut {
				right = bubble.Position.X - edge - details.Size.Width
			}
			beside := details.Position.X == right
			if beside != tc.beside {
				t.Fatalf("expected beside %v, got bubble %v and details %v", tc.beside, bubble, details)
			}
			bottom := details.Position.Y + details.Size.Height
			if details.Position.X < 0 || details.Position.Y < 0 || details.Position.X+details.Size.Width > window.Width || bottom > window.Height {
				t.Fatalf("expected the details inside %v, got %v", window, details)
			}
			if !beside {
				// Below or above the message, so that it can still be read.
				if details.Position.Y < bubble.Position.Y+bubble.Size.Height && bottom > bubble.Position.Y {
					t.Fatalf("expected the details off the message %v, got %v", bubble, details)
				}

				return
			}
			want := min(bubble.Position.Y, window.Height-details.Size.Height-edge)
			if details.Position.Y != want {
				t.Fatalf("expected the top at %v, got %v (bubble %v)", want, details.Position.Y, bubble)
			}
			if tc.filled && want == bubble.Position.Y {
				t.Fatalf("expected the message to be near the bottom, got %v in %v", bubble, window)
			}
		})
	}
}
