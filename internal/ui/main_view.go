package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	updates "github.com/skobkin/go4updates"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type mainView struct {
	root                fyne.CanvasObject
	header              *windowHeader
	left                *fyne.Container
	rightStack          *fyne.Container
	sidebar             sidebarLayout
	applyMapTheme       func(fyne.ThemeVariant)
	updateIndicator     *updateIndicator
	connStatusPresenter *connectionStatusPresenter
	connectionPause     *connectionPauseNotice
	sendGate            *channelSendGate
}

// mount puts the view into the window. The window's own padding is off, so that
// the header and the sidebar reach its edges.
func (v mainView) mount(window fyne.Window) {
	window.SetPadded(false)
	window.SetContent(v.root)
}

// windowLayout puts the header above the sidebar and the tabs, in this order,
// without the gaps of a border layout. The tabs keep the padding which the
// window had.
type windowLayout struct{}

func (windowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	header, sidebar, tabs := objects[0].MinSize(), objects[1].MinSize(), objects[2].MinSize()
	pad := 2 * theme.Padding()

	return fyne.NewSize(
		max(header.Width, sidebar.Width+tabs.Width+pad),
		header.Height+max(sidebar.Height, tabs.Height+pad),
	)
}

func (windowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	header, sidebar, tabs := objects[0], objects[1], objects[2]
	top, left, pad := header.MinSize().Height, sidebar.MinSize().Width, theme.Padding()

	header.Resize(fyne.NewSize(size.Width, top))
	header.Move(fyne.NewPos(0, 0))
	sidebar.Resize(fyne.NewSize(left, size.Height-top))
	sidebar.Move(fyne.NewPos(0, top))
	tabs.Resize(fyne.NewSize(size.Width-left-2*pad, size.Height-top-2*pad))
	tabs.Move(fyne.NewPos(left+pad, top+pad))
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
	sidebar := buildSidebarLayout(
		initialVariant,
		tabContent,
		order,
		tabIcons,
		updateIndicator.Button(),
	)
	switchToChats = func() {
		sidebar.SwitchTab("Chats")
	}
	openNodeSettings = func() {
		selectNodeOverviewTab(nodeSettingsTab)
		sidebar.SwitchTab("Node")
		// The Node tab may have been open already: then only its inner tab has
		// changed, and what is hidden there would keep taking keys.
		window.Canvas().Unfocus()
	}

	tooltipLayer := container.NewWithoutLayout()
	tooltips := widgets.NewHoverTooltipManager(tooltipLayer)
	sidebar.SetTooltips(tooltips)
	header := newWindowHeader(window, tooltips, windowHeaderActions{
		OpenLocalNode: func(nodeID string, onClose func()) {
			openLocalNodeOverview(window, dep, nodeNav(), nodeID, onClose)
		},
		Retry: connectionPause.retry,
	})
	connStatusPresenter := newConnectionStatusPresenter(dep, window, settingsConnStatus, header)
	connStatusPresenter.SetConnection(initialStatus)

	return mainView{
		root: container.NewStack(
			// The order of these is the order of the focus.
			container.New(windowLayout{}, header, sidebar.left, sidebar.rightStack),
			tooltipLayer,
		),
		header:              header,
		left:                sidebar.left,
		rightStack:          sidebar.rightStack,
		sidebar:             sidebar,
		applyMapTheme:       applyMapTheme,
		updateIndicator:     updateIndicator,
		connStatusPresenter: connStatusPresenter,
		connectionPause:     connectionPause,
		sendGate:            sendGate,
	}
}

// openLocalNodeOverview is the Node info action on the connected node. onClose
// runs when the overview is closed, or at once if there is none to open.
func openLocalNodeOverview(
	window fyne.Window,
	dep RuntimeDependencies,
	nav nodeNavigation,
	nodeID string,
	onClose func(),
) {
	// The header can be behind: another node may be connected by now.
	node, ok := nodeActionTarget(dep, nodeID, NodeActionInfo)
	if !ok || nodeLocalityOf(node.NodeID, currentLocalNodeID(dep)) != nodeLocal {
		appLogger.Debug("local node overview ignored: not available", "node_id", nodeID)
		onClose()

		return
	}
	showNodeOverviewModal(window, dep, node.NodeID, nav, onClose)
}
