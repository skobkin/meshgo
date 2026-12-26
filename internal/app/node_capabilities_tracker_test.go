package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const testLocalNum = uint32(0x10)

func myInfo(num uint32, deviceID string) radio.DecodedFrame {
	return radio.DecodedFrame{MyInfo: &radio.MyInfo{NodeNum: num, DeviceID: []byte(deviceID)}}
}

func metadataFrame(version string) radio.DecodedFrame {
	return radio.DecodedFrame{DeviceMetadata: &generated.DeviceMetadata{
		FirmwareVersion: version,
		Role:            generated.Config_DeviceConfig_TRACKER,
	}}
}

func presetsFrame() radio.DecodedFrame {
	return radio.DecodedFrame{RegionPresets: testPresetMap()}
}

func licensedFrame(licensed bool) radio.DecodedFrame {
	return radio.DecodedFrame{LocalUser: &generated.User{IsLicensed: licensed, Role: generated.Config_DeviceConfig_CLIENT}}
}

func completeFrame() radio.DecodedFrame {
	return radio.DecodedFrame{ConfigCompleteID: 5}
}

func adminFrame(from uint32, message *generated.AdminMessage) radio.DecodedFrame {
	return radio.DecodedFrame{AdminMessage: &busmsg.AdminMessageEvent{From: from, Message: message}}
}

func feed(tracker *NodeCapabilitiesTracker, frames ...radio.DecodedFrame) {
	for _, frame := range frames {
		tracker.handleFrame(frame)
	}
}

type capabilitiesView struct {
	version  string
	presets  bool
	licensed bool
	known    bool
	role     generated.Config_DeviceConfig_Role
}

func viewOf(c NodeCapabilities) capabilitiesView {
	_, presets := c.PresetConstraint(regionUS)
	licensed, known := c.Licensed()
	role, _ := c.DeviceRole()

	return capabilitiesView{version: c.FirmwareVersion().String(), presets: presets, licensed: licensed, known: known, role: role}
}

func TestNodeCapabilitiesTrackerLifetime(t *testing.T) {
	t.Parallel()

	tracker := NewNodeCapabilitiesTracker()
	step := func(name string, want capabilitiesView, frames ...radio.DecodedFrame) {
		t.Helper()
		feed(tracker, frames...)
		if got := viewOf(tracker.Current()); got != want {
			t.Fatalf("%s: got %+v, want %+v", name, got, want)
		}
	}
	download := func(version string, presets bool) []radio.DecodedFrame {
		frames := []radio.DecodedFrame{myInfo(testLocalNum, "a"), licensedFrame(true), metadataFrame(version)}
		if presets {
			frames = append(frames, presetsFrame())
		}

		return append(frames, completeFrame())
	}
	full := capabilitiesView{version: "2.8.0", presets: true, licensed: true, known: true, role: generated.Config_DeviceConfig_TRACKER}
	noPresets := full
	noPresets.presets = false

	step("first download", full, download("2.8.0", true)...)
	step("reconnect to the same node", full, myInfo(testLocalNum, "a"))
	step("same node, new number", full, myInfo(testLocalNum+1, "a"))
	step("and back without a device id", full, myInfo(testLocalNum+1, ""))

	// Firmware which sends no preset map must not keep the old one.
	step("download without a map", full, myInfo(testLocalNum, "a"), licensedFrame(true), metadataFrame("2.8.0"))
	step("download without a map, done", noPresets, completeFrame())
	step("map again", full, download("2.8.0", true)...)

	// Metadata which a download lacks is dropped at its end.
	// The owner's entry has the role too, which the metadata would repeat.
	asClient := full
	asClient.role = generated.Config_DeviceConfig_CLIENT
	step("download without metadata", asClient, myInfo(testLocalNum, "a"), licensedFrame(true), presetsFrame())
	step("download without metadata, done",
		capabilitiesView{licensed: true, known: true, presets: true, role: generated.Config_DeviceConfig_CLIENT},
		completeFrame())
	step("metadata again", full, download("2.8.0", true)...)
	// Without a download there is nothing to drop.
	step("stray completion", full, completeFrame())

	step("another node", capabilitiesView{}, myInfo(testLocalNum+2, "b"))
	step("its data", full, licensedFrame(true), metadataFrame("2.8.0"), presetsFrame(), completeFrame())
	step("another device with the same number", capabilitiesView{}, myInfo(testLocalNum+2, "c"))
	feed(tracker, metadataFrame("2.8.0"))
	step("another number without a device id", capabilitiesView{}, myInfo(testLocalNum+3, ""))
}

