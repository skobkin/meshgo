package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"

	"github.com/skobkin/meshgo/internal/bus"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func newNodeTab(dep RuntimeDependencies) fyne.CanvasObject {
	return newNodeTabWithOnShow(dep)
}

// selectNodeOverviewTab brings the node settings back to their first tab. It
// loads nothing, unlike selecting the configuration tabs.
func selectNodeOverviewTab(tab fyne.CanvasObject) {
	if tabs, ok := tab.(*container.AppTabs); ok {
		tabs.SelectIndex(0)
	}
}

func newNodeTabWithOnShow(dep RuntimeDependencies) fyne.CanvasObject {
	nodeSettingsTabLogger.Info("building node settings tab")
	saveGate := &nodeSettingsSaveGate{}
	gates := &nodePageGates{dep: dep}
	// The User page waits by itself.
	waits := waitForNodeSettingsLoad(dep)
	loraPage, onLoRaTabOpened := waits(newNodeLoRaSettingsPage(dep, saveGate))
	loraTab := container.NewTabItem("LoRa", loraPage)
	channelsPage, onChannelsTabOpened := waits(newNodeChannelsSettingsPage(dep, saveGate))
	channelsTab := container.NewTabItem("Channels", channelsPage)
	securityPage, onSecurityTabOpened := waits(newNodeSecuritySettingsPage(dep, saveGate))
	securityTab := container.NewTabItem("Security", securityPage)
	userPage, onUserTabOpened := newNodeUserSettingsPage(dep, saveGate)
	userTab := container.NewTabItem("User", userPage)
	devicePage, onDeviceTabOpened := waits(newNodeDeviceSettingsPage(dep, saveGate))
	deviceTab := container.NewTabItem("Device", devicePage)
	positionPage, onPositionTabOpened := waits(newNodePositionSettingsPage(dep, saveGate))
	positionTab := container.NewTabItem("Position", positionPage)
	powerPage, onPowerTabOpened := waits(newNodePowerSettingsPage(dep, saveGate))
	powerTab := container.NewTabItem("Power", powerPage)
	displayPage, onDisplayTabOpened := waits(newNodeDisplaySettingsPage(dep, saveGate))
	displayTab := container.NewTabItem("Display", displayPage)
	bluetoothPage, onBluetoothTabOpened := gates.wrap(nodeBluetoothRequirement)(waits(newNodeBluetoothSettingsPage(dep, saveGate)))
	bluetoothTab := container.NewTabItem("Bluetooth", bluetoothPage)
	networkPage, onNetworkTabOpened := gates.wrap(nodeNetworkRequirement)(waits(newNodeNetworkSettingsPage(dep, saveGate)))
	networkTab := container.NewTabItem("Network", networkPage)
	mqttPage, onMQTTTabOpened := gates.wrap(nodeModuleRequirement("mqtt", generated.ExcludedModules_MQTT_CONFIG))(
		waits(newNodeMQTTSettingsPage(dep, saveGate)))
	mqttTab := container.NewTabItem("MQTT", mqttPage)
	serialPage, onSerialTabOpened := gates.wrap(nodeModuleRequirement("serial", generated.ExcludedModules_SERIAL_CONFIG))(
		waits(newNodeSerialSettingsPage(dep, saveGate)))
	serialTab := container.NewTabItem("Serial", serialPage)
	externalNotificationPage, onExternalNotificationTabOpened := gates.wrap(nodeModuleRequirement("external_notification", generated.ExcludedModules_EXTNOTIF_CONFIG))(
		waits(newNodeExternalNotificationSettingsPage(dep, saveGate)))
	externalNotificationTab := container.NewTabItem("External notification", externalNotificationPage)
	storeForwardPage, onStoreForwardTabOpened := gates.wrap(nodeModuleRequirement("store_forward", generated.ExcludedModules_STOREFORWARD_CONFIG))(
		waits(newNodeStoreForwardSettingsPage(dep, saveGate)))
	storeForwardTab := container.NewTabItem("Store & Forward", storeForwardPage)
	rangeTestPage, onRangeTestTabOpened := gates.wrap(nodeModuleRequirement("range_test", generated.ExcludedModules_RANGETEST_CONFIG))(
		waits(newNodeRangeTestSettingsPage(dep, saveGate)))
	rangeTestTab := container.NewTabItem("Range test", rangeTestPage)
	telemetryPage, onTelemetryTabOpened := gates.wrap(nodeModuleRequirement("telemetry", generated.ExcludedModules_TELEMETRY_CONFIG))(
		waits(newNodeTelemetrySettingsPage(dep, saveGate)))
	telemetryTab := container.NewTabItem("Telemetry", telemetryPage)
	cannedMessagePage, onCannedMessageTabOpened := gates.wrap(nodeModuleRequirement("canned_message", generated.ExcludedModules_CANNEDMSG_CONFIG))(
		waits(newNodeCannedMessageSettingsPage(dep, saveGate)))
	cannedMessageTab := container.NewTabItem("Canned Message", cannedMessagePage)
	audioPage, onAudioTabOpened := gates.wrap(nodeModuleRequirement("audio", generated.ExcludedModules_AUDIO_CONFIG))(
		waits(newNodeAudioSettingsPage(dep, saveGate)))
	audioTab := container.NewTabItem("Audio", audioPage)
	remoteHardwarePage, onRemoteHardwareTabOpened := gates.wrap(nodeModuleRequirement("remote_hardware", generated.ExcludedModules_REMOTEHARDWARE_CONFIG))(
		waits(newNodeRemoteHardwareSettingsPage(dep, saveGate)))
	remoteHardwareTab := container.NewTabItem("Remote Hardware", remoteHardwarePage)
	neighborInfoPage, onNeighborInfoTabOpened := gates.wrap(nodeModuleRequirement("neighbor_info", generated.ExcludedModules_NEIGHBORINFO_CONFIG))(
		waits(newNodeNeighborInfoSettingsPage(dep, saveGate)))
	neighborInfoTab := container.NewTabItem("Neighbor Info", neighborInfoPage)
	ambientLightingPage, onAmbientLightingTabOpened := gates.wrap(nodeModuleRequirement("ambient_lighting", generated.ExcludedModules_AMBIENTLIGHTING_CONFIG))(
		waits(newNodeAmbientLightingSettingsPage(dep, saveGate)))
	ambientLightingTab := container.NewTabItem("Ambient Lighting", ambientLightingPage)
	detectionSensorPage, onDetectionSensorTabOpened := gates.wrap(nodeModuleRequirement("detection_sensor", generated.ExcludedModules_DETECTIONSENSOR_CONFIG))(
		waits(newNodeDetectionSensorSettingsPage(dep, saveGate)))
	detectionSensorTab := container.NewTabItem("Detection Sensor", detectionSensorPage)
	paxcounterPage, onPaxcounterTabOpened := gates.wrap(nodeModuleRequirement("paxcounter", generated.ExcludedModules_PAXCOUNTER_CONFIG))(
		waits(newNodePaxcounterSettingsPage(dep, saveGate)))
	paxcounterTab := container.NewTabItem("Paxcounter", paxcounterPage)
	statusMessagePage, onStatusMessageTabOpened := gates.wrap(nodeModuleRequirement("statusmessage", generated.ExcludedModules_STATUSMESSAGE_CONFIG))(
		waits(newNodeStatusMessageSettingsPage(dep, saveGate)))
	statusMessageTab := container.NewTabItem("Status Message", statusMessagePage)
	takPage, onTAKTabOpened := gates.wrap(nodeTAKRequirement)(waits(newNodeTAKSettingsPage(dep, saveGate)))
	takTab := container.NewTabItem("TAK", takPage)

	radioTabs := container.NewAppTabs(
		loraTab,
		channelsTab,
		securityTab,
	)
	radioTabs.SetTabLocation(container.TabLocationTop)
	openSelectedRadioTab := func() {
		switch radioTabs.Selected() {
		case loraTab:
			if onLoRaTabOpened != nil {
				onLoRaTabOpened()
			}
		case channelsTab:
			if onChannelsTabOpened != nil {
				onChannelsTabOpened()
			}
		case securityTab:
			if onSecurityTabOpened != nil {
				onSecurityTabOpened()
			}
		}
	}
	radioTabs.OnSelected = func(_ *container.TabItem) { openSelectedRadioTab() }

	deviceTabs := container.NewAppTabs(
		userTab,
		deviceTab,
		positionTab,
		powerTab,
		networkTab,
		displayTab,
		bluetoothTab,
	)
	deviceTabs.SetTabLocation(container.TabLocationTop)
	openSelectedDeviceTab := func() {
		switch deviceTabs.Selected() {
		case userTab:
			if onUserTabOpened != nil {
				onUserTabOpened()
			}
		case deviceTab:
			if onDeviceTabOpened != nil {
				onDeviceTabOpened()
			}
		case positionTab:
			if onPositionTabOpened != nil {
				onPositionTabOpened()
			}
		case powerTab:
			if onPowerTabOpened != nil {
				onPowerTabOpened()
			}
		case networkTab:
			if onNetworkTabOpened != nil {
				onNetworkTabOpened()
			}
		case displayTab:
			if onDisplayTabOpened != nil {
				onDisplayTabOpened()
			}
		case bluetoothTab:
			if onBluetoothTabOpened != nil {
				onBluetoothTabOpened()
			}
		}
	}
	deviceTabs.OnSelected = func(_ *container.TabItem) { openSelectedDeviceTab() }

	moduleTabs := container.NewAppTabs(
		mqttTab,
		serialTab,
		externalNotificationTab,
		storeForwardTab,
		rangeTestTab,
		telemetryTab,
		cannedMessageTab,
		audioTab,
		remoteHardwareTab,
		neighborInfoTab,
		ambientLightingTab,
		detectionSensorTab,
		paxcounterTab,
		statusMessageTab,
		takTab,
	)
	moduleTabs.SetTabLocation(container.TabLocationTop)
	openSelectedModuleTab := func() {
		switch moduleTabs.Selected() {
		case mqttTab:
			if onMQTTTabOpened != nil {
				onMQTTTabOpened()
			}
		case serialTab:
			if onSerialTabOpened != nil {
				onSerialTabOpened()
			}
		case externalNotificationTab:
			if onExternalNotificationTabOpened != nil {
				onExternalNotificationTabOpened()
			}
		case storeForwardTab:
			if onStoreForwardTabOpened != nil {
				onStoreForwardTabOpened()
			}
		case rangeTestTab:
			if onRangeTestTabOpened != nil {
				onRangeTestTabOpened()
			}
		case telemetryTab:
			if onTelemetryTabOpened != nil {
				onTelemetryTabOpened()
			}
		case cannedMessageTab:
			if onCannedMessageTabOpened != nil {
				onCannedMessageTabOpened()
			}
		case audioTab:
			if onAudioTabOpened != nil {
				onAudioTabOpened()
			}
		case remoteHardwareTab:
			if onRemoteHardwareTabOpened != nil {
				onRemoteHardwareTabOpened()
			}
		case neighborInfoTab:
			if onNeighborInfoTabOpened != nil {
				onNeighborInfoTabOpened()
			}
		case ambientLightingTab:
			if onAmbientLightingTabOpened != nil {
				onAmbientLightingTabOpened()
			}
		case detectionSensorTab:
			if onDetectionSensorTabOpened != nil {
				onDetectionSensorTabOpened()
			}
		case paxcounterTab:
			if onPaxcounterTabOpened != nil {
				onPaxcounterTabOpened()
			}
		case statusMessageTab:
			if onStatusMessageTabOpened != nil {
				onStatusMessageTabOpened()
			}
		case takTab:
			if onTAKTabOpened != nil {
				onTAKTabOpened()
			}
		}
	}
	moduleTabs.OnSelected = func(_ *container.TabItem) { openSelectedModuleTab() }

	importExportTab := newNodeImportExportPage(dep)
	maintenanceTab := newNodeMaintenancePage(dep)

	overviewTopTab := container.NewTabItem("Node overview", newNodeOverviewSettingsPage(dep))
	radioConfigTab := container.NewTabItem("Radio configuration", radioTabs)
	deviceConfigTab := container.NewTabItem("Device configuration", deviceTabs)
	moduleConfigTab := container.NewTabItem("Module configuration", moduleTabs)
	importExportTopTab := container.NewTabItem("Import/Export", importExportTab)
	maintenanceTopTab := container.NewTabItem("Maintenance", maintenanceTab)
	topTabs := container.NewAppTabs(
		overviewTopTab,
		radioConfigTab,
		deviceConfigTab,
		moduleConfigTab,
		importExportTopTab,
		maintenanceTopTab,
	)
	topTabs.SetTabLocation(container.TabLocationTop)
	topTabs.OnSelected = func(_ *container.TabItem) {
		switch topTabs.Selected() {
		case radioConfigTab:
			openSelectedRadioTab()
		case deviceConfigTab:
			openSelectedDeviceTab()
		case moduleConfigTab:
			openSelectedModuleTab()
		}
	}

	// A shown page may become usable, or the node ready to answer it.
	openShownPage := func() {
		switch topTabs.Selected() {
		case radioConfigTab:
			openSelectedRadioTab()
		case deviceConfigTab:
			if deviceTabs.Selected() != userTab {
				openSelectedDeviceTab()
			}
		case moduleConfigTab:
			openSelectedModuleTab()
		}
	}
	watchNodeCapabilities(dep, func() {
		gates.refresh()
		openShownPage()
	})
	listenChangesOn(dep.Data.Bus, bus.TopicDownloadStatus, scheduleOnUI, openShownPage)

	// For a change between building the pages and subscribing.
	gates.refresh()

	return topTabs
}
