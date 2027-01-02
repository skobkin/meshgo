package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

var (
	nearNode  = DiscoveredBluetoothDevice{Name: "Near", Address: "AA:00:00:00:00:01", RSSI: -50, HasMeshtasticService: true}
	farNode   = DiscoveredBluetoothDevice{Name: "Far", Address: "AA:00:00:00:00:02", RSSI: -90, HasMeshtasticService: true}
	headphone = DiscoveredBluetoothDevice{Name: "Headphones", Address: "AA:00:00:00:00:03", RSSI: -40}
)

// fakeBluetoothScan plays the scanner and the UI thread of a node dialog.
type fakeBluetoothScan struct {
	ui       chan func()
	onDevice func(DiscoveredBluetoothDevice)
	ctx      context.Context
	result   chan error
	started  chan struct{}
	// connected is what the dialog is told about the connected node.
	connected func() (DiscoveredBluetoothDevice, bool)
}

func newFakeBluetoothScan() *fakeBluetoothScan {
	return &fakeBluetoothScan{ui: make(chan func(), 100), result: make(chan error, 1), started: make(chan struct{}, 10)}
}

func (s *fakeBluetoothScan) scan(ctx context.Context, onDevice func(DiscoveredBluetoothDevice)) error {
	s.ctx, s.onDevice = ctx, onDevice
	s.started <- struct{}{}
	select {
	case err := <-s.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *fakeBluetoothScan) show(t *testing.T, window fyne.Window, onChoose func(DiscoveredBluetoothDevice)) *bluetoothNodeDialog {
	t.Helper()
	d := showBluetoothNodeDialog(window, s.scan, s.connected,
		func(fn func()) { go fn() }, func(fn func()) { s.ui <- fn }, func() {}, onChoose)
	t.Cleanup(d.close)
	<-s.started

	return d
}

// end finishes the scan and lets the dialog show that.
func (s *fakeBluetoothScan) end(t *testing.T, d *bluetoothNodeDialog, err error) {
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

func TestBluetoothNodeDialogChoosesNode(t *testing.T) {
	skipGUIUnderRace(t)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	scan := newFakeBluetoothScan()
	var chosen []DiscoveredBluetoothDevice
	d := scan.show(t, window, func(device DiscoveredBluetoothDevice) { chosen = append(chosen, device) })
	if d.status.Text != bluetoothNodeScanningStatus || d.scanAgain.Visible() {
		t.Fatalf("unexpected state while scanning: %q", d.status.Text)
	}

	for _, device := range []DiscoveredBluetoothDevice{headphone, farNode} {
		scan.onDevice(device)
	}
	d.refresh()
	if len(d.visible) != 1 || !d.choose.Disabled() {
		t.Fatalf("want only the node and no selection, got %+v", d.visible)
	}

	// The selection stays with the node when a closer one appears above it.
	d.list.Select(0)
	scan.onDevice(nearNode)
	d.refresh()
	if len(d.visible) != 2 || d.visible[0].Address != nearNode.Address {
		t.Fatalf("unexpected order: %+v", d.visible)
	}
	if device, ok := d.selectedDevice(); !ok || device.Address != farNode.Address || d.choose.Disabled() {
		t.Fatalf("the selection was lost: %+v", device)
	}

	fynetest.Tap(d.choose)
	if len(chosen) != 1 || chosen[0].Address != farNode.Address {
		t.Fatalf("unexpected choice: %+v", chosen)
	}
	<-scan.ctx.Done()
	if window.Canvas().Overlays().Top() != nil {
		t.Fatal("the dialog is still open")
	}
}

func TestBluetoothNodeDialogFilter(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeBluetoothScan()
	d := scan.show(t, fynetest.NewTempWindow(t, widget.NewLabel("")), nil)
	scan.onDevice(headphone)
	scan.onDevice(nearNode)
	d.showAll.SetChecked(true)
	if len(d.visible) != 2 || d.visible[0].Address != nearNode.Address {
		t.Fatalf("unexpected list of all devices: %+v", d.visible)
	}
	d.list.Select(1)
	d.showAll.SetChecked(false)
	if _, ok := d.selectedDevice(); ok || !d.choose.Disabled() {
		t.Fatal("a hidden device is still selected")
	}
}

func TestBluetoothNodeDialogListsConnectedNode(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeBluetoothScan()
	connected := true
	scan.connected = func() (DiscoveredBluetoothDevice, bool) {
		return DiscoveredBluetoothDevice{Address: farNode.Address, HasMeshtasticService: true}, connected
	}
	d := scan.show(t, fynetest.NewTempWindow(t, widget.NewLabel("")), nil)
	if d.showAll.Checked || len(d.visible) != 1 || d.visible[0].Address != farNode.Address || d.visible[0].RSSI != 0 {
		t.Fatalf("the connected node is not listed: %+v", d.visible)
	}

	// An advertisement without the service, as a scan may report it.
	scan.onDevice(DiscoveredBluetoothDevice{Name: "Far", Address: farNode.Address})
	d.refresh()
	if len(d.visible) != 1 || d.visible[0].Name != "Far" || !d.visible[0].HasMeshtasticService {
		t.Fatalf("not merged with the scan result: %+v", d.visible)
	}

	connected = false
	d.refresh()
	if len(d.visible) != 0 {
		t.Fatalf("still listed after the connection ended: %+v", d.visible)
	}

	// A signal value heard earlier is hidden only while connected.
	scan.onDevice(farNode)
	connected = true
	d.refresh()
	if len(d.visible) != 1 || d.visible[0].RSSI != 0 {
		t.Fatalf("shows a signal value of a connected node: %+v", d.visible)
	}
	connected = false
	d.refresh()
	if len(d.visible) != 1 || d.visible[0].RSSI != farNode.RSSI {
		t.Fatalf("the heard signal value was lost: %+v", d.visible)
	}
}

func TestConnectedBluetoothNode(t *testing.T) {
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportBluetooth
	cfg.Connection.BluetoothName = "Near"
	cfg.Connection.BluetoothAddress = "aa:00:00:00:00:01"
	connected := busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateConnected, TransportName: "bluetooth", Target: "Near",
	}
	reconnecting, overIP, otherTarget := connected, connected, connected
	reconnecting.State = busmsg.ConnectionStateReconnecting
	overIP.TransportName = "ip"
	otherTarget.Target = "Far"
	savedIP := cfg
	savedIP.Connection.Transport = config.TransportIP
	// The connection accepts it, and a scan reports it with colons.
	withoutColons := cfg
	withoutColons.Connection.BluetoothAddress = "aa0000000001"

	tests := []struct {
		name    string
		status  busmsg.ConnectionStatus
		unknown bool
		cfg     config.AppConfig
		want    bool
	}{
		{name: "connected", status: connected, cfg: cfg, want: true},
		{name: "address without colons", status: connected, cfg: withoutColons, want: true},
		{name: "no status yet", status: connected, unknown: true, cfg: cfg},
		{name: "reconnecting", status: reconnecting, cfg: cfg},
		{name: "another transport", status: overIP, cfg: cfg},
		{name: "another node than the saved one", status: otherTarget, cfg: cfg},
		{name: "another transport saved", status: connected, cfg: savedIP},
	}
	for _, test := range tests {
		dep := RuntimeDependencies{Data: DataDependencies{
			CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) { return test.status, !test.unknown },
			CurrentConfig:     func() config.AppConfig { return test.cfg },
		}}
		got, ok := connectedBluetoothNode(dep)
		want := DiscoveredBluetoothDevice{}
		if test.want {
			want = DiscoveredBluetoothDevice{Name: "Near", Address: nearNode.Address, HasMeshtasticService: true}
		}
		if ok != test.want || got != want {
			t.Errorf("%s: got %+v %t", test.name, got, ok)
		}
	}
	if _, ok := connectedBluetoothNode(RuntimeDependencies{}); ok {
		t.Error("a node without a runtime")
	}
}

