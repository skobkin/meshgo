package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// transactionSaves write through an edit transaction: the shared one, and the
// channels' own.
var transactionSaves = map[string]func(context.Context, *NodeSettingsService, NodeSettingsTarget) error{
	"owner": func(ctx context.Context, s *NodeSettingsService, target NodeSettingsTarget) error {
		return s.SaveUserSettings(ctx, target, NodeUserSettings{LongName: "n"})
	},
	"channels": func(ctx context.Context, s *NodeSettingsService, target NodeSettingsTarget) error {
		return s.SaveChannelSettings(ctx, target, NodeChannelSettingsList{
			Channels: []NodeChannelSettings{{Name: "new", PSK: []byte{1}}},
		})
	},
}

func TestUnconfirmedCommit(t *testing.T) {
	isCommit := func(message *generated.AdminMessage) bool { return message.GetCommitEditSettings() }
	isWrite := func(message *generated.AdminMessage) bool {
		return message.GetSetOwner() != nil || message.GetSetChannel() != nil
	}
	disconnect := func(node *settingsNode) {
		node.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	}
	fail := func(node *settingsNode, id uint32, reason generated.Routing_Error) {
		node.bus.Publish(bus.TopicMessageStatus, domain.MessageStatusUpdate{
			DeviceMessageID: stringFromUint32(id), Status: domain.MessageStatusFailed, Reason: reason.String(),
		})
	}
	on := func(match func(*generated.AdminMessage) bool, then func(*settingsNode, sentAdmin)) func(*settingsNode) {
		return func(node *settingsNode) {
			node.hook = func(sent sentAdmin) bool {
				if !match(sent.message) {
					return false
				}
				then(node, sent)

				return true
			}
		}
	}
	refuse := func(match func(*generated.AdminMessage) bool, reason generated.Routing_Error) func(*settingsNode) {
		return on(match, func(node *settingsNode, sent sentAdmin) { fail(node, sent.id, reason) })
	}
	failCommit := func(err error) func(*settingsNode) {
		return func(node *settingsNode) {
			node.sendErr = func(message *generated.AdminMessage) error {
				if isCommit(message) {
					return fmt.Errorf("send admin frame: %w", err)
				}

				return nil
			}
		}
	}
	local := mustLocalNodeTarget()
	remote := NodeSettingsTarget{NodeID: "!00000001"}

	for _, tc := range []struct {
		name        string
		target      NodeSettingsTarget
		prepare     func(*settingsNode)
		unconfirmed bool
	}{
		{"link lost after the commit", local, on(isCommit, func(node *settingsNode, _ sentAdmin) { disconnect(node) }), true},
		{"no answer to the commit", local, on(isCommit, func(*settingsNode, sentAdmin) {}), true},
		{"the write of the commit fails", local, failCommit(radio.ErrWriteFailed), true},
		{"the commit is never written", local, failCommit(radio.ErrNotConnected), false},
		{"link lost before the commit", local, on(isWrite, func(node *settingsNode, sent sentAdmin) {
			node.status(sent.id, domain.MessageStatusAcked)
			disconnect(node)
		}), false},
		{"link lost under a write", local, on(isWrite, func(node *settingsNode, _ sentAdmin) { disconnect(node) }), false},
		{"commit refused", local, refuse(isCommit, generated.Routing_BAD_REQUEST), false},
		{"local commit which times out in the radio", local, refuse(isCommit, generated.Routing_TIMEOUT), false},
		{"remote commit, no retransmission left", remote, refuse(isCommit, generated.Routing_MAX_RETRANSMIT), true},
		{"remote commit, timed out", remote, refuse(isCommit, generated.Routing_TIMEOUT), true},
		{"remote commit, no response", remote, refuse(isCommit, generated.Routing_NO_RESPONSE), true},
		{"remote commit refused", remote, refuse(isCommit, generated.Routing_ADMIN_BAD_SESSION_KEY), false},
		{"remote write not delivered", remote, refuse(isWrite, generated.Routing_MAX_RETRANSMIT), false},
	} {
		for name, save := range transactionSaves {
			t.Run(name+": "+tc.name, func(t *testing.T) {
				service, node := newSettingsNode(t)
				tc.prepare(node)
				ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
				defer cancel()

				err := save(ctx, service, tc.target)
				if err == nil || errors.Is(err, ErrSaveUnconfirmed) != tc.unconfirmed {
					t.Fatalf("error %v, want unconfirmed %t", err, tc.unconfirmed)
				}
			})
		}
	}
}

func TestCommitCanceledAfterItWasWritten(t *testing.T) {
	for name, save := range transactionSaves {
		t.Run(name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			node.hook = func(sent sentAdmin) bool {
				if !sent.message.GetCommitEditSettings() {
					return false
				}
				cancel()

				return true
			}

			err := save(ctx, service, mustLocalNodeTarget())
			if !errors.Is(err, ErrSaveUnconfirmed) || !errors.Is(err, context.Canceled) {
				t.Fatalf("error %v", err)
			}
		})
	}
}

func TestRefusalIsNoUnconfirmedSaveOnceTheTimeIsUp(t *testing.T) {
	service, _ := newSettingsNode(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, target := range []NodeSettingsTarget{mustLocalNodeTarget(), {NodeID: "!00000001"}} {
		refusal := &deliveryError{reason: generated.Routing_BAD_REQUEST.String()}

		if err := service.unconfirmedSave(ctx, target, "commit", true, refusal); errors.Is(err, ErrSaveUnconfirmed) {
			t.Errorf("local %t: %v", target.IsLocal, err)
		}
	}
}

// The two arrive on their own subscriptions, so either may be taken first.
func TestRefusedCommitWithTheLinkLostRightBehindIt(t *testing.T) {
	for name, save := range transactionSaves {
		t.Run(name, func(t *testing.T) {
			for range 30 {
				service, node := newSettingsNode(t)
				node.hook = func(sent sentAdmin) bool {
					if !sent.message.GetCommitEditSettings() {
						return false
					}
					node.status(sent.id, domain.MessageStatusFailed)
					node.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})

					return true
				}

				err := save(t.Context(), service, mustLocalNodeTarget())
				var refusal *deliveryError
				if !errors.As(err, &refusal) || errors.Is(err, ErrSaveUnconfirmed) {
					t.Fatalf("error %v", err)
				}
			}
		})
	}
}
