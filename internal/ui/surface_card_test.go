package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// surfaceCardTestCards also finds the cards of sub tabs which aren't shown.
func surfaceCardTestCards(root fyne.CanvasObject) []*surfaceCard {
	var cards []*surfaceCard
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		if card, ok := object.(*surfaceCard); ok {
			cards = append(cards, card)
		}

		return false
	})

	return cards
}

func surfaceCardTestCheck(t *testing.T, what string, variant fyne.ThemeVariant, cards []*surfaceCard) {
	t.Helper()
	want, _ := widgets.WindowColor(nodesAppearanceTestTheme(variant), widgets.WindowColorContent)
	for _, card := range cards {
		background := fynetest.WidgetRenderer(card).Objects()[0].(*canvas.Rectangle)
		if toNRGBA(background.FillColor) != toNRGBA(want) {
			t.Errorf("%s, variant %d, card %q: %v, want %v", what, variant, card.Title, background.FillColor, want)
		}
	}
}

func TestSettingsCardsHaveTheContentColor(t *testing.T) {
	view, fyApp, window := nodesAppearanceTestView(t)
	view.sidebar.SwitchTab("App")
	tab := view.sidebar.tabs["App"]
	cards := surfaceCardTestCards(tab)
	if len(cards) < 9 {
		t.Fatalf("%d cards in the app settings", len(cards))
	}
	startup := cards[0]
	for _, card := range cards {
		if card.Title == "Startup" {
			startup = card
		}
	}

	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight, theme.VariantDark} {
		fyApp.Settings().SetTheme(nodesAppearanceTestTheme(variant))
		// A page takes the new theme when it is shown, so each one is.
		subTabs := nodesAppearanceTestFind[*container.AppTabs](t, tab)
		for i := len(subTabs.Items) - 1; i >= 0; i-- {
			subTabs.SelectIndex(i)
			surfaceCardTestCheck(t, subTabs.Items[i].Text, variant, surfaceCardTestCards(subTabs.Items[i].Content))
		}

		at := fyApp.Driver().AbsolutePositionForObject(startup).AddXY(5, startup.Size().Height/2)
		x, y := window.Canvas().PixelCoordinateForPosition(at)
		want, _ := widgets.WindowColor(nodesAppearanceTestTheme(variant), widgets.WindowColorContent)
		if got := toNRGBA(window.Canvas().Capture().At(x, y)); got != toNRGBA(want) {
			t.Errorf("variant %d: the card is drawn %v, want %v", variant, got, want)
		}
	}
}

func TestNodeSettingsCardsShownLaterHaveTheContentColor(t *testing.T) {
	view, fyApp, _ := nodesAppearanceTestView(t)
	view.sidebar.SwitchTab("Node")
	top := view.sidebar.tabs["Node"].(*container.AppTabs)
	top.SelectIndex(3) // Module configuration
	modules := top.Selected().Content.(*container.AppTabs)
	modules.SelectIndex(2) // External notification
	cards := surfaceCardTestCards(modules.Selected().Content)
	if len(cards) != 4 {
		t.Fatalf("%d cards of external notification", len(cards))
	}

	// The channels get their cards when they are loaded, long after the page.
	rows := container.NewVBox()
	fynetest.NewTempWindow(t, rows)
	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		fyApp.Settings().SetTheme(nodesAppearanceTestTheme(variant))
		surfaceCardTestCheck(t, "external notification", variant, cards)

		none := func() {}
		rows.Add(buildNodeChannelRow(0, app.NodeChannelSettings{}, 1, "LongFast", variant, none, none, none, none))
		surfaceCardTestCheck(t, "channels", variant, surfaceCardTestCards(rows))
		if len(surfaceCardTestCards(rows)) == 0 {
			t.Fatal("no channel card")
		}
	}
}
