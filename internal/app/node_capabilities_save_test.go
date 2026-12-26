package app

import (
	"testing"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestNodeSettingsServiceRecordsSavedOwnerAndRole(t *testing.T) {
	t.Parallel()

	var messageBus bus.MessageBus
	var packetID uint32
	status := domain.MessageStatusSent
	service, messageBus := newTestNodeSettingsService(t, stubAdminSender{
		send: func(uint32, uint32, bool, *generated.AdminMessage) (string, error) {
			packetID++
			messageBus.Publish(bus.TopicMessageStatus, domain.MessageStatusUpdate{
				DeviceMessageID: stringFromUint32(packetID),
				Status:          status,
			})

			return stringFromUint32(packetID), nil
		},
	}, true)
	tracker := NewNodeCapabilitiesTracker()
	feed(tracker, myInfo(0x2a, "a"))
	service.TrackCapabilities(tracker)
	ctx, cancel := contextWithTimeout(t)
	defer cancel()
	target := NodeSettingsTarget{NodeID: "!0000002a", IsLocal: true}

	if err := service.SaveUserSettings(ctx, target, NodeUserSettings{HamLicensed: true}); err != nil {
		t.Fatalf("save user: %v", err)
	}
	if err := service.SaveDeviceSettings(ctx, target, NodeDeviceSettings{Role: int32(generated.Config_DeviceConfig_TAK)}); err != nil {
		t.Fatalf("save device: %v", err)
	}
	licensed, _ := tracker.Current().Licensed()
	role, _ := tracker.Current().DeviceRole()
	if !licensed || role != generated.Config_DeviceConfig_TAK {
		t.Fatalf("saves weren't recorded: %v %v", licensed, role)
	}

	status = domain.MessageStatusFailed
	if err := service.SaveUserSettings(ctx, target, NodeUserSettings{}); err == nil {
		t.Fatalf("expected the save to fail")
	}
	if err := service.SaveDeviceSettings(ctx, target, NodeDeviceSettings{}); err == nil {
		t.Fatalf("expected the save to fail")
	}
	licensed, _ = tracker.Current().Licensed()
	role, _ = tracker.Current().DeviceRole()
	if !licensed || role != generated.Config_DeviceConfig_TAK {
		t.Fatalf("failed saves were recorded: %v %v", licensed, role)
	}
}
