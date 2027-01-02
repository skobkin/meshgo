package ui

import (
	"image/color"
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	updates "github.com/skobkin/go4updates"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	"github.com/skobkin/meshgo/internal/config"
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
	closeMap            func()
	setMapWindowVisible func(bool)
	applySettingsTheme  func(fyne.ThemeVariant)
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

// windowLayout puts the content surface behind the tabs, and the header above
// the sidebar and the tabs, without the gaps of a border layout. The objects are
// the surface, the header, the sidebar and the tabs.
type windowLayout struct{}

func (windowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	header, sidebar, tabs := objects[1].MinSize(), objects[2].MinSize(), objects[3].MinSize()

	return fyne.NewSize(
		max(header.Width, sidebar.Width+tabs.Width),
		header.Height+max(sidebar.Height, tabs.Height),
	)
}

func (windowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	surface, header, sidebar, tabs := objects[0], objects[1], objects[2], objects[3]
	top, left := header.MinSize().Height, sidebar.MinSize().Width

	surface.Resize(fyne.NewSize(size.Width-left, size.Height-top))
	surface.Move(fyne.NewPos(left, top))
	header.Resize(fyne.NewSize(size.Width, top))
	header.Move(fyne.NewPos(0, 0))
	sidebar.Resize(fyne.NewSize(left, size.Height-top))
	sidebar.Move(fyne.NewPos(0, top))
	tabs.Resize(fyne.NewSize(size.Width-left, size.Height-top))
	tabs.Move(fyne.NewPos(left, top))
}

// tabsLayout stacks the tabs. They keep the padding which the window had, except
// the ones in edgeToEdge, which reach its edges.
type tabsLayout struct {
	edgeToEdge []fyne.CanvasObject
}

func (l tabsLayout) inset(tab fyne.CanvasObject) float32 {
	if slices.Contains(l.edgeToEdge, tab) {
		return 0
	}

	return theme.Padding()
}

func (l tabsLayout) MinSize(tabs []fyne.CanvasObject) fyne.Size {
	var size fyne.Size
	for _, tab := range tabs {
		if !tab.Visible() {
			continue
		}
		pad := 2 * l.inset(tab)
		size = size.Max(tab.MinSize().AddWidthHeight(pad, pad))
	}

	return size
}

func (l tabsLayout) Layout(tabs []fyne.CanvasObject, size fyne.Size) {
	for _, tab := range tabs {
		pad := l.inset(tab)
		tab.Resize(size.SubtractWidthHeight(2*pad, 2*pad))
		tab.Move(fyne.NewSquareOffsetPos(pad))
	}
}

// contentSurface is the background behind all tabs.
type contentSurface struct {
	widget.BaseWidget
}

func newContentSurface() *contentSurface {
	s := &contentSurface{}
	s.ExtendBaseWidget(s)

	return s
}

func (s *contentSurface) CreateRenderer() fyne.WidgetRenderer {
	r := &contentSurfaceRenderer{surface: s, background: canvas.NewRectangle(color.Transparent)}
	r.Refresh()

	return r
}

type contentSurfaceRenderer struct {
	surface    *contentSurface
	background *canvas.Rectangle
}

func (r *contentSurfaceRenderer) Destroy() {}

func (r *contentSurfaceRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.background}
}

func (r *contentSurfaceRenderer) MinSize() fyne.Size { return fyne.Size{} }

func (r *contentSurfaceRenderer) Layout(size fyne.Size) { r.background.Resize(size) }

