package ui

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// channelSlotsNode is a node of which the channel page sees the real settings
// service, as only that knows the slots of the channels.
type channelSlotsNode struct {
	*nodeSettingsActionSpy
	service  *app.NodeSettingsService
	messages bus.MessageBus

	mu       sync.Mutex
	channels [app.NodeChannelMaxSlots]*generated.Channel
	lastID   uint32
	// loseCommit has the next commit fail after everything was written, and
	// onLostCommit runs before that is reported.
	loseCommit   bool
	onLostCommit func()
	// cutCommit has the next commit take the link with it.
	cutCommit bool
	// holdSave, if set, holds a save until it is closed.
	holdSave chan struct{}
	// saveErr, if set, fails a save before anything is read or written.
	saveErr error
	// blankDefault stores the name "Default" as an empty one, as firmware does.
	blankDefault bool
	// dropKeys stores no keys, as the firmware of a licensed node does.
	dropKeys bool
	// saved holds the names of each list which was saved.
	saved []string
}

func newChannelSlotsNode(t *testing.T, f *capabilitiesFixture, layout map[int]string) *channelSlotsNode {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	messages := bus.New(logger)
	t.Cleanup(messages.Close)
	n := &channelSlotsNode{nodeSettingsActionSpy: f.spy, messages: messages}
	for index := range n.channels {
		n.channels[index] = &generated.Channel{Index: int32(index)} //nolint:gosec // a slot number
		if name, ok := layout[index]; ok {
			n.channels[index].Role = generated.Channel_SECONDARY
			if index == 0 {
				n.channels[index].Role = generated.Channel_PRIMARY
			}
			n.channels[index].Settings = &generated.ChannelSettings{Name: name, Psk: []byte{1}}
		}
	}
	n.service = app.NewNodeSettingsService(messages, n, func() (busmsg.ConnectionStatus, bool) {
		return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
	}, logger)
	f.dep.Actions.NodeSettings = n

	return n
}

func (n *channelSlotsNode) SendAdmin(to, _ uint32, _ bool, payload *generated.AdminMessage, _ string) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lastID++
	id := strconv.FormatUint(uint64(n.lastID), 10)
	status := domain.MessageStatusAcked
	switch message := payload.GetPayloadVariant().(type) {
	case *generated.AdminMessage_GetChannelRequest:
		n.messages.Publish(bus.TopicAdminMessage, busmsg.AdminMessageEvent{
			From: to, ReplyID: n.lastID,
			Message: &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_GetChannelResponse{
				GetChannelResponse: proto.CloneOf(n.channels[message.GetChannelRequest-1]),
			}},
		})

		return id, nil
	case *generated.AdminMessage_SetChannel:
		stored := proto.CloneOf(message.SetChannel)
		if n.blankDefault && stored.GetSettings().GetName() == "Default" {
			stored.Settings.Name = ""
		}
		if n.dropKeys && stored.GetSettings() != nil {
			stored.Settings.Psk = nil
		}
		n.channels[stored.GetIndex()] = stored
	case *generated.AdminMessage_CommitEditSettings:
		if n.cutCommit {
			n.cutCommit = false
			n.messages.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
			if n.onLostCommit != nil {
				n.onLostCommit()
			}

			return id, nil
		}
		if n.loseCommit {
			n.loseCommit, status = false, domain.MessageStatusFailed
			if n.onLostCommit != nil {
				n.onLostCommit()
			}
		}
	}
	n.messages.Publish(bus.TopicMessageStatus, domain.MessageStatusUpdate{DeviceMessageID: id, Status: status})

	return id, nil
}

func (n *channelSlotsNode) LoadChannelSettings(ctx context.Context, target app.NodeSettingsTarget) (app.NodeChannelSettingsList, error) {
	n.loadChannelsCalls.Add(1)
	if err := n.holdLoad(); err != nil {
		return app.NodeChannelSettingsList{}, err
	}

	return n.service.LoadChannelSettings(ctx, target)
}

