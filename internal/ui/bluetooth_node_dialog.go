package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
)

const (
	bluetoothNodeScanDuration   = 30 * time.Second
	bluetoothNodeRefreshPeriod  = time.Second
	bluetoothNodeScanningStatus = "Scanning..."
)

// bluetoothNodeList is what the node dialog shows. The scan updates it from its
// own goroutine.
type bluetoothNodeList struct {
	mu      sync.Mutex
	devices map[string]DiscoveredBluetoothDevice
}

func (l *bluetoothNodeList) add(device DiscoveredBluetoothDevice) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.devices == nil {
		l.devices = make(map[string]DiscoveredBluetoothDevice)
	}
	if known, ok := l.devices[device.Address]; ok {
		device = mergeBluetoothScanDevice(known, device)
	}
	l.devices[device.Address] = device
}

// sorted returns Meshtastic nodes, or all devices. The connected devices are
// merged into the list of this call only.
func (l *bluetoothNodeList) sorted(all bool, connected ...DiscoveredBluetoothDevice) []DiscoveredBluetoothDevice {
	l.mu.Lock()
	defer l.mu.Unlock()
	merged := make(map[string]DiscoveredBluetoothDevice, len(l.devices)+len(connected))
	maps.Copy(merged, l.devices)
	for _, device := range connected {
		if heard, ok := merged[device.Address]; ok {
			device = mergeBluetoothScanDevice(heard, device)
			// A signal value from before the connection says nothing now.
			device.RSSI = 0
		}
		merged[device.Address] = device
	}
	devices := make([]DiscoveredBluetoothDevice, 0, len(merged))
	for _, device := range merged {
		if all || device.HasMeshtasticService {
			devices = append(devices, device)
		}
	}
	sortBluetoothScanDevices(devices)

	return devices
}

// bluetoothNodeDialog lets the user choose from nearby nodes while it scans. Use
// it only on the UI thread.
type bluetoothNodeDialog struct {
	scan func(ctx context.Context, onDevice func(DiscoveredBluetoothDevice)) error
	// connected is the node which MeshGo is connected to, if any. It normally
	// doesn't advertise, so the scan can't report it. It may be nil.
	connected func() (DiscoveredBluetoothDevice, bool)
	runAsync  func(func())
	runOnUI   func(func())

	found    bluetoothNodeList
	visible  []DiscoveredBluetoothDevice
	selected string // address
	ctx      context.Context
	close    context.CancelFunc

	dialog    *dialog.CustomDialog
	content   *fyne.Container
	actions   *fyne.Container
	list      *widget.List
	status    *widget.Label
	showAll   *widget.Check
	scanAgain *widget.Button
	// openSettings is offered only when Bluetooth is turned off.
	openSettings *widget.Button
	choose       *widget.Button
}

// showBluetoothNodeDialog starts scanning and calls onChoose if the user chooses
// a node.
func showBluetoothNodeDialog(
	window fyne.Window,
	scan func(ctx context.Context, onDevice func(DiscoveredBluetoothDevice)) error,
	connected func() (DiscoveredBluetoothDevice, bool),
	runAsync, runOnUI func(func()),
	onOpenSettings func(),
	onChoose func(DiscoveredBluetoothDevice),
) *bluetoothNodeDialog {
	d := &bluetoothNodeDialog{scan: scan, connected: connected, runAsync: runAsync, runOnUI: runOnUI}
	d.ctx, d.close = context.WithCancel(context.Background()) //nolint:gosec // Called when the dialog closes.

	d.list = widget.NewList(
		func() int { return len(d.visible) },
		newBluetoothNodeRow,
		func(id widget.ListItemID, row fyne.CanvasObject) {
			if id >= 0 && id < len(d.visible) {
				updateBluetoothNodeRow(row, d.visible[id])
			}
		},
	)
	d.list.OnSelected = func(id widget.ListItemID) {
		if id >= 0 && id < len(d.visible) {
			d.selected = d.visible[id].Address
			d.choose.Enable()
		}
	}
	d.status = widget.NewLabel("")
	d.status.Wrapping = fyne.TextWrapWord
	d.showAll = widget.NewCheck("Show all devices", func(bool) { d.refresh() })
	d.scanAgain = widget.NewButton("Scan again", d.start)
	d.openSettings = widget.NewButton(openBluetoothSettingsText, onOpenSettings)
	d.choose = widget.NewButton("Choose", func() {
		device, ok := d.selectedDevice()
		if !ok {
			return
		}
		d.dialog.Hide()
		onChoose(device)
	})
	d.choose.Importance = widget.HighImportance
	d.choose.Disable()

	d.actions = container.NewHBox(d.showAll, layout.NewSpacer(), d.openSettings, d.scanAgain)
	d.content = container.NewBorder(d.status, d.actions, nil, nil, d.list)
	d.dialog = dialog.NewCustomWithoutButtons("Choose a node", d.content, window)
	d.dialog.SetButtons([]fyne.CanvasObject{widget.NewButton("Cancel", d.dialog.Hide), d.choose})
	d.dialog.SetOnClosed(d.close)
	d.dialog.Resize(fyne.NewSize(560, 420))
	d.start()
	d.dialog.Show()

	return d
}

