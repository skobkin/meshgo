package app

import (
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func newTrackedSettingsNode(t *testing.T) (*NodeSettingsService, *settingsNode, *NodeCapabilitiesTracker) {
	t.Helper()
	service, node := newSettingsNode(t)
	node.configs[generated.AdminMessage_DEVICE_CONFIG] = &generated.Config{
		PayloadVariant: &generated.Config_Device{Device: &generated.Config_DeviceConfig{}},
	}
	tracker := NewNodeCapabilitiesTracker()
	feed(tracker, localNodeFrame(1, 1))
	service.TrackCapabilities(tracker)

	return service, node, tracker
}

func TestNodeSettingsServiceRecordsSavedOwnerAndRole(t *testing.T) {
	t.Parallel()

	service, node, tracker := newTrackedSettingsNode(t)
	ctx, target := t.Context(), mustLocalNodeTarget()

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

	node.hook = func(sent sentAdmin) bool {
		if sent.message.GetSetOwner() == nil && sent.message.GetSetConfig() == nil {
			return false
		}
		node.status(sent.id, domain.MessageStatusFailed)

		return true
	}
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

// The page may not know the flag, but the node keeps it.
func TestNodeSettingsServiceRecordsKeptLicenseFlag(t *testing.T) {
	t.Parallel()

	service, node, tracker := newTrackedSettingsNode(t)
	node.owner = &generated.User{IsLicensed: true}

	settings := NodeUserSettings{LongName: "n", HamLicensedUnknown: true}
	if err := service.SaveUserSettings(t.Context(), mustLocalNodeTarget(), settings); err != nil {
		t.Fatalf("save user: %v", err)
	}
	if licensed, known := tracker.Current().Licensed(); !licensed || !known {
		t.Fatalf("recorded licensed=%v known=%v", licensed, known)
	}
}

// Switching licensed mode on gives a 2.8 node a new number during the save.
func TestNodeSettingsServiceRecordsOwnerAfterNumberChange(t *testing.T) {
	t.Parallel()

	service, node, tracker := newTrackedSettingsNode(t)
	node.hook = func(sent sentAdmin) bool {
		if sent.message.GetSetOwner() == nil || sent.to != 1 {
			return false
		}
		feed(tracker, localNodeFrame(2, 1))
		node.renumber()

		return true
	}

	if err := service.SaveUserSettings(t.Context(), mustLocalNodeTarget(), NodeUserSettings{HamLicensed: true}); err != nil {
		t.Fatalf("save user: %v", err)
	}
	if licensed, known := tracker.Current().Licensed(); !licensed || !known {
		t.Fatalf("recorded licensed=%v known=%v", licensed, known)
	}
}