func (n *channelSlotsNode) SaveChannelSettings(ctx context.Context, target app.NodeSettingsTarget, list app.NodeChannelSettingsList) error {
	if n.holdSave != nil {
		<-n.holdSave
	}
	err := n.saveErr
	if err == nil {
		err = n.service.SaveChannelSettings(ctx, target, list)
	}
	names := make([]string, 0, len(list.Channels))
	for _, channel := range list.Channels {
		names = append(names, channel.Name)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.saved = append(n.saved, strings.Join(names, " "))

	return err
}

// setChannel changes a channel as another client would.
func (n *channelSlotsNode) setChannel(index int, name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.channels[index] = &generated.Channel{
		Index: int32(index), //nolint:gosec // a slot number
		Role:  generated.Channel_SECONDARY, Settings: &generated.ChannelSettings{Name: name, Psk: []byte{1}},
	}
}

// removeChannel disables a channel as another client would.
func (n *channelSlotsNode) removeChannel(index int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.channels[index] = &generated.Channel{Index: int32(index)} //nolint:gosec // a slot number
}

// layout writes the channels of the node as "A0 C2".
func (n *channelSlotsNode) layout() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, channel := range n.channels {
		if channel.GetRole() != generated.Channel_DISABLED {
			out = append(out, channel.GetSettings().GetName()+strconv.Itoa(int(channel.GetIndex())))
		}
	}

	return strings.Join(out, " ")
}

func (n *channelSlotsNode) lists() []string {
	n.mu.Lock()
	defer n.mu.Unlock()

	return slices.Clone(n.saved)
}

type channelSlotsPage struct {
	t    *testing.T
	f    *capabilitiesFixture
	node *channelSlotsNode
	page fyne.CanvasObject
	// window shows the page and its dialogs.
	window fyne.Window
	// open is what the node tab calls when the page is shown.
	open func()
	// setReady tells the page about the download of the node.
	setReady     func(bool)
	identity     atomic.Uint64
	offline      atomic.Bool
	errorDialogs int
}

func openChannelSlotsPage(t *testing.T, layout map[int]string) *channelSlotsPage {
	t.Helper()
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	p := &channelSlotsPage{t: t, f: f}
	f.dep.UIHooks.CurrentWindow = func() fyne.Window { return p.window }
	f.dep.UIHooks.ShowErrorDialog = func(error, fyne.Window) { p.errorDialogs++ }
	f.dep.Data.CurrentNodeIdentity = p.identity.Load
	connected := f.dep.Data.CurrentConnStatus
	f.dep.Data.CurrentConnStatus = func() (busmsg.ConnectionStatus, bool) {
		if p.offline.Load() {
			return busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting}, true
		}

		return connected()
	}
	p.setReady = f.downloads()
	p.setReady(true)
	p.node = newChannelSlotsNode(t, f, layout)
	page, open := newNodeChannelsSettingsPage(f.dep, &nodeSettingsSaveGate{})
	p.page = page
	p.window = fynetest.NewTempWindow(t, page)
	p.window.Resize(fyne.NewSize(900, 900))
	p.open = open
	open()
	f.ui.waitFor(t, func() bool { return showsText(page, "Reloaded channel settings from device.") })

	return p
}

func (p *channelSlotsPage) dialogButton(text string) *widget.Button {
	p.t.Helper()

	return mustFindLaidOutButton(p.t, p.window.Canvas().Overlays().Top(), text)
}

func (p *channelSlotsPage) add(name string) {
	p.t.Helper()
	fynetest.Tap(mustFindButtonByText(p.t, p.page, "Add channel"))
	p.nameEntry().SetText(name)
	fynetest.Tap(p.dialogButton("Save"))
}

