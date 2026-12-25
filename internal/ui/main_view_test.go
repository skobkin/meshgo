package ui

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"
	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestBuildMainViewBuildsSidebarAndPresentationComponents(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	window := app.NewWindow("main")
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config:    config.Default(),
			Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore: domain.NewChatStore(),
			NodeStore: domain.NewNodeStore(),
			LocalNodeID: func() string {
				return ""
			},
		},
	}

	view := buildMainView(
		dep,
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{
			State:         busmsg.ConnectionStateConnecting,
			TransportName: "ip",
		},
		fyneupdate.SelfUpdate{},
	)

	if view.left == nil || view.rightStack == nil {
		t.Fatalf("expected main view containers to be initialized")
	}
	if view.updateIndicator == nil {
		t.Fatalf("expected update indicator to be initialized")
	}
	if view.connStatusPresenter == nil {
		t.Fatalf("expected connection status presenter to be initialized")
	}
	if view.applyMapTheme == nil {
		t.Fatalf("expected map theme callback to be initialized")
	}

	view.applyMapTheme(app.Settings().ThemeVariant())
}

func TestMainViewTabsFitDefaultWindow(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	// The test theme has other metrics than the one users see.
	app.Settings().SetTheme(theme.DefaultTheme())

	window := app.NewWindow("main")
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config:    config.Default(),
			Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore: domain.NewChatStore(),
			NodeStore: domain.NewNodeStore(),
			LocalNodeID: func() string {
				return ""
			},
		},
	}
	view := buildMainView(
		dep,
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{
			State:         busmsg.ConnectionStateConnecting,
			TransportName: "ip",
		},
		fyneupdate.SelfUpdate{},
	)
	for _, tab := range view.rightStack.Objects {
		if mapTab, ok := tab.(*mapTabWidget); ok {
			// Opening the tab must not download map tiles in the background.
			mapTab.loadingEnabled = false
		}
	}
	content := view.content()
	window.SetContent(content)

	windowPadding := 2 * theme.Padding()
	limit := fyne.NewSize(defaultWindowWidth-windowPadding, defaultWindowHeight-windowPadding)
	for _, name := range []string{"Chats", "Nodes", "Map", "Node", "App"} {
		t.Run(name, func(t *testing.T) {
			view.sidebar.SwitchTab(name)

			minSize := content.MinSize()
			if minSize.Width > limit.Width || minSize.Height > limit.Height {
				t.Fatalf("expected tab to fit into %v, but its minimum size is %v", limit, minSize)
			}
		})
	}
}

func TestMainViewChatFromNodeOverviewShowsChatsTab(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	window := app.NewWindow("main")
	nodeStore := domain.NewNodeStore()
	nodeStore.Upsert(domain.Node{NodeID: "!0000002a", LongName: "peer"})
	view := buildMainView(
		RuntimeDependencies{
			Data: DataDependencies{
				Config:    config.Default(),
				Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
				ChatStore: domain.NewChatStore(),
				NodeStore: nodeStore,
				LocalNodeID: func() string {
					return ""
				},
			},
		},
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{},
		fyneupdate.SelfUpdate{},
	)
	window.SetContent(view.content())
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	view.sidebar.SwitchTab("Nodes")
	chatsTab := view.rightStack.Objects[0]

	var row *nodeRowItem
	walkRenderedObjects(view.rightStack, func(object fyne.CanvasObject) {
		if item, ok := object.(*nodeRowItem); ok {
			row = item
		}
	})
	if row == nil {
		t.Fatal("the Nodes tab shows no node")
	}
	row.TappedSecondary(&fyne.PointEvent{})

	// The menu item is the innermost tappable with its label.
	var info fyne.Tappable
	walkRenderedObjects(window.Canvas().Overlays().Top(), func(object fyne.CanvasObject) {
		if item, ok := object.(fyne.Tappable); ok && slices.Contains(renderedTexts(object), "Node info") {
			info = item
		}
	})
	if info == nil {
		t.Fatal("the node menu has no Node info item")
	}
	info.Tapped(&fyne.PointEvent{})

	var chat *widget.Button
	walkRenderedObjects(window.Canvas().Overlays().Top(), func(object fyne.CanvasObject) {
		if button, ok := object.(*widget.Button); ok && button.Text == "Chat" {
			chat = button
		}
	})
	if chat == nil {
		t.Fatal("the overview has no Chat button")
	}
	if chatsTab.Visible() {
		t.Fatal("the Chats tab is shown before Chat")
	}
	fynetest.Tap(chat)

	if !chatsTab.Visible() {
		t.Error("Chat didn't show the Chats tab")
	}
}