// start scans until the time is over or the dialog is closed.
func (d *bluetoothNodeDialog) start() {
	d.showResult(bluetoothNodeScanningStatus, widget.MediumImportance, false, false)
	d.refresh()
	ctx, cancel := context.WithTimeout(d.ctx, bluetoothNodeScanDuration)
	d.runAsync(func() {
		defer cancel()
		scanDone := make(chan struct{})
		go func() {
			ticker := time.NewTicker(bluetoothNodeRefreshPeriod)
			defer ticker.Stop()
			for {
				select {
				case <-scanDone:
					return
				case <-ticker.C:
					d.runOnUI(d.refresh)
				}
			}
		}()
		err := d.scan(ctx, d.found.add)
		close(scanDone)
		d.runOnUI(func() { d.finish(err) })
	})
}

func (d *bluetoothNodeDialog) finish(err error) {
	if d.ctx.Err() != nil {
		return
	}
	d.refresh()
	text, importance := "", widget.MediumImportance
	switch {
	case err != nil && !errors.Is(err, context.Canceled):
		settingsLogger.Warn("Bluetooth scan failed", "error", err)
		text, importance = sentence(err.Error()), widget.WarningImportance
	case len(d.visible) == 0:
		text = "No nodes found. Check that the node is on, in range and not connected to another device."
	}
	d.showResult(text, importance, true, errors.Is(err, errBluetoothOff))
}

// showResult also updates the layout, which Fyne doesn't do for changed children.
func (d *bluetoothNodeDialog) showResult(text string, importance widget.Importance, scanAgain, openSettings bool) {
	d.status.Importance = importance
	d.status.SetText(text)
	setVisible(text != "", d.status)
	setVisible(scanAgain, d.scanAgain)
	setVisible(openSettings, d.openSettings)
	d.actions.Refresh()
	d.content.Refresh()
}

// refresh shows the latest scan results. The selection stays with the device when
// the order changes.
func (d *bluetoothNodeDialog) refresh() {
	previous := d.selectedIndex()
	var connected []DiscoveredBluetoothDevice
	if d.connected != nil {
		if device, ok := d.connected(); ok {
			connected = append(connected, device)
		}
	}
	d.visible = d.found.sorted(d.showAll.Checked, connected...)
	d.list.Refresh()

	switch index := d.selectedIndex(); {
	case index < 0:
		d.selected = ""
		d.list.UnselectAll()
		d.choose.Disable()
	case index != previous:
		d.list.Select(index)
	}
}

func (d *bluetoothNodeDialog) selectedDevice() (DiscoveredBluetoothDevice, bool) {
	index := d.selectedIndex()
	if index < 0 {
		return DiscoveredBluetoothDevice{}, false
	}

	return d.visible[index], true
}

func (d *bluetoothNodeDialog) selectedIndex() int {
	for i, device := range d.visible {
		if d.selected != "" && device.Address == d.selected {
			return i
		}
	}

	return -1
}

func newBluetoothNodeRow() fyne.CanvasObject {
	name := widget.NewLabel("")
	name.Truncation = fyne.TextTruncateEllipsis
	name.TextStyle.Bold = true

	return container.New(layout.NewCustomPaddedVBoxLayout(0),
		container.NewBorder(nil, nil, nil, widget.NewLabel(""), name),
		widget.NewLabel(""),
	)
}

func updateBluetoothNodeRow(row fyne.CanvasObject, device DiscoveredBluetoothDevice) {
	setNodeRow(row, bluetoothDeviceName(device), bluetoothSignalText(device.RSSI), device.Address)
}

// setNodeRow fills a row made by newBluetoothNodeRow: the name with a detail
// next to it, and a line below.
func setNodeRow(row fyne.CanvasObject, name, detail, below string) {
	var labels []*widget.Label
	var containers []*fyne.Container
	var collect func(fyne.CanvasObject)
	collect = func(object fyne.CanvasObject) {
		switch object := object.(type) {
		case *fyne.Container:
			containers = append(containers, object)
			for _, child := range object.Objects {
				collect(child)
			}
		case *widget.Label:
			labels = append(labels, object)
		}
	}
	collect(row)
	if len(labels) != 3 {
		return
	}
	labels[0].SetText(name)
	labels[1].SetText(detail)
	labels[2].SetText(below)
	// The width of the detail text has changed.
	for _, c := range containers {
		c.Refresh()
	}
}

func bluetoothDeviceName(device DiscoveredBluetoothDevice) string {
	if name := strings.TrimSpace(device.Name); name != "" {
		return name
	}

	return "(unnamed)"
}

func bluetoothSignalText(rssi int) string {
	if rssi == 0 {
		return "connected"
	}

	return fmt.Sprintf("%d dBm", rssi)
}