func TestBluetoothNodeDialogEndOfScan(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeBluetoothScan()
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	d := scan.show(t, window, nil)
	scan.end(t, d, nil)
	if d.status.Text != "No nodes found. Check that the node is on, in range and not connected to another device." {
		t.Fatalf("unexpected status: %q", d.status.Text)
	}
	if d.status.Importance != widget.MediumImportance {
		t.Fatal("finding nothing is shown as a warning")
	}

	fynetest.Tap(d.scanAgain)
	<-scan.started
	scan.end(t, d, errors.New("adapter is broken"))
	// An error must not look like the ordinary status.
	if d.status.Text != "Adapter is broken." || d.status.Importance != widget.WarningImportance {
		t.Fatalf("unexpected status: %q", d.status.Text)
	}

	if d.openSettings.Visible() {
		t.Fatal("offered to open the Bluetooth settings for no reason")
	}

	fynetest.Tap(d.scanAgain)
	<-scan.started
	scan.end(t, d, errBluetoothOff)
	if d.status.Text != "Bluetooth is turned off." || !d.openSettings.Visible() {
		t.Fatalf("unexpected status with Bluetooth turned off: %q", d.status.Text)
	}

	if d.status.Importance != widget.WarningImportance {
		t.Fatal("Bluetooth turned off is not shown as a warning")
	}

	fynetest.Tap(d.scanAgain)
	<-scan.started
	if d.status.Importance != widget.MediumImportance {
		t.Fatal("still a warning while scanning again")
	}
	tapInDialog(t, window, "Cancel")
	<-scan.ctx.Done()
}

