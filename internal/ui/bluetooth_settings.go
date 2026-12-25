package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
)

const (
	noBluetoothNodeText         = "Not chosen"
	openBluetoothSettingsText   = "Open Bluetooth Settings"
	bluetoothPairingHint        = "Pair the node in OS Bluetooth settings before connecting."
	bluetoothAdapterListTimeout = 5 * time.Second
)

// bluetoothSettingsForm is the Bluetooth part of the connection settings.
type bluetoothSettingsForm struct {
	// rows are pairs of a label and a field for a form layout.
	rows []fyne.CanvasObject

	name     string // of the node with the address in the address entry
	nameText *widget.Label
	address  *widget.Entry
	adapter  bluetoothAdapterField
}

// bluetoothAdapterField is where the user chooses an adapter. An empty ID means
// any adapter.
type bluetoothAdapterField interface {
	object() fyne.CanvasObject
	id() string
	setID(id string)
	// refresh updates the choice of adapters, if there is one.
	refresh()
}

func newBluetoothSettingsForm(dep RuntimeDependencies, setStatus func(string)) *bluetoothSettingsForm {
	runOnUI := dep.UIHooks.RunOnUI
	if runOnUI == nil {
		runOnUI = fyne.Do
	}
	runAsync := dep.UIHooks.RunAsync
	if runAsync == nil {
		runAsync = func(fn func()) { go fn() }
	}
	scanner := dep.Platform.BluetoothScanner
	if scanner == nil {
		scanner = NewTinyGoBluetoothScanner()
	}

	f := &bluetoothSettingsForm{
		nameText: widget.NewLabel(noBluetoothNodeText),
		address:  widget.NewEntry(),
	}
	f.nameText.Wrapping = fyne.TextWrapWord
	f.address.SetPlaceHolder("AA:BB:CC:DD:EE:FF")
	f.address.OnChanged = func(string) {
		// The name belongs to the previous address.
		f.name = ""
		f.showNode()
	}
	if dep.Platform.ListBluetoothAdapters != nil {
		f.adapter = newBluetoothAdapterSelect(dep.Platform.ListBluetoothAdapters, runAsync, runOnUI)
	} else {
		f.adapter = newBluetoothAdapterEntry()
	}

	openSettings := func() {
		if err := openBluetoothSettings(dep); err != nil {
			setStatus("Failed to open Bluetooth settings: " + err.Error())

			return
		}
		setStatus("")
	}
	chooseButton := widget.NewButton("Choose node...", func() {
		window := currentRuntimeWindow(dep)
		if window == nil {
			settingsLogger.Warn("Bluetooth node dialog failed: active window unavailable")

			return
		}
		adapterID := f.adapter.id()
		settingsLogger.Info("starting Bluetooth scan", "adapter", adapterID)
		scan := func(ctx context.Context, onDevice func(DiscoveredBluetoothDevice)) error {
			return scanner.Scan(ctx, adapterID, onDevice)
		}
		showBluetoothNodeDialog(window, scan, runAsync, runOnUI, openSettings, func(device DiscoveredBluetoothDevice) {
			settingsLogger.Info("Bluetooth node chosen", "address", device.Address, "name", device.Name)
			f.setNode(device.Name, device.Address)
			setStatus("Save the settings to connect to the node.")
		})
	})
	buttons := container.NewHBox(chooseButton)
	advanced := widget.NewAccordion(widget.NewAccordionItem("Advanced", container.New(layout.NewFormLayout(),
		widget.NewLabel("Address"), f.address,
		widget.NewLabel("Adapter"), f.adapter.object(),
	)))

	f.rows = []fyne.CanvasObject{
		widget.NewLabel("Node"), container.NewVBox(f.nameText, buttons),
		widget.NewLabel(""), advanced,
	}
	if !dep.Platform.BluetoothEnabled {
		// The user has to pair the node outside of the app.
		buttons.Add(widget.NewButton(openBluetoothSettingsText, openSettings))
		hint := widget.NewLabel(bluetoothPairingHint)
		hint.Wrapping = fyne.TextWrapWord
		f.rows = append(f.rows, widget.NewLabel(""), hint)
	}

	return f
}

func openBluetoothSettings(dep RuntimeDependencies) error {
	settingsLogger.Info("opening Bluetooth settings from UI")
	if dep.Platform.OpenBluetoothSettings == nil {
		return errors.New("open bluetooth settings is not configured")
	}
	err := dep.Platform.OpenBluetoothSettings()
	if err != nil {
		settingsLogger.Warn("open Bluetooth settings failed", "error", err)
	}

	return err
}