func (r *contentSurfaceRenderer) Refresh() {
	r.background.FillColor = nodeThemeColor(r.surface.Theme(), widgets.WindowColorContent)
	r.background.Refresh()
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
	switchToMap := func() {}
	openNodeSettings := func() {}
	openNodeInfo := func(string) {}
	// showOnMap stays nil without a map, which hides the ways to it.
	var showOnMap func(string)
	openOnMap := func(string) {}
	mapEscape := func() bool { return false }
	// showWaypoint stays nil without a map.
	var showWaypoint func(uint32)
	// The chats follow the waypoints through this, as the service has one reader.
	waypointChanges := make(chan struct{}, 1)
	var waypointKnown func(uint32) bool
	if source := dep.Actions.Waypoints; source != nil {
		waypointKnown = func(id uint32) bool {
			_, ok := source.Get(id)

			return ok
		}
	}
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
	chatsTab := newChatsTab(chatsTabOptions{
		Window:           window,
		Store:            dep.Data.ChatStore,
		Sender:           dep.Actions.Sender,
		NodeName:         resolveNodeDisplayName(dep.Data.NodeStore),
		RelayNames:       resolveRelayNodeDisplayNames(dep.Data.NodeStore),
		LocalNodeID:      dep.Data.LocalNodeID,
		Bus:              dep.Data.Bus,
		SelectedKey:      savedChat,
		SelectedRevision: savedChatRevision,
		OpenRequests:     dmOpenRequests,
		OnChatSelected:   dep.Actions.OnChatSelected,
		OnDeleteChat:     dep.Actions.OnDeleteChat,
		OnShareChannel: func(chat domain.Chat, revision uint64) {
			handleChannelShareAction(window, dep, chat, revision)
		},
		CompactCyrillic: func() bool {
			if dep.Data.CurrentConfig != nil {
				return dep.Data.CurrentConfig().UI.Messaging.CompactCyrillicEncoding
			}

			return dep.Data.Config.UI.Messaging.CompactCyrillicEncoding
		},
		SendGate: sendGate,
		Activity: dep.activity,
		NodeKnown: func(nodeID string) bool {
			return nodeActionAvailable(dep, nodeID, NodeActionInfo)
		},
		OnNodeInfo: func(nodeID string) { openNodeInfo(nodeID) },
		CanShowOnMap: func(nodeID string) bool {
			return showOnMap != nil && nodeActionAvailable(dep, nodeID, NodeActionShowOnMap)
		},
		OnShowOnMap: func(nodeID string) { openOnMap(nodeID) },
		// The map is made below.
		WaypointKnown:   waypointKnown,
		WaypointChanges: waypointChanges,
		OnShowWaypoint: func(id uint32) {
			if showWaypoint != nil {
				showWaypoint(id)
			}
		},
		OtherEscape: func() bool { return mapEscape() },
	})
	// Read on each use: the switches are only set once the sidebar exists.
	nodeNav := func() nodeNavigation {
		return nodeNavigation{
			switchToChats:    switchToChats,
			openDMChat:       openDMChat,
			openNodeSettings: openNodeSettings,
			showOnMap:        showOnMap,
		}
	}
	openOnMap = func(nodeID string) {
		dispatchNodeAction(window, dep, nodeNav(), nodeID, NodeActionShowOnMap)
	}
	openNodeInfo = func(nodeID string) {
		dispatchNodeAction(window, dep, nodeNav(), nodeID, NodeActionInfo)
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
	closeMap := func() {}
	setMapWindowVisible := func(bool) {}
	if mapWidget, ok := mapTab.(*mapTabWidget); ok {
		applyMapTheme = mapWidget.applyThemeVariant
		dep.Actions.OnMapDisplayConfigChanged = mapWidget.applyMapDisplayConfig
		closeMap = mapWidget.close
		setMapWindowVisible = mapWidget.setWindowVisible
		mapWidget.setMapLayers(dep.Data.Config.UI.MapLayers, dep.Actions.OnMapLayersChanged)
		mapWidget.setNodeLinks(dep.Data.NodeLinkStore)
		mapEscape = mapWidget.takeEscape
		nodeName := resolveNodeDisplayName(dep.Data.NodeStore)
		mapWidget.setWaypoints(dep.Actions.Waypoints, nodeName, waypointChannelTitle(dep.Data.ChatStore))
		if dep.Actions.Waypoints != nil {
			mapWidget.wp.ui = newWaypointUI(dep, window, sendGate, localNodeID, nodeName)
			followWaypointNotices(dep.Data.Bus, mapWidget.showWaypointNotice)
		}
		mapWidget.setNodeActions(mapNodeActions{
			Canvas:  window.Canvas(),
			Allowed: func(nodeID string, action NodeAction) bool { return nodeActionAvailable(dep, nodeID, action) },
			Dispatch: func(nodeID string, action NodeAction) {
				dispatchNodeAction(window, dep, nodeNav(), nodeID, action)
			},
			Menu: func(nodeID string, position fyne.Position) {
				showNodeMenu(window, dep, nodeNav(), nodeID, position, true)
			},
		})
		// The switch is read on each use: the sidebar is made below.
		showOnMap = func(nodeID string) {
			switchToMap()
			mapWidget.showNode(nodeID)
			mapWidget.focusMap()
		}
		dep.showOnMap = showOnMap
		showWaypoint = func(id uint32) {
			switchToMap()
			mapWidget.showWaypoint(id)
			mapWidget.focusMap()
		}
		if clearCache := dep.Actions.OnClearCache; clearCache != nil {
			dep.Actions.OnClearCache = func() error {
				err := clearCache()
				// Also after an error, which may leave the cache half empty.
				mapWidget.resetTiles()

				return err
			}
		}
	}
	followWaypoints(dep.Actions.Waypoints, func() {
		if mapWidget, ok := mapTab.(*mapTabWidget); ok {
			mapWidget.reloadWaypoints()
		}
		select {
		case waypointChanges <- struct{}{}:
		default:
		}
	})
	// The header is made below. Saving is only possible once it is.
	var header *windowHeader
	dep.Actions.OnActivityBlinkChanged = func(cfg config.ActivityBlinkConfig) { header.SetActivityBlink(cfg) }
	// The node and app settings take it over from dep.
	tooltipLayer := container.NewWithoutLayout()
	tooltips := widgets.NewHoverTooltipManager(tooltipLayer)
	dep.tooltips = tooltips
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
	sidebar.rightStack.Layout = tabsLayout{edgeToEdge: []fyne.CanvasObject{chatsTab, nodesTab, mapTab}}
	switchToChats = func() {
		sidebar.SwitchTab("Chats")
	}
	switchToMap = func() {
		sidebar.SwitchTab("Map")
	}
	openNodeSettings = func() {
		selectNodeOverviewTab(nodeSettingsTab)
		sidebar.SwitchTab("Node")
		// The Node tab may have been open already: then only its inner tab has
		// changed, and what is hidden there would keep taking keys.
		window.Canvas().Unfocus()
	}

	sidebar.SetTooltips(tooltips)
	header = newWindowHeader(window, tooltips, windowHeaderActions{
		OpenLocalNode: func(nodeID string, onClose func()) {
			openLocalNodeOverview(window, dep, nodeNav(), nodeID, onClose)
		},
		Retry:      connectionPause.retry,
		Disconnect: dep.Actions.OnDisconnect,
		Notices:    dep.Data.FirmwareNotices,
	})
	header.SetActivityBlink(dep.Data.Config.UI.ActivityBlink)
	connStatusPresenter := newConnectionStatusPresenter(dep, window, settingsConnStatus, header)
	connStatusPresenter.SetConnection(initialStatus)

	return mainView{
		root: container.NewStack(
			// The order of these is the order of the focus.
			container.New(windowLayout{}, newContentSurface(), header, sidebar.left, sidebar.rightStack),
			tooltipLayer,
		),
		header:              header,
		left:                sidebar.left,
		rightStack:          sidebar.rightStack,
		sidebar:             sidebar,
		applyMapTheme:       applyMapTheme,
		closeMap:            closeMap,
		setMapWindowVisible: setMapWindowVisible,
		applySettingsTheme:  settingsTab.applyThemeVariant,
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
