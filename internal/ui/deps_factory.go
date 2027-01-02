package ui

import (
	"log/slog"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/landiscovery"
	"github.com/skobkin/meshgo/internal/platform"
)

func BuildRuntimeDependencies(rt *meshapp.Runtime, launch LaunchOptions, onQuit func()) RuntimeDependencies {
	systemActions := platform.NewSystemActions()
	dep := RuntimeDependencies{
		Launch: launch,
		Actions: ActionDependencies{
			OnQuit: onQuit,
		},
		Platform: PlatformDependencies{
			BluetoothEnabled:      bluetoothEnabled,
			OpenBluetoothSettings: systemActions.OpenBluetoothSettings,
		},
	}

	if rt == nil {
		return dep
	}

	dep.Data = DataDependencies{
		Config:            rt.CurrentConfig(),
		Paths:             rt.Core.Paths,
		ChatStore:         rt.Domain.ChatStore,
		NodeStore:         rt.Domain.NodeStore,
		NodeLinkStore:     rt.Domain.NodeLinkStore,
		Bus:               rt.Domain.Bus,
		LastSelectedChat:  rt.SelectedChat,
		LocalNodeID:       rt.LocalNodeID,
		LocalNodeSnapshot: rt.LocalNodeSnapshot,
		CurrentConnStatus: rt.CurrentConnStatus,
		CurrentConfig:     rt.CurrentConfig,
	}

	// A nil collector must stay a nil interface.
	if rt.Domain.Notices != nil {
		dep.Data.FirmwareNotices = rt.Domain.Notices
	}
	if rt.Connectivity.MQTTProxy != nil {
		dep.Data.CurrentMQTTProxyStatus = rt.Connectivity.MQTTProxy.Status
	}

	dep.Platform = PlatformDependencies{
		BluetoothEnabled:      bluetoothEnabled,
		BluetoothScanner:      newPlatformBluetoothScanner(),
		ListBluetoothAdapters: listBluetoothAdapters,
		OpenBluetoothSettings: systemActions.OpenBluetoothSettings,
		ScanLAN:               landiscovery.Scan,
	}

	dep.Actions.OnSave = rt.SaveAndApplyConfig
	dep.Actions.OnRetryConnection = rt.RetryConnection
	dep.Actions.OnDisconnect = rt.DisconnectNode
	if rt.Connectivity.ConnectionTransport != nil {
		dep.Actions.SetBluetoothPrompter = rt.Connectivity.ConnectionTransport.BluetoothPrompts().SetPrompter
	}
	dep.Actions.OnChatSelected = rt.RememberSelectedChat
	dep.Actions.OnDeleteChat = rt.DeleteChat
	dep.Actions.OnMapViewportChanged = rt.RememberMapViewport
	dep.Actions.OnMapLayersChanged = rt.RememberMapLayers
	dep.Actions.OnClearDB = rt.ClearDatabase
	dep.Actions.OnClearCache = rt.ClearCache
	dep.Actions.OnStartUpdateChecker = rt.StartUpdateChecker

	if rt.Domain.Capabilities != nil {
		dep.Data.CurrentNodeCapabilities = rt.Domain.Capabilities.Current
	}

	if rt.Connectivity.Radio != nil {
		dep.Actions.Sender = rt.Connectivity.Radio
		dep.Data.CurrentDownloadStatus = rt.Connectivity.Radio.DownloadStatus
		dep.Data.CurrentNodeIdentity = rt.Connectivity.Radio.NodeIdentity
		var overviewLoggerArg = (*slog.Logger)(nil)
		if rt.Core.LogManager != nil {
			overviewLoggerArg = rt.Core.LogManager.Logger("ui.node_overview")
		}
		dep.Actions.NodeOverview = meshapp.NewNodeOverviewService(
			rt.Connectivity.Radio,
			rt.Domain.NodeStore,
			rt.Persistence.NodeTelemetryRepo,
			rt.Persistence.NodePositionRepo,
			rt.Persistence.NodeIdentityHistory,
			rt.CurrentConnStatus,
			overviewLoggerArg,
		)
		dep.Actions.NodeFavorite = meshapp.NewNodeFavoriteService(
			rt.Connectivity.Radio,
			rt.Domain.NodeStore,
			rt.Domain.Bus,
			rt.LocalNodeID,
			rt.CurrentConnStatus,
			overviewLoggerArg,
		)
		var settingsLoggerArg = (*slog.Logger)(nil)
		if rt.Core.LogManager != nil {
			settingsLoggerArg = rt.Core.LogManager.Logger("ui.node_settings")
		}
		nodeSettings := meshapp.NewNodeSettingsService(
			rt.Domain.Bus,
			rt.Connectivity.Radio,
			rt.CurrentConnStatus,
			settingsLoggerArg,
		)
		nodeSettings.TrackCapabilities(rt.Domain.Capabilities)
		nodeSettings.TrackPosition(rt.Domain.LocalPosition)
		if rt.Ctx != nil && rt.Domain.Bus != nil {
			nodeSettings.Start(rt.Ctx)
		}
		dep.Actions.NodeSettings = nodeSettings
	}
	// A nil service must stay a nil interface.
	if rt.Connectivity.Waypoints != nil {
		dep.Actions.Waypoints = rt.Connectivity.Waypoints
	}
	if rt.Connectivity.Traceroute != nil {
		dep.Actions.Traceroute = rt.Connectivity.Traceroute
	}

	return dep
}
