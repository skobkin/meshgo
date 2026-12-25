package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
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