func TestNodeCapabilitiesTrackerOwnerSources(t *testing.T) {
	t.Parallel()

	tracker := NewNodeCapabilitiesTracker()
	check := func(name string, licensed bool, role generated.Config_DeviceConfig_Role) {
		t.Helper()
		c := tracker.Current()
		gotLicensed, _ := c.Licensed()
		gotRole, _ := c.DeviceRole()
		if gotLicensed != licensed || gotRole != role {
			t.Fatalf("%s: licensed %v role %v", name, gotLicensed, gotRole)
		}
	}
	owner := func(licensed bool) *generated.AdminMessage {
		return &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetOwnerResponse{
			GetOwnerResponse: &generated.User{IsLicensed: licensed},
		}}
	}
	device := &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetConfigResponse{
		GetConfigResponse: &generated.Config{PayloadVariant: &generated.Config_Device{
			Device: &generated.Config_DeviceConfig{Role: generated.Config_DeviceConfig_TAK},
		}},
	}}
	lora := &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetConfigResponse{
		GetConfigResponse: &generated.Config{PayloadVariant: &generated.Config_Lora{Lora: &generated.Config_LoRaConfig{}}},
	}}

	tracker.RecordOwner("!00000000", true)
	check("save before any node", false, generated.Config_DeviceConfig_CLIENT)
	feed(tracker, myInfo(testLocalNum, "a"), licensedFrame(false))
	check("node info", false, generated.Config_DeviceConfig_CLIENT)
	feed(tracker, adminFrame(testLocalNum+1, owner(true)), adminFrame(testLocalNum+1, device))
	check("another node's responses", false, generated.Config_DeviceConfig_CLIENT)
	feed(tracker, adminFrame(testLocalNum, owner(true)), adminFrame(testLocalNum, device), adminFrame(testLocalNum, lora))
	check("own responses", true, generated.Config_DeviceConfig_TAK)

	tracker.RecordOwner("!00000010", false)
	tracker.RecordDeviceRole("!00000010", generated.Config_DeviceConfig_ROUTER)
	check("saves", false, generated.Config_DeviceConfig_ROUTER)
	tracker.RecordOwner("!00000099", true)
	tracker.RecordDeviceRole("!00000099", generated.Config_DeviceConfig_TAK)
	check("saves to another node", false, generated.Config_DeviceConfig_ROUTER)

	// Turning licensed mode on changes the number before the save is over.
	feed(tracker, myInfo(testLocalNum+1, "a"))
	tracker.RecordOwner("!00000010", true)
	check("save to the old number", true, generated.Config_DeviceConfig_ROUTER)
	feed(tracker, myInfo(testLocalNum+5, "b"))
	tracker.RecordOwner("!00000010", true)
	check("save to a node which is gone", false, generated.Config_DeviceConfig_CLIENT)

	var missing *NodeCapabilitiesTracker
	missing.RecordOwner("!00000010", true)
	missing.RecordDeviceRole("!00000010", generated.Config_DeviceConfig_TAK)
}

func TestNodeCapabilitiesTrackerAnnouncesChanges(t *testing.T) {
	t.Parallel()

	messageBus := bus.New(slog.New(slog.DiscardHandler))
	defer messageBus.Close()
	changes := messageBus.Subscribe(bus.TopicNodeCapabilities)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tracker := NewNodeCapabilitiesTracker()
	tracker.Start(ctx, messageBus)

	await := func() {
		t.Helper()
		select {
		case raw := <-changes:
			if _, ok := raw.(NodeCapabilitiesChanged); !ok {
				t.Fatalf("unexpected payload %T", raw)
			}
		case <-time.After(time.Second):
			t.Fatalf("no change announced")
		}
	}
	messageBus.Publish(bus.TopicRadioFrom, myInfo(testLocalNum, "a"))
	messageBus.Publish(bus.TopicRadioFrom, metadataFrame("2.8.0"))
	await()
	if got := tracker.Current().FirmwareVersion(); got != 20800 {
		t.Fatalf("version = %v", got)
	}

	// The same data again is no change, so pages aren't rebuilt.
	for drained := false; !drained; {
		select {
		case <-changes:
		case <-time.After(50 * time.Millisecond):
			drained = true
		}
	}
	messageBus.Publish(bus.TopicRadioFrom, myInfo(testLocalNum, "a"))
	messageBus.Publish(bus.TopicRadioFrom, metadataFrame("2.8.0"))
	messageBus.Publish(bus.TopicRadioFrom, completeFrame())
	select {
	case <-changes:
		t.Fatalf("unchanged data was announced")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestNodeCapabilitiesTrackerIdentity(t *testing.T) {
	t.Parallel()

	tracker := NewNodeCapabilitiesTracker()
	identity := tracker.NodeIdentity()
	step := func(name string, another bool, frames ...radio.DecodedFrame) {
		t.Helper()
		// Nothing but the identity changes, and that is announced too.
		select {
		case <-tracker.changes:
		default:
		}
		feed(tracker, frames...)
		got := tracker.NodeIdentity()
		if (got != identity) != another {
			t.Fatalf("%s: identity %d after %d", name, got, identity)
		}
		if another && len(tracker.changes) != 1 {
			t.Fatalf("%s: not announced", name)
		}
		identity = got
	}
	renumbered := func(from, to uint32, id string) radio.DecodedFrame {
		frame := myInfo(to, id)
		frame.LocalNode = &busmsg.LocalNodeInfo{NodeNum: to, PreviousNum: from}

		return frame
	}

	step("first node", false, myInfo(testLocalNum, "a"))
	step("reconnect", false, myInfo(testLocalNum, "a"))
	step("new number, same device", false, myInfo(testLocalNum+1, "a"))
	step("another device with that number", true, myInfo(testLocalNum+1, "b"))
	step("another node without a device id", true, myInfo(testLocalNum+2, ""))
	step("its reconnect", false, myInfo(testLocalNum+2, ""))
	step("it changes its number while connected", false, renumbered(testLocalNum+2, testLocalNum+3, ""))
	step("another number without a device id", true, myInfo(testLocalNum+4, ""))
}