// load shows the saved settings.
func (f *bluetoothSettingsForm) load(cfg config.ConnectionConfig) {
	f.setNode(cfg.BluetoothName, cfg.BluetoothAddress)
	f.adapter.setID(cfg.BluetoothAdapter)
}

// store writes the form to the settings.
func (f *bluetoothSettingsForm) store(cfg *config.ConnectionConfig) {
	cfg.BluetoothName = f.name
	cfg.BluetoothAddress = strings.TrimSpace(f.address.Text)
	cfg.BluetoothAdapter = f.adapter.id()
}

func (f *bluetoothSettingsForm) setVisible(visible bool) {
	setVisible(visible, f.rows...)
	if visible {
		f.adapter.refresh()
	}
}

func (f *bluetoothSettingsForm) setNode(name, address string) {
	f.address.SetText(address)
	f.name = strings.TrimSpace(name)
	f.showNode()
}

func (f *bluetoothSettingsForm) showNode() {
	address := strings.TrimSpace(f.address.Text)
	switch {
	case address == "":
		f.nameText.SetText(noBluetoothNodeText)
	case f.name == "":
		f.nameText.SetText(address)
	default:
		f.nameText.SetText(f.name + "\n" + address)
	}
}

// bluetoothAdapterEntry is used where the adapters can't be listed.
type bluetoothAdapterEntry struct {
	entry *widget.Entry
}

func newBluetoothAdapterEntry() *bluetoothAdapterEntry {
	entry := widget.NewEntry()
	entry.SetPlaceHolder("hci0 (optional)")

	return &bluetoothAdapterEntry{entry: entry}
}

func (f *bluetoothAdapterEntry) object() fyne.CanvasObject { return f.entry }
func (f *bluetoothAdapterEntry) id() string                { return strings.TrimSpace(f.entry.Text) }
func (f *bluetoothAdapterEntry) setID(id string)           { f.entry.SetText(id) }
func (f *bluetoothAdapterEntry) refresh()                  {}

// bluetoothAdapterSelect lists the adapters of the system.
type bluetoothAdapterSelect struct {
	widget   *widget.Select
	list     func(ctx context.Context) ([]BluetoothAdapter, error)
	runAsync func(func())
	runOnUI  func(func())

	adapters []BluetoothAdapter
	selected string // adapter ID
}

func newBluetoothAdapterSelect(
	list func(ctx context.Context) ([]BluetoothAdapter, error), runAsync, runOnUI func(func()),
) *bluetoothAdapterSelect {
	f := &bluetoothAdapterSelect{list: list, runAsync: runAsync, runOnUI: runOnUI}
	f.widget = widget.NewSelect(nil, func(label string) {
		for _, adapter := range f.options() {
			if adapter.label() == label {
				f.selected = adapter.ID
			}
		}
	})
	f.show()

	return f
}

func (f *bluetoothAdapterSelect) object() fyne.CanvasObject { return f.widget }
func (f *bluetoothAdapterSelect) id() string                { return f.selected }

func (f *bluetoothAdapterSelect) setID(id string) {
	f.selected = strings.TrimSpace(id)
	f.show()
}

func (f *bluetoothAdapterSelect) refresh() {
	f.runAsync(func() {
		ctx, cancel := context.WithTimeout(context.Background(), bluetoothAdapterListTimeout)
		defer cancel()
		adapters, err := f.list(ctx)
		if err != nil {
			settingsLogger.Info("listing Bluetooth adapters failed", "error", err)

			return
		}
		f.runOnUI(func() {
			f.adapters = adapters
			f.show()
		})
	})
}

// options are "Automatic", the adapters of the system and the configured one, even
// if it is missing now.
func (f *bluetoothAdapterSelect) options() []BluetoothAdapter {
	options := append([]BluetoothAdapter{{}}, f.adapters...)
	if !slices.ContainsFunc(options, func(a BluetoothAdapter) bool { return a.ID == f.selected }) {
		options = append(options, BluetoothAdapter{ID: f.selected})
	}

	return options
}

func (f *bluetoothAdapterSelect) show() {
	var labels []string
	selected := ""
	for _, adapter := range f.options() {
		labels = append(labels, adapter.label())
		if adapter.ID == f.selected {
			selected = adapter.label()
		}
	}
	f.widget.SetOptions(labels)
	f.widget.SetSelected(selected)
}
