package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	updates "github.com/skobkin/go4updates"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
)

type mainView struct {
	left                *fyne.Container
	right               *fyne.Container // rightStack above the progress strip
	rightStack          *fyne.Container
	sidebar             sidebarLayout
	applyMapTheme       func(fyne.ThemeVariant)
	updateIndicator     *updateIndicator
	connStatusPresenter *connectionStatusPresenter
	connectionPause     *connectionPauseNotice
	connectionProgress  *connectionProgressStrip
	sendGate            *channelSendGate
}

// content returns the root object of the main window.
func (v mainView) content() fyne.CanvasObject {
	return container.NewBorder(nil, nil, v.left, nil, v.right)
}

func buildMainView(
	dep RuntimeDependencies,
	window fyne.Window,
	initialVariant fyne.ThemeVariant,
	initialStatus busmsg.ConnectionStatus,
	selfUpdate fyneupdate.SelfUpdate,
) mainView {
	settingsConnStatus := widget.NewLabel("")
	settingsConnStatus.Truncation = fyne.TextTruncateEllipsis
	connectionPause := newConnectionPauseNotice(dep)
	dmOpenRequests := make(chan string, 8)
	switchToChats := func() {}
	openNodeSettings := func() {}
	openDMChat := func(chatKey string) {
		select {
		case dmOpenRequests <- chatKey:
		default:
			appLogger.Warn("dropping direct message open request: queue is full", "chat_key", chatKey)
		}
	}

	var savedChat string
	var savedChatRevision uint64
	if dep.Data.LastSelectedChat != nil {
		savedChat, savedChatRevision = dep.Data.LastSelectedChat()
	}
	sendGate := newChannelSendGate(dep, initialStatus)
	chatsTab := newChatsTab(
		window,
		dep.Data.ChatStore,
		dep.Actions.Sender,
		resolveNodeDisplayName(dep.Data.NodeStore),
		resolveRelayNodeDisplayNames(dep.Data.NodeStore),
		dep.Data.LocalNodeID,
		dep.Data.Bus,
		savedChat,
		savedChatRevision,
		dmOpenRequests,
		dep.Actions.OnChatSelected,
		dep.Actions.OnDeleteChat,
		func(chat domain.Chat, revision uint64) {
			handleChannelShareAction(window, dep, chat, revision)
		},
		func() bool {
			if dep.Data.CurrentConfig != nil {
				return dep.Data.CurrentConfig().UI.Messaging.CompactCyrillicEncoding
			}

			return dep.Data.Config.UI.Messaging.CompactCyrillicEncoding
		},
		sendGate,
	)
	// Read on each use: the switches are only set once the sidebar exists.
	nodeNav := func() nodeNavigation {
		return nodeNavigation{
			switchToChats:    switchToChats,
			openDMChat:       openDMChat,
			openNodeSettings: openNodeSettings,
		}
	}
	localNodeID := func() string { return currentLocalNodeID(dep) }
	nodesTab := newNodesTabWithActions(dep.Data.NodeStore, dep.Data.Bus, localNodeID, NodesTabActions{
		OnOpen: func(nodeID string) {
			dispatchNodeAction(window, dep, nodeNav(), nodeID, NodeActionInfo)
		},
		OnMenu: func(nodeID string, position fyne.Position) {
			showNodeContextMenu(window, dep, nodeNav(), nodeID, position)
		},
	})
	mapTab := newMapTab(
		dep.Data.NodeStore,
		dep.Data.Bus,
		dep.Data.LocalNodeID,
		dep.Data.Paths,
		dep.Data.Config.UI.MapViewport,
		dep.Data.Config.UI.MapDisplay,
		initialVariant,
		dep.Actions.OnMapViewportChanged,
	)
	applyMapTheme := func(fyne.ThemeVariant) {}
	if mapWidget, ok := mapTab.(*mapTabWidget); ok {
		applyMapTheme = mapWidget.applyThemeVariant
		dep.Actions.OnMapDisplayConfigChanged = mapWidget.applyMapDisplayConfig
	}
	nodeSettingsTab := newNodeTabWithOnShow(dep)
	settingsTab := newSettingsTab(dep, connectionPause.withButton(settingsConnStatus))

	tabContent := map[string]fyne.CanvasObject{
		"Chats": chatsTab,
		"Nodes": nodesTab,
		"Map":   mapTab,
		"Node":  nodeSettingsTab,
		"App":   settingsTab,
	}
	order := []string{"Chats", "Nodes", "Map", "Node", "App"}
	tabIcons := map[string]resources.UIIcon{
		"Chats": resources.UIIconChats,
		"Nodes": resources.UIIconNodes,
		"Map":   resources.UIIconMap,
		"Node":  resources.UIIconNodeSettings,
		"App":   resources.UIIconAppSettings,
	}

	updateIndicator := newUpdateIndicator(
		initialVariant,
		false,
		func(snapshot updates.Result) {
			showUpdateDialog(window, snapshot, selfUpdate)
		},
	)
	connStatusPresenter := newConnectionStatusPresenter(
		window,
		settingsConnStatus,
		initialStatus,
		initialVariant,
		func() string {
			return localNodeDisplayName(dep.Data.LocalNodeSnapshot)
		},
	)
	sidebar := buildSidebarLayout(
		initialVariant,
		tabContent,
		order,
		tabIcons,
		updateIndicator.Button(),
		connStatusPresenter.SidebarIcon(),
	)
	switchToChats = func() {
		sidebar.SwitchTab("Chats")
	}
	openNodeSettings = func() {
		selectNodeOverviewTab(nodeSettingsTab)
		sidebar.SwitchTab("Node")
		// The hidden Nodes list would keep taking keys.
		window.Canvas().Unfocus()
	}

	connectionProgress := newConnectionProgressStrip()
	right := container.NewBorder(nil, connectionProgress.object, nil, nil, sidebar.rightStack)
	connectionProgress.onVisibilityChange = right.Refresh
	download := currentDownloadStatus(dep)
	connStatusPresenter.SetDownload(download, initialVariant)
	connectionProgress.SetConnection(initialStatus)
	connectionProgress.SetDownload(download)

	return mainView{
		left:                sidebar.left,
		right:               right,
		rightStack:          sidebar.rightStack,
		sidebar:             sidebar,
		applyMapTheme:       applyMapTheme,
		updateIndicator:     updateIndicator,
		connStatusPresenter: connStatusPresenter,
		connectionPause:     connectionPause,
		connectionProgress:  connectionProgress,
		sendGate:            sendGate,
	}
}