func TestUpdateBluetoothNodeRow(t *testing.T) {
	row := newBluetoothNodeRow()
	updateBluetoothNodeRow(row, DiscoveredBluetoothDevice{Address: "AA:00:00:00:00:04"})
	for _, text := range []string{"(unnamed)", "connected", "AA:00:00:00:00:04"} {
		mustFindLabelByPrefix(t, row, text)
	}
	updateBluetoothNodeRow(row, nearNode)
	for _, text := range []string{"Near", "-50 dBm", nearNode.Address} {
		mustFindLabelByPrefix(t, row, text)
	}
}

func bluetoothFormDependencies(list func(context.Context) ([]BluetoothAdapter, error)) RuntimeDependencies {
	return RuntimeDependencies{
		Platform: PlatformDependencies{ListBluetoothAdapters: list},
		UIHooks:  UIHooks{RunOnUI: func(fn func()) { fn() }, RunAsync: func(fn func()) { fn() }},
	}
}

func TestBluetoothSettingsFormNode(t *testing.T) {
	fynetest.NewTempApp(t)
	form := newBluetoothSettingsForm(bluetoothFormDependencies(nil), func(string) {})
	stored := func() config.ConnectionConfig {
		var cfg config.ConnectionConfig
		form.store(&cfg)

		return cfg
	}
	if form.nameText.Text != noBluetoothNodeText {
		t.Fatalf("unexpected text without a node: %q", form.nameText.Text)
	}

	saved := config.ConnectionConfig{BluetoothName: "Near", BluetoothAddress: nearNode.Address, BluetoothAdapter: "hci1"}
	form.load(saved)
	if got := stored(); got != saved {
		t.Fatalf("got %+v, want %+v", got, saved)
	}
	if want := "Near\n" + nearNode.Address; form.nameText.Text != want {
		t.Fatalf("got text %q, want %q", form.nameText.Text, want)
	}

	form.address.SetText(farNode.Address)
	if got := stored(); got.BluetoothName != "" || got.BluetoothAddress != farNode.Address {
		t.Fatalf("the name of another node was kept: %+v", got)
	}
	if form.nameText.Text != farNode.Address {
		t.Fatalf("unexpected text without a name: %q", form.nameText.Text)
	}
}

