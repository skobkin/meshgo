package ui

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/landiscovery"
)

var (
	firstLANNode  = landiscovery.Node{ID: "!00000001", ShortName: "AAA", Address: netip.MustParseAddr("192.168.1.10"), Port: 4403}
	secondLANNode = landiscovery.Node{ID: "!00000002", ShortName: "BBB", Address: netip.MustParseAddr("192.168.1.11"), Port: 4403}
	otherPortNode = landiscovery.Node{ID: "!00000003", ShortName: "CCC", Address: netip.MustParseAddr("192.168.1.12"), Port: 4404}
)

// fakeLANScan plays the search and the UI thread of the dialog.
type fakeLANScan struct {
	ui      chan func()
	onNode  func(landiscovery.Node)
	ctx     context.Context
	result  chan error
	started chan struct{}
}

func newFakeLANScan() *fakeLANScan {
	return &fakeLANScan{ui: make(chan func(), 100), result: make(chan error, 1), started: make(chan struct{}, 10)}
}

func (s *fakeLANScan) scan(ctx context.Context, onNode func(landiscovery.Node)) error {
	s.ctx, s.onNode = ctx, onNode
	s.started <- struct{}{}
	select {
	case err := <-s.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *fakeLANScan) show(t *testing.T, window fyne.Window, onChoose func(landiscovery.Node)) *lanNodeDialog {
	t.Helper()
	d := showLANNodeDialog(window, s.scan, func(fn func()) { go fn() }, func(fn func()) { s.ui <- fn }, onChoose)
	t.Cleanup(d.close)
	<-s.started

	return d
}

// end finishes the scan and lets the dialog show that.
func (s *fakeLANScan) end(t *testing.T, d *lanNodeDialog, err error) {
	t.Helper()
	s.result <- err
	timeout := time.After(5 * time.Second)
	for !d.scanAgain.Visible() {
		select {
		case fn := <-s.ui:
			fn()
		case <-timeout:
			t.Fatal("the dialog didn't notice the end of the scan")
		}
	}
}

func TestLANNodeDialogChoosesNode(t *testing.T) {
	skipGUIUnderRace(t)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	scan := newFakeLANScan()
	var chosen []landiscovery.Node
	d := scan.show(t, window, func(node landiscovery.Node) { chosen = append(chosen, node) })
	if d.status.Text != bluetoothNodeScanningStatus || d.scanAgain.Visible() {
		t.Fatalf("unexpected state while scanning: %q", d.status.Text)
	}

	scan.onNode(secondLANNode)
	d.refresh()
	if len(d.visible) != 1 || !d.choose.Disabled() {
		t.Fatalf("want one node and no selection, got %+v", d.visible)
	}

	// The selection stays with the node when another one appears above it.
	d.list.Select(0)
	scan.onNode(firstLANNode)
	d.refresh()
	if len(d.visible) != 2 || d.visible[0] != firstLANNode {
		t.Fatalf("unexpected order: %+v", d.visible)
	}
	if node, ok := d.selectedNode(); !ok || node != secondLANNode || d.choose.Disabled() {
		t.Fatalf("the selection was lost: %+v", node)
	}

	fynetest.Tap(d.choose)
	if len(chosen) != 1 || chosen[0] != secondLANNode {
		t.Fatalf("unexpected choice: %+v", chosen)
	}
	<-scan.ctx.Done()
	if window.Canvas().Overlays().Top() != nil {
		t.Fatal("the dialog is still open")
	}
}

// The records of a node may come one by one.
func TestLANNodeDialogKeepsSelectionWhenDetailsArrive(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeLANScan()
	d := scan.show(t, fynetest.NewTempWindow(t, widget.NewLabel("")), nil)
	bare := landiscovery.Node{Address: otherPortNode.Address}
	scan.onNode(bare)
	d.refresh()
	d.list.Select(0)
	if d.choose.Disabled() {
		t.Fatal("a node with an unknown port can't be chosen")
	}

	scan.onNode(otherPortNode)
	d.refresh()
	if node, ok := d.selectedNode(); !ok || node != otherPortNode {
		t.Fatalf("the selection was lost: %+v", d.visible)
	}
	if !d.choose.Disabled() {
		t.Fatal("a node on another port can be chosen")
	}
}

func TestLANNodeDialogScanAgain(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeLANScan()
	d := scan.show(t, fynetest.NewTempWindow(t, widget.NewLabel("")), nil)
	scan.onNode(firstLANNode)
	scan.end(t, d, nil)
	d.list.Select(0)

	// The old rows stay until the new scan has something.
	fynetest.Tap(d.scanAgain)
	<-scan.started
	d.refresh()
	if node, ok := d.selectedNode(); !ok || node != firstLANNode || d.choose.Disabled() {
		t.Fatalf("the old results are gone: %+v", d.visible)
	}
	moved := firstLANNode
	moved.Address = netip.MustParseAddr("192.168.1.50")
	scan.onNode(moved)
	d.refresh()
	if node, ok := d.selectedNode(); !ok || node != moved || len(d.visible) != 1 {
		t.Fatalf("the node didn't move: %+v", d.visible)
	}
	scan.end(t, d, nil)

	fynetest.Tap(d.scanAgain)
	<-scan.started
	scan.end(t, d, nil)
	if len(d.visible) != 0 || d.status.Text != noLANNodesText || !d.choose.Disabled() {
		t.Fatalf("want the empty state, got %q and %+v", d.status.Text, d.visible)
	}
}

// One node may offer two ports, of which only one can be used.
func TestLANNodeDialogKeepsSelectedPort(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeLANScan()
	d := scan.show(t, fynetest.NewTempWindow(t, widget.NewLabel("")), nil)
	other := firstLANNode
	other.Address, other.Port = secondLANNode.Address, 4404
	scan.onNode(other)
	d.refresh()
	d.list.Select(0)
	// The usable one appears above it.
	scan.onNode(firstLANNode)
	d.refresh()
	if len(d.visible) != 2 || d.visible[0] != firstLANNode {
		t.Fatalf("unexpected list: %+v", d.visible)
	}
	if node, ok := d.selectedNode(); !ok || node != other || !d.choose.Disabled() {
		t.Fatalf("the selection moved to %+v", node)
	}
}

func TestLANNodeDialogOtherPort(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeLANScan()
	d := scan.show(t, fynetest.NewTempWindow(t, widget.NewLabel("")), func(landiscovery.Node) {
		t.Error("chosen")
	})
	scan.onNode(otherPortNode)
	d.refresh()
	d.list.Select(0)
	if len(d.visible) != 1 || !d.choose.Disabled() {
		t.Fatalf("want a listed node which can't be chosen, got %+v", d.visible)
	}
	d.choose.OnTapped()
}

func TestLANNodeDialogEndOfScan(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeLANScan()
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	d := scan.show(t, window, nil)
	scan.end(t, d, nil)
	if d.status.Text != noLANNodesText {
		t.Fatalf("unexpected status: %q", d.status.Text)
	}

	for _, failure := range []struct {
		err  error
		text string
	}{
		{fmt.Errorf("search the local network: %w", landiscovery.ErrNoNetwork), "There is no network to search."},
		{fmt.Errorf("search the local network: %w", errors.Join(
			errors.New("eth0: open socket: not permitted"), errors.New("eth1: open socket: not permitted"),
		)), "The search failed, see the log for details."},
	} {
		fynetest.Tap(d.scanAgain)
		<-scan.started
		scan.end(t, d, failure.err)
		if d.status.Text != failure.text {
			t.Fatalf("unexpected status: %q", d.status.Text)
		}
	}

	fynetest.Tap(d.scanAgain)
	<-scan.started
	tapInDialog(t, window, "Cancel")
	<-scan.ctx.Done()
}

func TestUpdateLANNodeRow(t *testing.T) {
	row := newBluetoothNodeRow()
	updateLANNodeRow(row, landiscovery.Node{Address: firstLANNode.Address})
	for _, text := range []string{"(unnamed)", "192.168.1.10"} {
		mustFindLabelByPrefix(t, row, text)
	}
	updateLANNodeRow(row, firstLANNode)
	for _, text := range []string{"AAA", "!00000001", "192.168.1.10"} {
		mustFindLabelByPrefix(t, row, text)
	}
	updateLANNodeRow(row, otherPortNode)
	label := mustFindLabelByPrefix(t, row, "192.168.1.12")
	if !strings.Contains(label.Text, "4404") || !strings.Contains(label.Text, "4403") {
		t.Fatalf("no note about the port: %q", label.Text)
	}
}

func TestSettingsTabFindsNodeInNetwork(t *testing.T) {
	skipGUIUnderRace(t)
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportIP
	cfg.Connection.Host = "old.example"
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	scan := newFakeLANScan()
	dep := RuntimeDependencies{
		Data:     DataDependencies{Config: cfg},
		Platform: PlatformDependencies{ScanLAN: scan.scan},
		UIHooks: UIHooks{
			CurrentWindow: func() fyne.Window { return window },
			RunOnUI:       func(fn func()) { scan.ui <- fn },
			RunAsync:      func(fn func()) { go fn() },
		},
	}
	tab := newSettingsTab(dep, widget.NewLabel(""))
	window.SetContent(tab)
	window.Resize(fyne.NewSize(800, 600))
	mustSelectAppTabByText(t, tab, "Connection")
	find := mustFindButtonByText(t, tab, findLANNodeText)
	if !find.Visible() {
		t.Fatal("the button is hidden")
	}

	fynetest.Tap(find)
	<-scan.started
	scan.onNode(firstLANNode)
	// The end of the scan shows its results in the dialog.
	scan.result <- nil
	var list *widget.List
	for list == nil {
		select {
		case fn := <-scan.ui:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("no results")
		}
		for _, object := range fynetest.LaidOutObjects(window.Canvas().Overlays().Top()) {
			if l, ok := object.(*widget.List); ok && l.Length() == 1 {
				list = l
			}
		}
	}
	list.Select(0)
	tapInDialog(t, window, "Choose")
	if got := mustFindEntryByPlaceholder(t, tab, "IP address or hostname").Text; got != "192.168.1.10" {
		t.Fatalf("unexpected host %q", got)
	}

	drawn := func() bool {
		found := false
		walkRenderedObjects(tab, func(object fyne.CanvasObject) { found = found || object == find })

		return found
	}
	if !drawn() {
		t.Fatal("expected the button to be drawn")
	}
	mustFindTransportSelect(t, tab).SetSelected(transportOptionSerial)
	// The button's row is hidden as a whole.
	if drawn() {
		t.Error("the button is shown for another transport")
	}
}
