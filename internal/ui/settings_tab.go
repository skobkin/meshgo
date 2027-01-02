package ui

import (
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	"go.bug.st/serial"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/landiscovery"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	transportOptionIP        = "IP"
	transportOptionSerial    = "Serial"
	transportOptionBluetooth = "Bluetooth LE"
	autostartOptionNormal    = "Normal window"
	autostartOptionTray      = "Background tray"
	activityBlinkText        = "Blink on packet activity"
)

var defaultSerialBaudOptions = []string{"9600", "19200", "38400", "57600", "115200", "230400", "460800", "921600"}
var settingsLogger = slog.With("component", "ui.settings")

// settingsTabWidget is the settings tab. Fyne's theme change skips the sub-tabs
// which aren't open, so it has a hook of its own.
type settingsTabWidget struct {
	widget.BaseWidget

	content           fyne.CanvasObject
	applyThemeVariant func(fyne.ThemeVariant)
}

func (t *settingsTabWidget) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(t.content)
}

// newSettingsTab shows connStatus above the connection settings.
func newSettingsTab(dep RuntimeDependencies, connStatus fyne.CanvasObject) *settingsTabWidget {
	current := dep.Data.Config
	current.FillMissingDefaults()
	settingsLogger.Debug(
		"building settings tab",
		"transport", current.Connection.Transport,
		"log_level", strings.ToLower(strings.TrimSpace(current.Logging.Level)),
		"log_to_file", current.Logging.LogToFile,
		"autostart_enabled", current.UI.Autostart.Enabled,
		"autostart_mode", current.UI.Autostart.Mode,
		"compact_cyrillic_encoding", current.UI.Messaging.CompactCyrillicEncoding,
		"notify_when_focused", current.UI.Notifications.NotifyWhenFocused,
		"notify_incoming_message", current.UI.Notifications.Events.IncomingMessage,
		"notify_node_discovered", current.UI.Notifications.Events.NodeDiscovered,
		"notify_connection_status", current.UI.Notifications.Events.ConnectionStatus,
		"notify_update_available", current.UI.Notifications.Events.UpdateAvailable,
		"notify_node_warnings", current.UI.Notifications.Events.NodeWarnings,
		"map_show_precision_circles", current.UI.MapDisplay.ShowPrecisionCircles,
		"map_show_precision_circles_only_on_hover", current.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover,
		"mqtt_allow_proxy", current.MQTT.AllowProxy,
		"blink_connection_activity", current.UI.ActivityBlink.Connection,
		"blink_mqtt_activity", current.UI.ActivityBlink.MQTT,
	)

	// Where Bluetooth isn't ready for everyone, it is hidden behind a testing flag.
	bluetoothAvailable := func(testingEnabled bool) bool {
		return dep.Platform.BluetoothEnabled || testingEnabled
	}
	bluetoothStatusText := bluetoothPairingHint
	if dep.Platform.BluetoothEnabled {
		bluetoothStatusText = ""
	}
	transportSelect := widget.NewSelect(transportOptions(bluetoothAvailable(current.Connection.BluetoothTestingEnabled)), nil)
	transportSelect.SetSelected(transportOptionFromType(normalizeTransportForOptions(
		current.Connection.Transport,
		bluetoothAvailable(current.Connection.BluetoothTestingEnabled),
	)))

	hostEntry := widget.NewEntry()
	hostEntry.SetText(current.Connection.Host)
	hostEntry.SetPlaceHolder("IP address or hostname")

	logToFile := widget.NewCheck("", nil)
	logToFile.SetChecked(current.Logging.LogToFile)

	levelSelect := widget.NewSelect([]string{"debug", "info", "warn", "error"}, nil)
	levelSelect.SetSelected(strings.ToLower(current.Logging.Level))
	if levelSelect.Selected == "" {
		levelSelect.SetSelected("info")
	}

	autostartEnabled := widget.NewCheck("", nil)
	autostartEnabled.SetChecked(current.UI.Autostart.Enabled)

	compactCyrillicEncoding := widget.NewCheck("Compact encoding for Cyrillic", nil)
	compactCyrillicEncoding.SetChecked(current.UI.Messaging.CompactCyrillicEncoding)

	autostartModeSelect := widget.NewSelect([]string{autostartOptionNormal, autostartOptionTray}, nil)
	autostartModeSelect.SetSelected(autostartOptionFromMode(current.UI.Autostart.Mode))
	if autostartModeSelect.Selected == "" {
		autostartModeSelect.SetSelected(autostartOptionNormal)
	}
	setAutostartModeEnabled := func(enabled bool) {
		if enabled {
			autostartModeSelect.Enable()

			return
		}
		autostartModeSelect.Disable()
	}
	autostartEnabled.OnChanged = func(value bool) {
		setAutostartModeEnabled(value)
	}
	setAutostartModeEnabled(autostartEnabled.Checked)

	notifyWhenFocused := widget.NewCheck("Notify when app is focused", nil)
	notifyWhenFocused.SetChecked(current.UI.Notifications.NotifyWhenFocused)
	notifyIncomingMessage := widget.NewCheck("Incoming chat messages", nil)
	notifyIncomingMessage.SetChecked(current.UI.Notifications.Events.IncomingMessage)
	notifyNodeDiscovered := widget.NewCheck("New node discovered", nil)
	notifyNodeDiscovered.SetChecked(current.UI.Notifications.Events.NodeDiscovered)
	notifyConnectionStatus := widget.NewCheck("Connection status changes", nil)
	notifyConnectionStatus.SetChecked(current.UI.Notifications.Events.ConnectionStatus)
	notifyUpdateAvailable := widget.NewCheck("Update available", nil)
	notifyUpdateAvailable.SetChecked(current.UI.Notifications.Events.UpdateAvailable)
	notifyNodeWarnings := widget.NewCheck("Node warnings", nil)
	notifyNodeWarnings.SetChecked(current.UI.Notifications.Events.NodeWarnings)
	mapShowPrecisionCircles := widget.NewCheck("Show precision circles", nil)
	mapShowPrecisionCircles.SetChecked(current.UI.MapDisplay.ShowPrecisionCircles)
	mapShowPrecisionCirclesOnlyOnHover := widget.NewCheck("Only on hover", nil)
	mapShowPrecisionCirclesOnlyOnHover.SetChecked(current.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover)
	mapLinkProviderSelect := widget.NewSelect(mapLinkProviderLabels(), nil)
	mapLinkProviderSelect.SetSelected(mapLinkProviderLabel(current.UI.MapDisplay.MapLinkProvider))
	mqttProxy := newMQTTProxySettings(dep, current.MQTT.AllowProxy, scheduleOnUI)
	mqttProxy.blink.SetChecked(current.UI.ActivityBlink.MQTT)
	connectionBlink := widget.NewCheck(activityBlinkText, nil)
	connectionBlink.SetChecked(current.UI.ActivityBlink.Connection)
	historyLimitOptions := historyLimitOptionLabels()
	historyPositionLimitSelect := widget.NewSelect(historyLimitOptions, nil)
	historyTelemetryLimitSelect := widget.NewSelect(historyLimitOptions, nil)
	historyIdentityLimitSelect := widget.NewSelect(historyLimitOptions, nil)
	historyPositionLimitSelect.SetSelected(historyLimitLabel(current.Persistence.HistoryLimits.Position, config.DefaultPositionHistoryLimit))
	historyTelemetryLimitSelect.SetSelected(historyLimitLabel(current.Persistence.HistoryLimits.Telemetry, config.DefaultTelemetryHistoryLimit))
	historyIdentityLimitSelect.SetSelected(historyLimitLabel(current.Persistence.HistoryLimits.Identity, config.DefaultIdentityHistoryLimit))
	setMapHoverOnlyEnabled := func(enabled bool) {
		if enabled {
			mapShowPrecisionCirclesOnlyOnHover.Enable()

			return
		}
		mapShowPrecisionCirclesOnlyOnHover.SetChecked(false)
		mapShowPrecisionCirclesOnlyOnHover.Disable()
	}
	mapShowPrecisionCircles.OnChanged = func(value bool) {
		setMapHoverOnlyEnabled(value)
	}
	setMapHoverOnlyEnabled(mapShowPrecisionCircles.Checked)

	themeVariant := fyne.CurrentApp().Settings().ThemeVariant()
	iconPicker := newAppIconPicker(current.UI.ApplicationIcon, themeVariant)

	status := widget.NewLabel("")
	bluetoothTestingEnabledCheck := widget.NewCheck("Enable Bluetooth LE testing transport", nil)
	bluetoothTestingEnabledCheck.SetChecked(current.Connection.BluetoothTestingEnabled)

	serialPortSelect := widget.NewSelect(nil, nil)
	serialPortSelect.PlaceHolder = "Select serial port"
	serialPortSelect.SetSelected(current.Connection.SerialPort)

	serialBaudSelect := widget.NewSelect(uniqueValues(append(defaultSerialBaudOptions, strconv.Itoa(current.Connection.SerialBaud))), nil)
	serialBaudSelect.SetSelected(strconv.Itoa(current.Connection.SerialBaud))

	bluetoothForm := newBluetoothSettingsForm(dep, status.SetText)
	bluetoothForm.load(current.Connection)

	currentWindowFn := dep.UIHooks.CurrentWindow
	if currentWindowFn == nil {
		currentWindowFn = currentWindow
	}
	runOnUI := dep.UIHooks.RunOnUI
	if runOnUI == nil {
		runOnUI = fyne.Do
	}
	runAsync := dep.UIHooks.RunAsync
	if runAsync == nil {
		runAsync = func(fn func()) { go fn() }
	}
	showInfoDialogFn := dep.UIHooks.ShowInfoDialog
	if showInfoDialogFn == nil {
		showInfoDialogFn = dialog.ShowInformation
	}

	scanLAN := dep.Platform.ScanLAN
	if scanLAN == nil {
		scanLAN = landiscovery.Scan
	}
	findNodeButton := widget.NewButton(findLANNodeText, func() {
		window := currentWindowFn()
		if window == nil {
			settingsLogger.Warn("network search dialog failed: active window unavailable")

			return
		}
		settingsLogger.Info("searching for nodes in the local network")
		showLANNodeDialog(window, scanLAN, runAsync, runOnUI, func(node landiscovery.Node) {
			settingsLogger.Info("network node chosen", "address", node.Address, "id", node.ID)
			// The address, as every node is called "Meshtastic".
			hostEntry.SetText(node.Address.String())
			status.SetText(chosenNodeText(dep))
		})
	})
	hostRow := container.NewBorder(nil, nil, nil,
		container.NewHBox(findNodeButton, newExperimentalMark(dep, experimentalLANSearch)), hostEntry)

	refreshPorts := func() {
		selectedPort := strings.TrimSpace(serialPortSelect.Selected)
		settingsLogger.Debug("refreshing serial ports list", "selected_port", selectedPort)
		ports, err := serial.GetPortsList()
		if err != nil {
			settingsLogger.Warn("refreshing serial ports failed", "error", err)
			status.SetText("Failed to list serial ports: " + err.Error())

			return
		}
		sort.Strings(ports)

		if currentPort := strings.TrimSpace(current.Connection.SerialPort); currentPort != "" {
			ports = append(ports, currentPort)
		}
		if selectedPort != "" {
			ports = append(ports, selectedPort)
		}
		ports = uniqueValues(ports)
		serialPortSelect.SetOptions(ports)

		if selectedPort != "" {
			serialPortSelect.SetSelected(selectedPort)
		} else if current.Connection.SerialPort != "" {
			serialPortSelect.SetSelected(current.Connection.SerialPort)
		}

		if len(ports) == 0 {
			settingsLogger.Info("serial ports refresh completed: no ports detected")
			status.SetText("No serial ports detected")

			return
		}
		settingsLogger.Info("serial ports refreshed", "ports_detected", len(ports))
		status.SetText("")
	}

	refreshPortsButton := widget.NewButton("Refresh", refreshPorts)
	serialPortRow := container.NewBorder(nil, nil, nil, refreshPortsButton, serialPortSelect)

	transportLabel := widget.NewLabel("Transport")
	bluetoothTestingEnabledLabel := widget.NewLabel("")
	ipHostLabel := widget.NewLabel("IP Host")
	serialPortLabel := widget.NewLabel("Serial Port")
	serialBaudLabel := widget.NewLabel("Serial Baud")

	connectionFields := container.New(layout.NewFormLayout(), append([]fyne.CanvasObject{
		transportLabel, transportSelect,
		bluetoothTestingEnabledLabel, bluetoothTestingEnabledCheck,
		ipHostLabel, hostRow,
		serialPortLabel, serialPortRow,
		serialBaudLabel, serialBaudSelect,
	}, bluetoothForm.rows...)...)

	setTransportFields := func(transport config.TransportType, bluetoothTestingEnabled bool) {
		showIP := transport == config.TransportIP
		showSerial := transport == config.TransportSerial
		showBluetooth := bluetoothAvailable(bluetoothTestingEnabled) && transport == config.TransportBluetooth

		setVisible(showIP, ipHostLabel, hostRow)
		setVisible(showSerial, serialPortLabel, serialPortRow, serialBaudLabel, serialBaudSelect)
		bluetoothForm.setVisible(showBluetooth)
	}
	showBluetoothTestingToggle := func(testingEnabled bool) {
		setVisible(testingEnabled && !dep.Platform.BluetoothEnabled, bluetoothTestingEnabledLabel, bluetoothTestingEnabledCheck)
	}
	selectTransport := func(transport config.TransportType, bluetoothTestingEnabled bool) config.TransportType {
		transportSelect.SetOptions(transportOptions(bluetoothAvailable(bluetoothTestingEnabled)))
		normalized := normalizeTransportForOptions(transport, bluetoothAvailable(bluetoothTestingEnabled))
		transportSelect.SetSelected(transportOptionFromType(normalized))

		return normalized
	}
	transportSelect.OnChanged = func(value string) {
		next := transportTypeFromOption(value)
		next = normalizeTransportForOptions(next, bluetoothAvailable(bluetoothTestingEnabledCheck.Checked))
		settingsLogger.Debug("transport changed", "selected", strings.TrimSpace(value), "transport", next)
		setTransportFields(next, bluetoothTestingEnabledCheck.Checked)
		if next == config.TransportSerial {
			refreshPorts()
		}
		if next == config.TransportBluetooth {
			status.SetText(bluetoothStatusText)

			return
		}
		status.SetText("")
	}
	bluetoothTestingEnabledCheck.OnChanged = func(enabled bool) {
		settingsLogger.Info("Bluetooth testing feature gate changed", "enabled", enabled)
		selected := transportTypeFromOption(transportSelect.Selected)
		selected = selectTransport(selected, enabled)
		setTransportFields(selected, enabled)
		if selected == config.TransportSerial {
			refreshPorts()
		}
		if selected == config.TransportBluetooth {
			status.SetText(bluetoothStatusText)

			return
		}
		status.SetText("")
	}

	showBluetoothTestingToggle(current.Connection.BluetoothTestingEnabled)
	selectedTransport := selectTransport(current.Connection.Transport, current.Connection.BluetoothTestingEnabled)
	setTransportFields(selectedTransport, current.Connection.BluetoothTestingEnabled)
	if selectedTransport == config.TransportSerial {
		refreshPorts()
	}

	applyConfigToForm := func(next config.AppConfig) {
		next.FillMissingDefaults()

		showBluetoothTestingToggle(next.Connection.BluetoothTestingEnabled)
		bluetoothTestingEnabledCheck.SetChecked(next.Connection.BluetoothTestingEnabled)
		selected := selectTransport(next.Connection.Transport, next.Connection.BluetoothTestingEnabled)
		hostEntry.SetText(next.Connection.Host)
		serialPortSelect.SetSelected(next.Connection.SerialPort)
		serialBaudSelect.SetOptions(uniqueValues(append(defaultSerialBaudOptions, strconv.Itoa(next.Connection.SerialBaud))))
		serialBaudSelect.SetSelected(strconv.Itoa(next.Connection.SerialBaud))
		bluetoothForm.load(next.Connection)
		iconPicker.SetSelected(next.UI.ApplicationIcon)

		levelSelect.SetSelected(strings.ToLower(next.Logging.Level))
		if strings.TrimSpace(levelSelect.Selected) == "" {
			levelSelect.SetSelected("info")
		}
		logToFile.SetChecked(next.Logging.LogToFile)

		autostartEnabled.SetChecked(next.UI.Autostart.Enabled)
		autostartModeSelect.SetSelected(autostartOptionFromMode(next.UI.Autostart.Mode))
		if strings.TrimSpace(autostartModeSelect.Selected) == "" {
			autostartModeSelect.SetSelected(autostartOptionNormal)
		}
		setAutostartModeEnabled(autostartEnabled.Checked)
		compactCyrillicEncoding.SetChecked(next.UI.Messaging.CompactCyrillicEncoding)

		notifyWhenFocused.SetChecked(next.UI.Notifications.NotifyWhenFocused)
		notifyIncomingMessage.SetChecked(next.UI.Notifications.Events.IncomingMessage)
		notifyNodeDiscovered.SetChecked(next.UI.Notifications.Events.NodeDiscovered)
		notifyConnectionStatus.SetChecked(next.UI.Notifications.Events.ConnectionStatus)
		notifyUpdateAvailable.SetChecked(next.UI.Notifications.Events.UpdateAvailable)
		notifyNodeWarnings.SetChecked(next.UI.Notifications.Events.NodeWarnings)
		mapShowPrecisionCircles.SetChecked(next.UI.MapDisplay.ShowPrecisionCircles)
		mapShowPrecisionCirclesOnlyOnHover.SetChecked(next.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover)
		mapLinkProviderSelect.SetSelected(mapLinkProviderLabel(next.UI.MapDisplay.MapLinkProvider))
		mqttProxy.allow.SetChecked(next.MQTT.AllowProxy)
		connectionBlink.SetChecked(next.UI.ActivityBlink.Connection)
		mqttProxy.blink.SetChecked(next.UI.ActivityBlink.MQTT)
		historyPositionLimitSelect.SetSelected(historyLimitLabel(next.Persistence.HistoryLimits.Position, config.DefaultPositionHistoryLimit))
		historyTelemetryLimitSelect.SetSelected(historyLimitLabel(next.Persistence.HistoryLimits.Telemetry, config.DefaultTelemetryHistoryLimit))
		historyIdentityLimitSelect.SetSelected(historyLimitLabel(next.Persistence.HistoryLimits.Identity, config.DefaultIdentityHistoryLimit))
		setMapHoverOnlyEnabled(next.UI.MapDisplay.ShowPrecisionCircles)

		setTransportFields(selected, next.Connection.BluetoothTestingEnabled)
		if selected == config.TransportSerial {
			refreshPorts()
		}
		if selected == config.TransportBluetooth {
			status.SetText(bluetoothStatusText)

			return
		}
		status.SetText("")
	}

	formTransport := func() config.TransportType {
		transport := transportTypeFromOption(transportSelect.Selected)

		return normalizeTransportForOptions(transport, bluetoothAvailable(bluetoothTestingEnabledCheck.Checked))
	}
	// formConfig is the saved settings with what the form shows.
	formConfig := func() (config.AppConfig, error) {
		transport := formTransport()

		baud := current.Connection.SerialBaud
		if transport == config.TransportSerial {
			var err error
			baud, err = parseSerialBaud(serialBaudSelect.Selected)
			if err != nil {
				return config.AppConfig{}, err
			}
		}
		positionHistoryLimit, err := parseHistoryLimitLabel(historyPositionLimitSelect.Selected)
		if err != nil {
			return config.AppConfig{}, err
		}
		telemetryHistoryLimit, err := parseHistoryLimitLabel(historyTelemetryLimitSelect.Selected)
		if err != nil {
			return config.AppConfig{}, err
		}
		identityHistoryLimit, err := parseHistoryLimitLabel(historyIdentityLimitSelect.Selected)
		if err != nil {
			return config.AppConfig{}, err
		}

		cfg := current
		cfg.Connection.Transport = transport
		cfg.Connection.Host = strings.TrimSpace(hostEntry.Text)
		cfg.Connection.SerialPort = strings.TrimSpace(serialPortSelect.Selected)
		cfg.Connection.SerialBaud = baud
		bluetoothForm.store(&cfg.Connection)
		cfg.Connection.BluetoothTestingEnabled = bluetoothTestingEnabledCheck.Checked
		cfg.Logging.Level = levelSelect.Selected
		cfg.Logging.LogToFile = logToFile.Checked
		cfg.UI.ApplicationIcon = iconPicker.Selected()
		cfg.UI.Autostart.Enabled = autostartEnabled.Checked
		cfg.UI.Autostart.Mode = autostartModeFromOption(autostartModeSelect.Selected)
		cfg.UI.Messaging.CompactCyrillicEncoding = compactCyrillicEncoding.Checked
		cfg.UI.Notifications.NotifyWhenFocused = notifyWhenFocused.Checked
		cfg.UI.Notifications.Events.IncomingMessage = notifyIncomingMessage.Checked
		cfg.UI.Notifications.Events.NodeDiscovered = notifyNodeDiscovered.Checked
		cfg.UI.Notifications.Events.ConnectionStatus = notifyConnectionStatus.Checked
		cfg.UI.Notifications.Events.UpdateAvailable = notifyUpdateAvailable.Checked
		cfg.UI.Notifications.Events.NodeWarnings = notifyNodeWarnings.Checked
		cfg.UI.MapDisplay.ShowPrecisionCircles = mapShowPrecisionCircles.Checked
		cfg.UI.MapDisplay.ShowPrecisionCirclesOnlyOnHover = mapShowPrecisionCirclesOnlyOnHover.Checked
		cfg.UI.MapDisplay.MapLinkProvider = parseMapLinkProviderLabel(mapLinkProviderSelect.Selected)
		cfg.MQTT.AllowProxy = mqttProxy.allow.Checked
		cfg.UI.ActivityBlink.Connection = connectionBlink.Checked
		cfg.UI.ActivityBlink.MQTT = mqttProxy.blink.Checked
		cfg.Persistence.HistoryLimits.Position = intPtr(positionHistoryLimit)
		cfg.Persistence.HistoryLimits.Telemetry = intPtr(telemetryHistoryLimit)
		cfg.Persistence.HistoryLimits.Identity = intPtr(identityHistoryLimit)

		return cfg, nil
	}
	applySavedConfigState := func(next config.AppConfig, statusText string) {
		current = next
		// The form may have been edited while the settings were being saved.
		showBluetoothTestingToggle(current.Connection.BluetoothTestingEnabled || bluetoothTestingEnabledCheck.Checked)
		if shown, err := formConfig(); err != nil || !reflect.DeepEqual(shown, current) {
			statusText += ". Later changes are not saved yet."
		}
		status.SetText(statusText)
	}
	logo := newAboutLogo(current.UI.ApplicationIcon, themeVariant, func() {
		settingsLogger.Debug("opening source URL from settings logo", "url", app.SourceURL)
		if err := openExternalURL(app.SourceURL); err != nil {
			settingsLogger.Warn("open source URL failed", "url", app.SourceURL, "error", err)
			status.SetText("Failed to open source website: " + err.Error())
		}
	})
	// applyStoredIcon puts the icon which is stored now into use. Saving can
	// fail after the config was written, so the error doesn't tell it.
	applyStoredIcon := func(saved *config.AppConfig, err error) {
		var icon config.ApplicationIcon
		switch {
		case dep.Data.CurrentConfig != nil:
			icon = dep.Data.CurrentConfig().UI.ApplicationIcon
		case err == nil || isSaveWarning(err):
			icon = saved.UI.ApplicationIcon
		default:
			return
		}
		icon = config.NormalizeApplicationIcon(icon)
		saved.UI.ApplicationIcon = icon
		current.UI.ApplicationIcon = icon
		logo.SetIcon(icon)
		if dep.Actions.OnApplicationIconChanged != nil {
			dep.Actions.OnApplicationIconChanged(icon)
		}
	}
	// notifySaved hands the stored settings to those who show them.
	notifySaved := func(cfg config.AppConfig) {
		if dep.Actions.OnMapDisplayConfigChanged != nil {
			dep.Actions.OnMapDisplayConfigChanged(cfg.UI.MapDisplay)
		}
		if dep.Actions.OnActivityBlinkChanged != nil {
			dep.Actions.OnActivityBlinkChanged(cfg.UI.ActivityBlink)
		}
	}
	showSaveResult := func(cfg config.AppConfig, err error) {
		applyStoredIcon(&cfg, err)
		if err != nil {
			// First, as it may come together with an autostart warning, which would
			// hide it.
			var logWarning *app.LoggingWarning
			if errors.As(err, &logWarning) {
				settingsLogger.Info("settings saved with warning", "warning", err.Error())
				applySavedConfigState(cfg, "Saved with warning: "+strings.ReplaceAll(err.Error(), "\n", "; "))
				notifySaved(cfg)

				return
			}

			var devWarning *app.AutostartDevBuildSkipWarning
			if errors.As(err, &devWarning) {
				settingsLogger.Info("settings saved with dev-build autostart skip", "autostart_enabled", devWarning.Enabled)
				applySavedConfigState(cfg, "Saved")
				notifySaved(cfg)

				if devWarning.Enabled {
					window := currentWindowFn()
					if window == nil {
						settingsLogger.Warn("autostart dev-build info dialog skipped: active window unavailable")
					} else {
						showInfoDialogFn(
							"Autostart in dev build",
							"Autostart entry was not rewritten because dev builds do not support autorun sync. Other settings were saved.",
							window,
						)
					}
				}

				return
			}

			var warning *app.AutostartSyncWarning
			if errors.As(err, &warning) {
				settingsLogger.Info("settings saved with warning", "warning", warning.Error())
				applySavedConfigState(cfg, "Saved with warning: "+warning.Error())
				notifySaved(cfg)

				return
			}
			settingsLogger.Warn("settings save failed", "error", err)
			status.SetText("Save failed: " + err.Error())
			// The config may have been written all the same.
			if dep.Data.CurrentConfig != nil && dep.Actions.OnActivityBlinkChanged != nil {
				current.UI.ActivityBlink = dep.Data.CurrentConfig().UI.ActivityBlink
				dep.Actions.OnActivityBlinkChanged(current.UI.ActivityBlink)
			}

			return
		}
		settingsLogger.Info("settings saved successfully", "transport", cfg.Connection.Transport)
		applySavedConfigState(cfg, "Saved")
		notifySaved(cfg)
	}

	var saveButton, revertButton, clearDBButton *widget.Button
	// setSaving locks what must not run next to a save.
	setSaving := func(saving bool) {
		if saving {
			saveButton.Disable()
			revertButton.Disable()
			clearDBButton.Disable()
			status.SetText("Saving…")

			return
		}
		saveButton.Enable()
		revertButton.Enable()
		if dep.Actions.OnClearDB != nil {
			clearDBButton.Enable()
		}
	}

	saveButton = widget.NewButton("Save", func() {
		transport := formTransport()
		settingsLogger.Info(
			"settings save requested",
			"transport", transport,
			"bluetooth_testing_enabled", bluetoothTestingEnabledCheck.Checked,
			"log_level", strings.TrimSpace(levelSelect.Selected),
			"log_to_file", logToFile.Checked,
			"autostart_enabled", autostartEnabled.Checked,
			"autostart_mode", autostartModeFromOption(autostartModeSelect.Selected),
			"compact_cyrillic_encoding", compactCyrillicEncoding.Checked,
			"notify_when_focused", notifyWhenFocused.Checked,
			"notify_incoming_message", notifyIncomingMessage.Checked,
			"notify_node_discovered", notifyNodeDiscovered.Checked,
			"notify_connection_status", notifyConnectionStatus.Checked,
			"notify_update_available", notifyUpdateAvailable.Checked,
			"map_show_precision_circles", mapShowPrecisionCircles.Checked,
			"map_show_precision_circles_only_on_hover", mapShowPrecisionCirclesOnlyOnHover.Checked,
			"mqtt_allow_proxy", mqttProxy.allow.Checked,
			"blink_connection_activity", connectionBlink.Checked,
			"blink_mqtt_activity", mqttProxy.blink.Checked,
		)

		cfg, err := formConfig()
		if err != nil {
			settingsLogger.Warn("settings save failed: invalid value", "error", err)
			status.SetText("Save failed: " + err.Error())

			return
		}

		if transport == config.TransportBluetooth && cfg.Connection.BluetoothAddress == "" {
			status.SetText("Save failed: choose a Bluetooth node first")

			return
		}

		saveConfig := func(clearDatabase bool) {
			settingsLogger.Info("applying settings", "clear_database", clearDatabase, "transport", cfg.Connection.Transport)
			if clearDatabase && dep.Actions.OnClearDB == nil {
				settingsLogger.Warn("settings save failed: database clear action unavailable")
				status.SetText("Save failed: database clear is not available")

				return
			}
			setSaving(true)
			// Closing the previous connection can take seconds.
			runAsync(func() {
				if clearDatabase {
					if err := dep.Actions.OnClearDB(); err != nil {
						settingsLogger.Warn("settings save failed: database clear failed", "error", err)
						runOnUI(func() {
							setSaving(false)
							status.SetText("Save failed: database clear failed: " + err.Error())
						})

						return
					}
					settingsLogger.Info("database cleared before transport switch")
				}
				err := dep.Actions.OnSave(cfg)
				runOnUI(func() {
					setSaving(false)
					showSaveResult(cfg, err)
				})
			})
		}

		if transport != current.Connection.Transport {
			settingsLogger.Info(
				"transport change requires confirmation",
				"from", current.Connection.Transport,
				"to", transport,
			)
			window := currentWindowFn()
			if window == nil {
				settingsLogger.Warn("settings save failed: active window unavailable for transport confirmation")
				status.SetText("Save failed: active window is unavailable")

				return
			}
			warning := "Changing transport will clear the local database before reconnecting. Continue?"
			if manuallyDisconnected(dep) {
				warning = "Changing transport will clear the local database. Continue?"
			}
			dialog.ShowConfirm(
				"Switch transport?",
				warning,
				func(ok bool) {
					if !ok {
						settingsLogger.Info("transport switch canceled by user")
						status.SetText("Save canceled")

						return
					}
					settingsLogger.Info("transport switch confirmed by user")
					saveConfig(true)
				},
				window,
			)

			return
		}

		saveConfig(false)
	})
	saveButton.Importance = widget.HighImportance

	revertButton = widget.NewButton("Revert", func() {
		settingsLogger.Info("settings revert requested")
		applyConfigToForm(current)
		status.SetText("Unsaved changes reverted")
	})

	clearDBButton = widget.NewButton("Clear database", func() {
		settingsLogger.Info("clear database requested from settings UI")
		if dep.Actions.OnClearDB == nil {
			settingsLogger.Warn("clear database unavailable: action is not configured")
			status.SetText("Database clear is not available")

			return
		}
		if err := dep.Actions.OnClearDB(); err != nil {
			settingsLogger.Warn("database clear failed", "error", err)
			status.SetText("Database clear failed: " + err.Error())

			return
		}
		settingsLogger.Info("database cleared from settings UI")
		status.SetText("Database cleared")
	})
	if dep.Actions.OnClearDB == nil {
		clearDBButton.Disable()
	}

	clearCacheButton := widget.NewButton("Clear cache", func() {
		settingsLogger.Info("clear cache requested from settings UI")
		if dep.Actions.OnClearCache == nil {
			settingsLogger.Warn("clear cache unavailable: action is not configured")
			status.SetText("Cache clear is not available")

			return
		}
		if err := dep.Actions.OnClearCache(); err != nil {
			settingsLogger.Warn("cache clear failed", "error", err)
			status.SetText("Cache clear failed: " + err.Error())

			return
		}
		settingsLogger.Info("cache cleared from settings UI")
		status.SetText("Cache cleared")
	})
	if dep.Actions.OnClearCache == nil {
		clearCacheButton.Disable()
	}

	loggingForm := widget.NewForm(
		widget.NewFormItem("Log Level", levelSelect),
		widget.NewFormItem("Log to file", logToFile),
	)
	startupForm := widget.NewForm(
		widget.NewFormItem("Run on system startup", autostartEnabled),
		widget.NewFormItem("Startup mode", autostartModeSelect),
	)
	compactCyrillicEncodingHelp := widget.NewLabel(
		"Replaces safe Cyrillic homoglyphs with ASCII before sending to reduce UTF-8 message size. Disabled by default.",
	)
	compactCyrillicEncodingHelp.Wrapping = fyne.TextWrapWord
	compactCyrillicEncodingWarning := widget.NewLabel(
		"Warning: this intentionally creates mixed-script text, which can make copy/paste, search, exact comparison, moderation, and debugging confusing.",
	)
	compactCyrillicEncodingWarning.Wrapping = fyne.TextWrapWord
	messagingContent := container.NewVBox(
		compactCyrillicEncoding,
		compactCyrillicEncodingHelp,
		compactCyrillicEncodingWarning,
	)
	notificationsContent := container.NewVBox(
		notifyWhenFocused,
		notifyIncomingMessage,
		notifyNodeDiscovered,
		notifyConnectionStatus,
		notifyUpdateAvailable,
		notifyNodeWarnings,
	)
	mapForm := widget.NewForm(widget.NewFormItem("Open map links in", mapLinkProviderSelect))
	mapContent := container.NewVBox(
		mapShowPrecisionCircles,
		container.NewPadded(mapShowPrecisionCirclesOnlyOnHover),
		mapForm,
	)
	historyForm := widget.NewForm(
		widget.NewFormItem("Position history rows", historyPositionLimitSelect),
		widget.NewFormItem("Telemetry history rows", historyTelemetryLimitSelect),
		widget.NewFormItem("Identity history rows", historyIdentityLimitSelect),
	)
	historyHelp := widget.NewLabel("Limits are per node and per table. Unlimited means history is not capped.")
	historyHelp.Wrapping = fyne.TextWrapWord
	historyContent := container.NewVBox(historyForm, historyHelp)

	connectionBlock := newSurfaceCard("Connection", container.NewVBox(
		connStatus,
		connectionFields,
		connectionBlink,
	))
	iconHelp := widget.NewLabel(
		"Changes the icon in About and the system tray. Window icons depend on your desktop.",
	)
	iconHelp.Wrapping = fyne.TextWrapWord
	iconBlock := newSurfaceCard("Application icon", container.NewVBox(iconPicker, iconHelp))
	startupBlock := newSurfaceCard("Startup", startupForm)
	messagingBlock := newSurfaceCard("Messaging", messagingContent)
	notificationsBlock := newSurfaceCard("Notifications", notificationsContent)
	mapBlock := newSurfaceCard("Map", mapContent)
	historyBlock := newSurfaceCard("History", historyContent)
	loggingBlock := newSurfaceCard("Logging", loggingForm)
	maintenanceBlock := newSurfaceCard("Maintenance", container.NewGridWithColumns(2,
		clearDBButton,
		clearCacheButton,
	))

	sourceLink := newSafeHyperlink("Source", app.SourceURL, status)
	meshtasticLink := newSafeHyperlink("Meshtastic", app.MeshtasticURL, status)
	poweredByRow := container.NewHBox(
		widget.NewLabel("Powered by "),
		meshtasticLink,
	)
	versionBlock := newSurfaceCard("", container.NewVBox(
		container.NewHBox(logo, layout.NewSpacer()),
		widget.NewLabel("Version: "+app.BuildVersionWithDate()),
		sourceLink,
		poweredByRow,
	))

	generalTab := newSettingsSubTabPage(dep.tooltips, iconBlock, startupBlock, messagingBlock)
	connectionTab := newSettingsSubTabPage(dep.tooltips, connectionBlock)
	mapTab := newSettingsSubTabPage(dep.tooltips, mapBlock)
	mqttTab := newSettingsSubTabPage(dep.tooltips, mqttProxy.content)
	historyTab := newSettingsSubTabPage(dep.tooltips, historyBlock)
	notificationsTab := newSettingsSubTabPage(dep.tooltips, notificationsBlock)
	maintenanceTab := newSettingsSubTabPage(dep.tooltips, loggingBlock, maintenanceBlock)
	aboutTab := newSettingsSubTabPage(dep.tooltips, versionBlock)

	subTabs := container.NewAppTabs(
		container.NewTabItem("General", generalTab),
		container.NewTabItem("Connection", connectionTab),
		container.NewTabItem("Map", mapTab),
		container.NewTabItem("MQTT", mqttTab),
		container.NewTabItem("History", historyTab),
		container.NewTabItem("Notifications", notificationsTab),
		container.NewTabItem("Maintenance", maintenanceTab),
		container.NewTabItem("About", aboutTab),
	)
	subTabs.SetTabLocation(container.TabLocationTop)

	buttonRow := container.NewGridWithColumns(2, saveButton, revertButton)
	bottomBar := container.NewVBox(
		widget.NewSeparator(),
		container.NewPadded(status),
		container.NewPadded(buttonRow),
	)

	tab := &settingsTabWidget{
		content: container.NewBorder(nil, bottomBar, nil, nil, subTabs),
		applyThemeVariant: func(variant fyne.ThemeVariant) {
			iconPicker.ApplyTheme(variant)
			logo.ApplyTheme(variant)
		},
	}
	tab.ExtendBaseWidget(tab)

	return tab
}