func TestBluetoothAdapterSelect(t *testing.T) {
	fynetest.NewTempApp(t)
	var listErr error
	form := newBluetoothSettingsForm(bluetoothFormDependencies(func(context.Context) ([]BluetoothAdapter, error) {
		return []BluetoothAdapter{{ID: "hci0", Name: "laptop"}, {ID: "hci1"}}, listErr
	}), func(string) {})
	field, ok := form.adapter.(*bluetoothAdapterSelect)
	if !ok {
		t.Fatalf("unexpected adapter field %T", form.adapter)
	}
	if field.id() != "" || field.widget.Selected != automaticAdapterLabel {
		t.Fatalf("unexpected default adapter %q, %q", field.id(), field.widget.Selected)
	}

	// A missing adapter stays selected and is not replaced silently.
	field.setID("hci7")
	field.refresh()
	if field.id() != "hci7" || field.widget.Selected != "hci7" || len(field.widget.Options) != 4 {
		t.Fatalf("unexpected missing adapter: %q in %v", field.widget.Selected, field.widget.Options)
	}
	field.widget.SetSelected("hci0 (laptop)")
	if field.id() != "hci0" {
		t.Fatalf("unexpected adapter %q", field.id())
	}

	listErr = errors.New("no BlueZ")
	field.refresh()
	if field.id() != "hci0" || field.widget.Selected != "hci0 (laptop)" {
		t.Fatalf("a failed refresh changed the adapter to %q", field.id())
	}
	field.widget.SetSelected(automaticAdapterLabel)
	if field.id() != "" {
		t.Fatalf("unexpected automatic adapter %q", field.id())
	}
}

// The runtime decides whether a node is needed, so that the rest can be saved on
// a fresh install.
func TestSettingsTabSavesBluetoothWithoutANode(t *testing.T) {
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportBluetooth
	cfg.Connection.BluetoothTestingEnabled = true
	dep := bluetoothFormDependencies(nil)
	dep.Data.Config = cfg
	dep.UIHooks = synchronousUIHooks()
	saves := 0
	dep.Actions.OnSave = func(config.AppConfig) error {
		saves++

		return nil
	}
	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	fynetest.Tap(mustFindButtonByText(t, tab, "Save"))
	mustFindLabelByPrefix(t, tab, "Saved")
	if saves != 1 {
		t.Fatalf("got %d saves", saves)
	}
}

func TestBluetoothSettingsFormWithoutAdapterList(t *testing.T) {
	fynetest.NewTempApp(t)
	form := newBluetoothSettingsForm(bluetoothFormDependencies(nil), func(string) {})
	advanced, ok := form.rows[3].(*widget.Accordion)
	if !ok {
		t.Fatalf("unexpected row %T", form.rows[3])
	}
	details, ok := advanced.Items[0].Detail.(*fyne.Container)
	if !ok || len(details.Objects) != 2 || details.Objects[1] != form.address {
		t.Fatalf("expected only the address row, got %+v", advanced.Items[0].Detail)
	}

	form.load(config.ConnectionConfig{BluetoothAdapter: "hci1"})
	var stored config.ConnectionConfig
	form.store(&stored)
	if stored.BluetoothAdapter != "hci1" {
		t.Fatalf("the saved adapter was lost: %q", stored.BluetoothAdapter)
	}
}

func TestBluetoothNodeDialogLayout(t *testing.T) {
	skipGUIUnderRace(t)
	scan := newFakeBluetoothScan()
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	window.Resize(fyne.NewSize(800, 600))
	d := scan.show(t, window, nil)
	scan.onDevice(nearNode)
	scan.end(t, d, errBluetoothOff)

	driver := fyne.CurrentApp().Driver()
	var signal *widget.Label
	for _, object := range fynetest.LaidOutObjects(d.list) {
		if label, ok := object.(*widget.Label); ok && label.Text == "-50 dBm" {
			signal = label
		}
	}
	if signal == nil {
		t.Fatal("the signal is not shown")
	}
	right := driver.AbsolutePositionForObject(d.content).X + d.content.Size().Width
	for name, object := range map[string]fyne.CanvasObject{"signal": signal, "scan again": d.scanAgain, "open settings": d.openSettings} {
		if end := driver.AbsolutePositionForObject(object).X + object.Size().Width; end > right || object.Size().Width < object.MinSize().Width {
			t.Errorf("%s ends at %v, the dialog at %v", name, end, right)
		}
	}
}
