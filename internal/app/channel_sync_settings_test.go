package app

import (
	"fmt"
	"io"
	"log/slog"
	"testing"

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
