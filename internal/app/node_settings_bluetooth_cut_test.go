package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// newConnectedSettingsNode is a node behind the given transport, with MQTT and
// Serial settings. An empty version is one which the node hasn't told.
func newConnectedSettingsNode(t *testing.T, transport, version string) (*NodeSettingsService, *settingsNode) {
	t.Helper()
	service, node := newSettingsNode(t)
	service.connStatus = func() (busmsg.ConnectionStatus, bool) {
		return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected, TransportName: transport}, true
	}
	if version != "" {
		tracker := NewNodeCapabilitiesTracker()
		feed(tracker, localNodeFrame(1, 1), metadataFrame(version))
		service.TrackCapabilities(tracker)
	}
	node.modules[generated.AdminMessage_MQTT_CONFIG] = &generated.ModuleConfig{
		PayloadVariant: &generated.ModuleConfig_Mqtt{Mqtt: &generated.ModuleConfig_MQTTConfig{Address: "old"}},
	}
	node.modules[generated.AdminMessage_SERIAL_CONFIG] = &generated.ModuleConfig{
		PayloadVariant: &generated.ModuleConfig_Serial{Serial: &generated.ModuleConfig_SerialConfig{Timeout: 1}},
	}

	return service, node
}

// writtenKinds names the messages which change something.
func writtenKinds(node *settingsNode) string {
	var out []string
	for _, sent := range node.written() {
		name := fmt.Sprintf("%T", sent.message.GetPayloadVariant())
		_, kind, _ := strings.Cut(name, "AdminMessage_")
		out = append(out, kind)
	}

	return strings.Join(out, " ")
}

var bluetoothCutSaves = map[string]func(context.Context, *NodeSettingsService) error{
	"mqtt": func(ctx context.Context, s *NodeSettingsService) error {
		return s.SaveMQTTSettings(ctx, mustLocalNodeTarget(), NodeMQTTSettings{Address: "new"})
	},
	"serial": func(ctx context.Context, s *NodeSettingsService) error {
		return s.SaveSerialSettings(ctx, mustLocalNodeTarget(), NodeSerialSettings{Timeout: 2})
	},
}

func TestSaveOfSettingsWhichCutBluetooth(t *testing.T) {
	const session, alone = "BeginEditSettings SetModuleConfig CommitEditSettings", "SetModuleConfig"
	for _, tc := range []struct {
		transport, firmware, want string
	}{
		// Older firmware switches Bluetooth off only without a session.
		{"bluetooth", "2.7.3", session},
		{"bluetooth", "2.7.4", alone},
		{"bluetooth", "2.7.26", alone},
		{"bluetooth", "2.8.0", alone},
		{"bluetooth", "2.8.1", session},
		{"bluetooth", "", alone},
		{"ip", "2.7.26", session},
		{"serial", "", session},
	} {
		for name, save := range bluetoothCutSaves {
			t.Run(name+" "+tc.transport+" "+tc.firmware, func(t *testing.T) {
				service, node := newConnectedSettingsNode(t, tc.transport, tc.firmware)
				if err := save(t.Context(), service); err != nil {
					t.Fatalf("save: %v", err)
				}
				if got := writtenKinds(node); got != tc.want {
					t.Fatalf("written %q, want %q", got, tc.want)
				}
			})
		}
	}
}

func TestUnconfirmedSaveOfSettingsWhichCutBluetooth(t *testing.T) {
	isWrite := func(message *generated.AdminMessage) bool { return message.GetSetModuleConfig() != nil }
	isRead := func(message *generated.AdminMessage) bool {
		return message.GetPayloadVariant() != nil && !isWrite(message)
	}
	failWrite := func(err error) func(*testing.T, *settingsNode) {
		return func(_ *testing.T, node *settingsNode) {
			node.sendErr = func(message *generated.AdminMessage) error {
				if isWrite(message) {
					return fmt.Errorf("send admin frame: %w", err)
				}

				return nil
			}
		}
	}
	afterWrite := func(then func(*settingsNode, sentAdmin)) func(*testing.T, *settingsNode) {
		return func(_ *testing.T, node *settingsNode) {
			node.hook = func(sent sentAdmin) bool {
				if !isWrite(sent.message) {
					return false
				}
				then(node, sent)

				return true
			}
		}
	}
	for _, tc := range []struct {
		name        string
		prepare     func(*testing.T, *settingsNode)
		unconfirmed bool
	}{
		{"the write fails", failWrite(radio.ErrWriteFailed), true},
		{"the connection ends under the write", failWrite(radio.ErrWriteInterrupted), true},
		{"the connection is lost after the write", afterWrite(func(node *settingsNode, _ sentAdmin) {
			node.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
		}), true},
		{"no answer in time", afterWrite(func(*settingsNode, sentAdmin) {}), true},
		{"refused by the node", afterWrite(func(node *settingsNode, sent sentAdmin) {
			node.status(sent.id, domain.MessageStatusFailed)
		}), false},
		{"not connected", failWrite(radio.ErrNotConnected), false},
		{"another node", failWrite(radio.ErrNodeChanged), false},
		{"unknown node", failWrite(radio.ErrNodeUnknown), false},
		{"no turn to write", failWrite(context.DeadlineExceeded), false},
		{"the read fails", func(_ *testing.T, node *settingsNode) {
			node.sendErr = func(message *generated.AdminMessage) error {
				if isRead(message) {
					return radio.ErrWriteFailed
				}

				return nil
			}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newConnectedSettingsNode(t, "bluetooth", "2.7.26")
			tc.prepare(t, node)
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()

			err := bluetoothCutSaves["mqtt"](ctx, service)
			if err == nil || errors.Is(err, ErrSaveUnconfirmed) != tc.unconfirmed {
				t.Fatalf("error %v, want unconfirmed %t", err, tc.unconfirmed)
			}
		})
	}
}

