package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// The answer arrives just before the connection is lost, as when the node reboots
// after a commit.
func TestSaveSucceedsWhenTheAnswerComesBeforeTheDisconnect(t *testing.T) {
	disconnect := func(node *settingsNode) {
		node.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	}
	for range 20 {
		service, node := newSettingsNode(t)
		node.hook = func(sent sentAdmin) bool {
			if adminKind(sent.message) != "commit" {
				return false
			}
			node.status(sent.id, domain.MessageStatusAcked)
			disconnect(node)

			return true
		}

		if err := saveOwnerWithShortTimeout(t, service, mustLocalNodeTarget()); err != nil {
			t.Fatalf("save: %v", err)
		}
	}

	for range 20 {
		service, node := newSettingsNode(t)
		node.hook = func(sent sentAdmin) bool {
			node.answer(sent)
			disconnect(node)

			return true
		}

		if _, err := service.LoadUserSettings(t.Context(), mustLocalNodeTarget()); err != nil {
			t.Fatalf("load: %v", err)
		}
	}
}

func TestSaveStopsWhenCanceledOrTimedOut(t *testing.T) {
	stages := map[string]struct {
		silent func(*generated.AdminMessage) bool
		want   []string
	}{
		"read":   {func(m *generated.AdminMessage) bool { return m.GetGetOwnerRequest() }, nil},
		"begin":  {func(m *generated.AdminMessage) bool { return m.GetBeginEditSettings() }, []string{"begin@1"}},
		"commit": {func(m *generated.AdminMessage) bool { return m.GetCommitEditSettings() }, []string{"begin@1", "owner@1", "commit@1"}},
	}
	for name, stage := range stages {
		for _, want := range []error{context.Canceled, context.DeadlineExceeded} {
			t.Run(name+": "+want.Error(), func(t *testing.T) {
				service, node := newSettingsNode(t)
				ctx, cancel := context.WithCancel(t.Context())
				if errors.Is(want, context.DeadlineExceeded) {
					ctx, cancel = context.WithTimeout(t.Context(), 100*time.Millisecond)
				}
				defer cancel()
				node.hook = func(sent sentAdmin) bool {
					if !stage.silent(sent.message) {
						return false
					}
					if errors.Is(want, context.Canceled) {
						cancel()
					}

					return true
				}

				err := service.SaveUserSettings(ctx, mustLocalNodeTarget(), NodeUserSettings{LongName: "n"})
				if !errors.Is(err, want) {
					t.Fatalf("error %v, want %v", err, want)
				}
				if got := writtenTo(node); !slices.Equal(got, stage.want) {
					t.Fatalf("sent %v, want %v", got, stage.want)
				}

				// The next save is not held up.
				node.hook = nil
				if err := saveOwnerWithShortTimeout(t, service, mustLocalNodeTarget()); err != nil {
					t.Fatalf("next save: %v", err)
				}
			})
		}
	}
}
