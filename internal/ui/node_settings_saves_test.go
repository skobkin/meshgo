package ui

import (
	"io"
	"log/slog"
	"strconv"
	"testing"

	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// warningNode acknowledges every write and warns about set_owner.
type warningNode struct {
	bus    bus.MessageBus
	lastID uint32
}

func (n *warningNode) SendAdmin(_, _ uint32, _ bool, payload *generated.AdminMessage, _ string) (string, error) {
	n.lastID++
	id := strconv.FormatUint(uint64(n.lastID), 10)
	if _, read := payload.GetPayloadVariant().(*generated.AdminMessage_GetOwnerRequest); read {
		n.bus.Publish(bus.TopicAdminMessage, busmsg.AdminMessageEvent{
			ReplyID: n.lastID,
			Message: &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetOwnerResponse{
				GetOwnerResponse: &generated.User{},
			}},
		})

		return id, nil
	}
	if payload.GetSetOwner() != nil {
		n.bus.Publish(bus.TopicClientNotification, busmsg.ClientNotification{
			Level: generated.LogRecord_WARNING, Message: "Name was shortened",
		})
	}
	n.bus.Publish(bus.TopicMessageStatus, domain.MessageStatusUpdate{DeviceMessageID: id, Status: domain.MessageStatusAcked})

	return id, nil
}

func TestNodeSettingsPageStatusShowsTheNodesWarning(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	dep := newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{})
	dep.Data.Bus = messageBus
	dep.Actions.NodeSettings = app.NewNodeSettingsService(messageBus, &warningNode{bus: messageBus}, dep.Data.CurrentConnStatus,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	page, open := newNodeUserSettingsPage(dep, nil)
	_ = fynetest.NewTempWindow(t, page)
	open()
	ui.waitFor(t, func() bool { return hasLabelText(page, "Reloaded user settings from device.") })

	mustFindFormEntry(t, page, "Long Name").SetText("Bravo")
	fynetest.Tap(mustFindButtonByText(t, page, "Save"))

	ui.waitFor(t, func() bool {
		return hasLabelText(page, "Saved user settings. Node warning: Name was shortened")
	})
}