func newSettingsSubTabPage(tooltips *widgets.HoverTooltipManager, content ...fyne.CanvasObject) fyne.CanvasObject {
	page := container.NewVBox(content...)

	return newTooltipScroll(tooltips, container.NewPadded(page))
}

// isSaveWarning reports an error of a save which has stored the settings.
func isSaveWarning(err error) bool {
	var logWarning *app.LoggingWarning
	var devWarning *app.AutostartDevBuildSkipWarning
	var warning *app.AutostartSyncWarning

	return errors.As(err, &logWarning) || errors.As(err, &devWarning) || errors.As(err, &warning)
}

func historyLimitOptionLabels() []string {
	return []string{"10", "50", "100", "250", "500", "1000", "Unlimited"}
}

func parseHistoryLimitLabel(label string) (int, error) {
	trimmed := strings.TrimSpace(label)
	if strings.EqualFold(trimmed, "unlimited") {
		return 0, nil
	}
	value, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, fmt.Errorf("invalid history limit value %q", trimmed)
	}
	switch value {
	case 10, 50, 100, 250, 500, 1000:
		return value, nil
	default:
		return 0, fmt.Errorf("unsupported history limit value %d", value)
	}
}

func historyLimitLabel(limit *int, fallback int) string {
	if limit == nil {
		return strconv.Itoa(fallback)
	}
	if *limit == 0 {
		return "Unlimited"
	}

	return strconv.Itoa(*limit)
}