func TestImportLeavesOutSettingsWhichCutBluetooth(t *testing.T) {
	profile := func(address string, timeout uint32) *generated.DeviceProfile {
		return &generated.DeviceProfile{ModuleConfig: &generated.LocalModuleConfig{
			Mqtt:   &generated.ModuleConfig_MQTTConfig{Address: address},
			Serial: &generated.ModuleConfig_SerialConfig{Timeout: timeout},
		}}
	}
	for _, tc := range []struct {
		name    string
		profile *generated.DeviceProfile
		want    []NodeProfileSection
	}{
		{"equal", profile("old", 1), nil},
		{"different", profile("new", 2), []NodeProfileSection{NodeProfileSectionMQTT, NodeProfileSectionSerial}},
		{"one differs", profile("old", 2), []NodeProfileSection{NodeProfileSectionSerial}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newConnectedSettingsNode(t, "bluetooth", "2.7.26")
			var got []NodeProfileSection
			for _, skip := range importProfile(t, service, tc.profile) {
				got = append(got, skip.Section)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("left out %v, want %v", got, tc.want)
			}
			if kinds := writtenKinds(node); kinds != "BeginEditSettings CommitEditSettings" {
				t.Fatalf("written %q", kinds)
			}
		})
	}
	for _, tc := range []struct{ name, transport, firmware string }{
		{"another transport", "ip", "2.7.26"},
		{"firmware which keeps the session", "bluetooth", "2.7.3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newConnectedSettingsNode(t, tc.transport, tc.firmware)
			if skipped := importProfile(t, service, profile("new", 2)); len(skipped) != 0 {
				t.Fatalf("left out %v", skipped)
			}
			if kinds := writtenKinds(node); kinds != "BeginEditSettings SetModuleConfig SetModuleConfig CommitEditSettings" {
				t.Fatalf("written %q", kinds)
			}
		})
	}
}

// Both reads of the comparison share one limit.
func TestImportDoesNotWaitLongToCompareWhatItLeavesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service, node := newConnectedSettingsNode(t, "bluetooth", "2.7.26")
		// The service's listener has to leave the bus before that is closed.
		t.Cleanup(synctest.Wait)
		node.hook = func(sent sentAdmin) bool {
			_, read := sent.message.GetPayloadVariant().(*generated.AdminMessage_GetModuleConfigRequest)

			return read
		}
		started := time.Now()

		skipped := importProfile(t, service, &generated.DeviceProfile{ModuleConfig: &generated.LocalModuleConfig{
			Mqtt:   &generated.ModuleConfig_MQTTConfig{},
			Serial: &generated.ModuleConfig_SerialConfig{},
		}})

		if waited := time.Since(started); waited != NodeProfileImportCompareTimeout || len(skipped) != 2 {
			t.Fatalf("waited %v, left out %v", waited, skipped)
		}
	})
}

// The number changes while the write is unanswered, and the copy for the new
// number is refused.
func TestRefusedCopyOfASaveWhichCutsBluetoothIsUnconfirmed(t *testing.T) {
	for _, refusal := range []error{radio.ErrNotConnected, radio.ErrNodeChanged, radio.ErrNodeUnknown} {
		t.Run(refusal.Error(), func(t *testing.T) {
			service, node := newConnectedSettingsNode(t, "bluetooth", "2.7.26")
			writes := 0
			node.sendErr = func(message *generated.AdminMessage) error {
				if message.GetSetModuleConfig() == nil {
					return nil
				}
				if writes++; writes > 1 {
					return refusal
				}

				return nil
			}
			node.hook = func(sent sentAdmin) bool {
				if sent.message.GetSetModuleConfig() == nil {
					return false
				}
				node.renumber()

				return true
			}

			err := bluetoothCutSaves["mqtt"](t.Context(), service)
			if writes != 2 || !errors.Is(err, ErrSaveUnconfirmed) || !errors.Is(err, refusal) {
				t.Fatalf("%d writes, error %v", writes, err)
			}
		})
	}
}