// nameEntry is the name field of the open channel dialog.
func (p *channelSlotsPage) nameEntry() *widget.Entry {
	p.t.Helper()
	var entry *widget.Entry
	walkRenderedObjects(p.window.Canvas().Overlays().Top(), func(object fyne.CanvasObject) {
		if form, ok := object.(*widget.Form); ok {
			entry = mustFindFormEntry(p.t, form, "Name")
		}
	})

	return entry
}

// rowButton returns the button with the icon in the given row.
func (p *channelSlotsPage) rowButton(icon fyne.Resource, row int) *widget.Button {
	p.t.Helper()
	var buttons []*widget.Button
	walkCanvasObjects(p.page, func(object fyne.CanvasObject) bool {
		if button, ok := object.(*widget.Button); ok && button.Text == "" && button.Icon != nil && button.Icon.Name() == icon.Name() {
			buttons = append(buttons, button)
		}

		return false
	})

	return buttons[row]
}

// save taps Save and waits for the status which the save ends with.
func (p *channelSlotsPage) save(status string) {
	p.t.Helper()
	saves := len(p.node.lists())
	fynetest.Tap(mustFindButtonByText(p.t, p.page, "Save"))
	p.f.ui.waitFor(p.t, func() bool {
		return len(p.node.lists()) > saves && showsText(p.page, status) &&
			!mustFindButtonByText(p.t, p.page, "Reload").Disabled()
	})
}

func TestNodeChannelsPageGoesOnWithThePlacedList(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A", 2: "C", 3: "E", 4: "F", 5: "G", 6: "H", 7: "I"})

	p.add("D")
	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "A0 D1 C2 E3 F4 G5 H6 I7"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}

	fynetest.Tap(p.rowButton(theme.DeleteIcon(), 7))
	p.save("Saved channel settings.")
	if got, want := p.node.lists()[1], "A D C E F G H"; got != want {
		t.Fatalf("saved %q, want %q", got, want)
	}
	if got, want := p.node.layout(), "A0 D1 C2 E3 F4 G5 H6"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

// Everything is written, but the save fails, so the draft is kept over the load.
func TestNodeChannelsPageTakesTheSlotsOfADraftWhichTheNodeHas(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A", 2: "C"})
	p.add("D")
	fynetest.Tap(p.rowButton(theme.MoveUpIcon(), 2))
	p.node.loseCommit = true
	p.save("Save failed: commit edit settings: device reported settings failure")
	// The load which follows finds that the node has the draft. Cancel, unlike
	// Save, is enabled until then.
	p.f.ui.waitFor(t, func() bool { return mustFindButtonByText(t, p.page, "Cancel").Disabled() })
	if got, want := p.node.layout(), "A0 D1 C2"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}

	fynetest.Tap(p.rowButton(theme.MoveDownIcon(), 1))
	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "A0 C1 D2"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

func TestNodeChannelsPageDropsAnEditOfAReplacedList(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A", 1: "B"})
	fynetest.Tap(p.rowButton(theme.DocumentCreateIcon(), 1))
	p.nameEntry().SetText("X")

	// Another client has removed a channel in between.
	p.node.mu.Lock()
	p.node.channels[0].Settings.Name = "Z"
	p.node.mu.Unlock()
	fynetest.Tap(mustFindButtonByText(t, p.page, "Reload"))
	p.f.ui.waitFor(t, func() bool {
		return showsText(p.page, "Reloaded channel settings from device.") && p.node.loadChannelsCalls.Load() == 2
	})
	p.f.ui.waitFor(t, func() bool { return !mustFindButtonByText(t, p.page, "Reload").Disabled() })
	fynetest.Tap(p.dialogButton("Save"))

	if !showsText(p.page, "The channel list was reloaded, so the edit was dropped. Edit the channel again.") {
		t.Fatal("the dropped edit isn't mentioned")
	}
	if !mustFindButtonByText(t, p.page, "Save").Disabled() {
		t.Fatal("the edit was applied")
	}
}
