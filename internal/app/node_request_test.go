package app

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func expectRefusal(t *testing.T, err, want error, text string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
	var refused refusedRequest
	if !errors.As(err, &refused) || refused.Error() != text {
		t.Fatalf("text: %v", err)
	}
}

const (
	nodeChangedText = "The connected node has changed. Check it and try again."
	nodeUnknownText = "The node is not ready yet. Try again in a moment."
)

func TestNodeSettingsRefuseAnotherNode(t *testing.T) {
	t.Run("replaced", func(t *testing.T) {
		service, node := newSettingsNode(t)
		node.replaced = 7
		err := service.RebootNode(t.Context(), mustLocalNodeTarget())
		expectRefusal(t, err, radio.ErrNodeChanged, nodeChangedText)
		if len(node.sent) != 0 {
			t.Fatalf("sent %v", node.sent[0].message)
		}
	})
	t.Run("not identified", func(t *testing.T) {
		service, node := newSettingsNode(t)
		node.unidentified = true
		err := service.RebootNode(t.Context(), mustLocalNodeTarget())
		expectRefusal(t, err, radio.ErrNodeUnknown, nodeUnknownText)
	})
	t.Run("between two steps of a save", func(t *testing.T) {
		service, node := newSettingsNode(t)
		setChannelLayout(node, "A0 B1")
		node.hook = func(sent sentAdmin) bool {
			if sent.message.GetSetChannel() != nil {
				node.replaced = 7
			}

			return false
		}
		err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), NodeChannelSettingsList{
			Channels: []NodeChannelSettings{{Name: "C"}, {Name: "D"}},
		})
		expectRefusal(t, err, radio.ErrNodeChanged, nodeChangedText)
		written := node.written()
		if len(written) != 2 || written[1].message.GetSetChannel() == nil {
			t.Fatalf("%d messages written, want begin and one channel", len(written))
		}
	})
}

func TestNodeSettingsReachARemoteNodeThroughTheExpectedOne(t *testing.T) {
	remote := NodeSettingsTarget{NodeID: "!00000005", LocalNodeID: "!00000001"}
	service, node := newSettingsNode(t)
	node.hook = func(sent sentAdmin) bool {
		node.status(sent.id, domain.MessageStatusAcked)

		return true
	}
	if err := service.RebootNode(t.Context(), remote); err != nil {
		t.Fatalf("through the right node: %v", err)
	}
	if len(node.sent) != 1 || node.sent[0].to != 5 {
		t.Fatalf("sent %v", node.sent)
	}

	node.replaced, node.sent = 7, nil
	err := service.RebootNode(t.Context(), remote)
	expectRefusal(t, err, radio.ErrNodeChanged, nodeChangedText)
	if len(node.sent) != 0 {
		t.Fatalf("sent %v", node.sent)
	}
}

// The number changes while a save is running, and what follows names the new one.
func TestNodeSettingsFollowANumberChangeForTheLocalNode(t *testing.T) {
	service, node := newSettingsNode(t)
	var ids []string
	node.hook = func(sent sentAdmin) bool {
		if sent.message.GetBeginEditSettings() {
			node.status(sent.id, domain.MessageStatusAcked)
			node.renumber()

			return true
		}

		return false
	}
	sender := &recordingAdmin{settingsNode: node, ids: &ids}
	service.radio = sender
	node.configs[generated.AdminMessage_DEVICE_CONFIG] = &generated.Config{
		PayloadVariant: &generated.Config_Device{Device: &generated.Config_DeviceConfig{}},
	}
	if err := service.SaveDeviceSettings(t.Context(), mustLocalNodeTarget(), NodeDeviceSettings{}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if first, last := ids[0], ids[len(ids)-1]; first != "!00000001" || last != "!00000002" {
		t.Fatalf("local node IDs: %v", ids)
	}
}

type recordingAdmin struct {
	*settingsNode
	ids *[]string
}

func (r *recordingAdmin) SendAdmin(to, channel uint32, wantResponse bool, payload *generated.AdminMessage, localNodeID string) (string, error) {
	*r.ids = append(*r.ids, localNodeID)

	return r.settingsNode.SendAdmin(to, channel, wantResponse, payload, localNodeID)
}

// refusingRadio refuses the requests of the other services as the radio service
// does for a replaced node, and keeps the node they named.
type refusingRadio struct{ named []string }

func (r *refusingRadio) refuse(localNodeID string) (string, error) {
	r.named = append(r.named, localNodeID)

	return "", fmt.Errorf("send frame: %w", radio.ErrNodeChanged)
}

func (r *refusingRadio) SendAdmin(_, _ uint32, _ bool, _ *generated.AdminMessage, local string) (string, error) {
	return r.refuse(local)
}

func (r *refusingRadio) SendTraceroute(_, _ uint32, local string) (string, error) {
	return r.refuse(local)
}

func (r *refusingRadio) SendNodeInfoRequest(_, _ uint32, _ *generated.User, local string) (string, error) {
	return r.refuse(local)
}

func (r *refusingRadio) SendTelemetryRequest(_, _ uint32, _ radio.TelemetryRequestKind, local string) (string, error) {
	return r.refuse(local)
}

func TestNodeRequestsNameTheConnectedNode(t *testing.T) {
	sender := &refusingRadio{}
	messageBus := bus.New(discardLogger())
	t.Cleanup(messageBus.Close)
	connected := func() (busmsg.ConnectionStatus, bool) {
		return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
	}
	overview := NewNodeOverviewService(sender, domain.NewNodeStore(), nil, nil, nil, connected, discardLogger())
	favorite := NewNodeFavoriteService(sender, domain.NewNodeStore(), messageBus,
		func() string { return "!00000001" }, connected, discardLogger())
	traceroute := NewTracerouteService(messageBus, sender, domain.NewNodeStore(), connected, discardLogger(), 0)

	requests := []func(local string) error{
		func(local string) error {
			return overview.RequestUserInfo(t.Context(), "!0000002a", LocalNodeSnapshot{ID: local})
		},
		func(local string) error {
			return overview.RequestTelemetry(t.Context(), "!0000002a", local, radio.TelemetryRequestDevice)
		},
		func(local string) error {
			_, err := traceroute.StartTraceroute(t.Context(), TracerouteTarget{NodeID: "!0000002a", LocalNodeID: local})

			return err
		},
	}
	for _, request := range requests {
		expectRefusal(t, request("!00000001"), radio.ErrNodeChanged, nodeChangedText)
	}
	expectRefusal(t, favorite.SetFavorite(t.Context(), "!0000002a", true), radio.ErrNodeChanged, nodeChangedText)
	if want := []string{"!00000001", "!00000001", "!00000001", "!00000001"}; !slices.Equal(sender.named, want) {
		t.Fatalf("named %v", sender.named)
	}

	// Without the node nothing is handed to the radio service.
	sender.named = nil
	for _, request := range requests[1:] {
		expectRefusal(t, request(""), radio.ErrNodeUnknown, nodeUnknownText)
	}
	if len(sender.named) != 0 {
		t.Fatalf("sent for %v", sender.named)
	}
}
