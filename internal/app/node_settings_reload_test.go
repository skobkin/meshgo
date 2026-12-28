package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// reloadingSender acknowledges every write of a node with one channel, and
// counts the requests for a full config.
type reloadingSender struct {
	bus      bus.MessageBus
	packetID uint32
	// fail returns an error for a write; nil accepts all of them.
	fail        func(*generated.AdminMessage) error
	setChannels int
	reloads     int
	// writesAtReload is the number of set_channel sent before the last reload.
	writesAtReload int
}

func (s *reloadingSender) RequestFullConfig() {
	s.reloads++
	s.writesAtReload = s.setChannels
}

func (s *reloadingSender) SendAdmin(to, _ uint32, _ bool, payload *generated.AdminMessage, _ string) (string, error) {
	s.packetID++
	if payload.GetSetChannel() != nil {
		s.setChannels++
	}
	if s.fail != nil {
		if err := s.fail(payload); err != nil {
			return "", err
		}
	}
	if _, ok := payload.GetPayloadVariant().(*generated.AdminMessage_GetConfigRequest); ok {
		publishAdminReply(s.bus, to, s.packetID, &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetConfigResponse{
			GetConfigResponse: emptySectionReply(payload).GetGetConfigResponse(),
		}})
	} else if index := payload.GetGetChannelRequest(); index != 0 {
		channel := &generated.Channel{Index: int32(index) - 1, Settings: &generated.ChannelSettings{}} //nolint:gosec // a slot number
		if index == 1 {
			channel.Role = generated.Channel_PRIMARY
			channel.Settings.Name = "A"
		}
		publishAdminReply(s.bus, to, s.packetID, &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_GetChannelResponse{GetChannelResponse: channel},
		})
	} else {
		publishSentStatus(s.bus, s.packetID)
	}

	return stringFromUint32(s.packetID), nil
}

func newReloadingService(t *testing.T) (*NodeSettingsService, *reloadingSender) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	messageBus := bus.New(logger)
	t.Cleanup(messageBus.Close)
	sender := &reloadingSender{bus: messageBus}
	service := NewNodeSettingsService(messageBus, sender, func() (busmsg.ConnectionStatus, bool) {
		return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
	}, logger)

	return service, sender
}

func failOn(match func(*generated.AdminMessage) bool, err error) func(*generated.AdminMessage) error {
	return func(message *generated.AdminMessage) error {
		if match(message) {
			return err
		}

		return nil
	}
}

func TestSaveChannelSettingsAsksForTheConfigAgain(t *testing.T) {
	refused := errors.New("refused")
	changed := []NodeChannelSettings{{Name: "B"}, {Name: "C"}}
	tests := []struct {
		name        string
		channels    []NodeChannelSettings
		fail        func(*generated.AdminMessage) error
		wantErr     error
		wantReloads int
		wantWrites  int
	}{
		{name: "saved", channels: changed, wantReloads: 1, wantWrites: 2},
		{
			name:     "second channel fails",
			channels: changed,
			fail:     failOn(func(m *generated.AdminMessage) bool { return m.GetSetChannel().GetIndex() == 1 }, refused),
			wantErr:  refused, wantReloads: 1, wantWrites: 2,
		},
		{
			name:     "commit is canceled",
			channels: changed,
			fail:     failOn((*generated.AdminMessage).GetCommitEditSettings, context.Canceled),
			wantErr:  context.Canceled, wantReloads: 1, wantWrites: 2,
		},
		{
			name:     "begin fails",
			channels: changed,
			fail:     failOn((*generated.AdminMessage).GetBeginEditSettings, refused),
			wantErr:  refused,
		},
		{name: "no changes", channels: []NodeChannelSettings{{Name: "A"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, sender := newReloadingService(t)
			sender.fail = tc.fail

			err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), NodeChannelSettingsList{Channels: tc.channels})

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got error %v, want %v", err, tc.wantErr)
			}
			if sender.reloads != tc.wantReloads || sender.writesAtReload != tc.wantWrites {
				t.Fatalf("reloads %d after %d writes", sender.reloads, sender.writesAtReload)
			}
		})
	}
}

func TestImportProfileAsksForTheConfigAgain(t *testing.T) {
	channelURL, err := BuildChannelShareURL([]NodeChannelSettings{{Name: "B"}}, NodeLoRaSettings{}, false)
	if err != nil {
		t.Fatalf("build channel URL: %v", err)
	}
	refused := errors.New("refused")
	tests := []struct {
		name        string
		profile     *generated.DeviceProfile
		options     NodeProfileImportOptions
		fail        func(*generated.AdminMessage) error
		wantErr     error
		wantReloads int
	}{
		{name: "channels", profile: &generated.DeviceProfile{ChannelUrl: &channelURL}, wantReloads: 1},
		{
			name:    "a channel fails",
			profile: &generated.DeviceProfile{ChannelUrl: &channelURL},
			fail:    failOn(func(m *generated.AdminMessage) bool { return m.GetSetChannel().GetIndex() == 3 }, refused),
			wantErr: refused, wantReloads: 1,
		},
		{
			name:    "LoRa config before the channels fails",
			profile: &generated.DeviceProfile{ChannelUrl: &channelURL},
			fail:    failOn(func(m *generated.AdminMessage) bool { return m.GetSetConfig().GetLora() != nil }, refused),
			wantErr: refused, wantReloads: 1,
		},
		{
			// The preset names the unnamed channels.
			name: "only a LoRa config",
			profile: &generated.DeviceProfile{Config: &generated.LocalConfig{
				Lora: &generated.Config_LoRaConfig{UsePreset: true},
			}},
			wantReloads: 1,
		},
		{name: "neither", profile: &generated.DeviceProfile{Ringtone: strPtr("beep")}},
		{
			name:    "kept channels",
			profile: &generated.DeviceProfile{ChannelUrl: &channelURL},
			options: NodeProfileImportOptions{KeepExistingChannels: true},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, sender := newReloadingService(t)
			sender.fail = tc.fail

			err := service.ImportProfile(t.Context(), mustLocalNodeTarget(), tc.profile, tc.options)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got error %v, want %v", err, tc.wantErr)
			}
			if sender.reloads != tc.wantReloads || tc.wantReloads > 0 && sender.writesAtReload != sender.setChannels {
				t.Fatalf("reloads %d after %d of %d writes", sender.reloads, sender.writesAtReload, sender.setChannels)
			}
		})
	}
}

func TestSaveLoRaSettingsAsksForTheConfigAgain(t *testing.T) {
	refused := errors.New("refused")
	tests := []struct {
		name        string
		fail        func(*generated.AdminMessage) error
		wantErr     error
		wantReloads int
	}{
		{name: "saved", wantReloads: 1},
		{
			name:    "commit fails",
			fail:    failOn((*generated.AdminMessage).GetCommitEditSettings, refused),
			wantErr: refused, wantReloads: 1,
		},
		{
			name:    "begin fails",
			fail:    failOn((*generated.AdminMessage).GetBeginEditSettings, refused),
			wantErr: refused,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, sender := newReloadingService(t)
			sender.fail = tc.fail

			err := service.SaveLoRaSettings(t.Context(), mustLocalNodeTarget(), NodeLoRaSettings{UsePreset: true})

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got error %v, want %v", err, tc.wantErr)
			}
			if sender.reloads != tc.wantReloads {
				t.Fatalf("reloads %d", sender.reloads)
			}
		})
	}
}
