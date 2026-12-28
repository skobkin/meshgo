package app

import (
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

func TestChannelSync_HistoryFollowsAChangeMadeInTheApp(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("A", "B")
	node.AfterDownload(radiotest.Text(1, 101, "old"))
	service := f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "A:", "channel:1": "B:old"})

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	settings := NewNodeSettingsService(f.bus, service, f.rt.CurrentConnStatus, logger)
	target := NodeSettingsTarget{NodeID: fmt.Sprintf("!%08x", radiotest.NodeNum), IsLocal: true}
	list, err := settings.LoadChannelSettings(f.ctx, target)
	if err != nil {
		t.Fatalf("load channels: %v", err)
	}
	list.Channels[0], list.Channels[1] = list.Channels[1], list.Channels[0]
	if err := settings.SaveChannelSettings(f.ctx, target, list); err != nil {
		t.Fatalf("save channels: %v", err)
	}

	f.expectHistory(map[string]string{"channel:0": "B:old", "channel:1": "A:"})
	if requests := node.Requests(); len(requests) != 2 || requests[1] == 69420 {
		t.Fatalf("want a full request after the save, got %v", requests)
	}
}

// Firmware 2.8 sends a lone MyInfo when its number changes during a save, which
// makes the codec forget which channels are unnamed.
func TestChannelSync_ChannelsStayUsableAfterANumberChange(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("") // named after the modem preset
	service := f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "LongFast:"})

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	settings := NewNodeSettingsService(f.bus, service, f.rt.CurrentConnStatus, logger)
	target := NodeSettingsTarget{NodeID: fmt.Sprintf("!%08x", radiotest.NodeNum), IsLocal: true}
	node.Renumber(7)
	lora := NodeLoRaSettings{UsePreset: true, ModemPreset: int32(generated.Config_LoRaConfig_MEDIUM_FAST)}
	if err := settings.SaveLoRaSettings(f.ctx, target, lora); err != nil {
		t.Fatalf("save LoRa settings: %v", err)
	}

	if got := service.LocalNodeID(); got != "!00000007" {
		t.Fatalf("local node: %s", got)
	}
	// Only a download which followed the save can have brought the new name. The
	// old name's history is retired, as after any preset change.
	f.eventually("the channel is named after the new preset", func() (bool, string) {
		history := f.storeHistory()

		return history["channel:0"] == "MediumFast:", fmt.Sprint(history)
	})
	f.eventually("a channel message can be sent", func() (bool, string) {
		status := service.DownloadStatus()
		err := send(service, "channel:0", f.rt.Domain.ChatStore.Revision())

		return status.ChannelsReady && err == nil, fmt.Sprintf("status %+v, send: %v", status, err)
	})
}

// Another client can change the number too.
func TestChannelSync_ChannelsReturnAfterANumberChangeByAnotherClient(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("")
	service := f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "LongFast:"})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	NewNodeSettingsService(f.bus, service, f.rt.CurrentConnStatus, logger).Start(f.ctx)

	node.Renumber(7)
	if _, err := service.SendAdmin(radiotest.NodeNum, 0, false, &generated.AdminMessage{
		PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: loraConfigOf(&generated.Config_LoRaConfig{
			UsePreset: true, ModemPreset: generated.Config_LoRaConfig_MEDIUM_FAST,
		})},
	}, ""); err != nil {
		t.Fatalf("send: %v", err)
	}

	f.eventually("the channel is named after the new preset", func() (bool, string) {
		history := f.storeHistory()

		return history["channel:0"] == "MediumFast:", fmt.Sprint(history)
	})
}

// The download after a reboot brings the new number, so one is enough.
func TestChannelSync_OneDownloadForANewNumberAfterAReboot(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("A")
	service := f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "A:"})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	NewNodeSettingsService(f.bus, service, f.rt.CurrentConnStatus, logger).Start(f.ctx)

	node.RebootAs(7)
	f.eventually("the node is asked again", func() (bool, string) {
		return len(node.Requests()) >= 2, fmt.Sprint(node.Requests())
	})
	f.eventually("the number is known", func() (bool, string) {
		return service.LocalNodeID() == "!00000007", service.LocalNodeID()
	})
	time.Sleep(50 * time.Millisecond)

	if got := node.Requests(); len(got) != 2 {
		t.Fatalf("downloads %v", got)
	}
}