func intPtr(v int) *int {
	value := v

	return &value
}

func setVisible(visible bool, objects ...fyne.CanvasObject) {
	for _, object := range objects {
		if visible {
			object.Show()

			continue
		}
		object.Hide()
	}
}

func uniqueValues(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		unique = append(unique, trimmed)
	}

	return unique
}

func currentWindow() fyne.Window {
	currentApp := fyne.CurrentApp()
	if currentApp == nil || currentApp.Driver() == nil {
		return nil
	}
	windows := currentApp.Driver().AllWindows()
	if len(windows) == 0 {
		return nil
	}

	return windows[0]
}

func transportOptions(bluetoothAvailable bool) []string {
	options := []string{
		transportOptionIP,
		transportOptionSerial,
	}
	if bluetoothAvailable {
		options = append(options, transportOptionBluetooth)
	}

	return options
}

func normalizeTransportForOptions(transport config.TransportType, bluetoothAvailable bool) config.TransportType {
	switch transport {
	case config.TransportIP, config.TransportSerial:
		return transport
	case config.TransportBluetooth:
		if bluetoothAvailable {
			return transport
		}
	}

	return config.TransportIP
}

func transportOptionFromType(transport config.TransportType) string {
	switch transport {
	case config.TransportIP:
		return transportOptionIP
	case config.TransportSerial:
		return transportOptionSerial
	case config.TransportBluetooth:
		return transportOptionBluetooth
	default:
		return transportOptionIP
	}
}

func transportTypeFromOption(value string) config.TransportType {
	switch strings.TrimSpace(value) {
	case transportOptionIP:
		return config.TransportIP
	case transportOptionSerial:
		return config.TransportSerial
	case transportOptionBluetooth:
		return config.TransportBluetooth
	default:
		return config.TransportIP
	}
}

func autostartOptionFromMode(mode config.AutostartMode) string {
	switch mode {
	case config.AutostartModeBackground:
		return autostartOptionTray
	default:
		return autostartOptionNormal
	}
}

func autostartModeFromOption(value string) config.AutostartMode {
	switch strings.TrimSpace(value) {
	case autostartOptionTray:
		return config.AutostartModeBackground
	default:
		return config.AutostartModeNormal
	}
}

func parseSerialBaud(value string) (int, error) {
	baud, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid serial baud %q", value)
	}
	if baud <= 0 {
		return 0, fmt.Errorf("serial baud must be positive")
	}

	return baud, nil
}
