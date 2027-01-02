package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
)

func testWaypointLine(known bool) chatMessageData {
	return buildChatMessageData(chatMessageInput{
		Messages: []domain.ChatMessage{{
			DeviceMessageID: "5", ChatKey: "channel:0", Direction: domain.MessageDirectionIn, Body: "📍 Camp",
			MetaJSON: `{"from":"!00000002","waypoint_id":7}`,
		}},
		WaypointKnown: func(id uint32) bool { return known && id == 7 },
	})[0]
}

func TestWaypointLine_ShowsItsPlaceWhileTheWaypointExists(t *testing.T) {
	fynetest.NewTempApp(t)
	for _, known := range []bool{true, false} {
		data := testWaypointLine(known)
		g := chatMessageGeometryFor(data, 500, 14)
		button := g.Waypoint.Box
		if button.W == 0 || button.Y+button.H > g.Height || button.X+button.W > g.Bubble.X+g.Bubble.W {
			t.Fatalf("button %+v in bubble %+v", button, g.Bubble)
		}
		for _, line := range g.Body {
			if button.Y < line.Box.Y+line.Box.H {
				t.Fatal("the button covers the body")
			}
		}
		menu := newChatMessageMenu(data, false, chatMessageMenuHandlers{
			ShowWaypoint: func(chatMessageData) {}, ShowOnMap: func(chatMessageData) {},
		})
		labels := map[string]bool{}
		for _, item := range menu.Items {
			labels[item.Label] = !item.Disabled
		}
		want := chatWaypointMenuText
		if !known {
			want = chatWaypointMenuGone
		}
		if enabled, ok := labels[want]; !ok || enabled != known {
			t.Fatalf("menu %v", labels)
		}
		if _, ok := labels["Show sender on map"]; !ok {
			t.Fatalf("the sender's place is gone from the menu: %v", labels)
		}

		row := newChatMessageRow()
		row.Resize(fyne.NewSize(500, g.Height))
		row.Bind(data, chatRowState{})
		hit := row.Hit(fyne.NewPos(button.X+button.W/2, button.Y+button.H/2))
		if (hit.Area == chatRowWaypoint) != known {
			t.Fatalf("known %v: area %d", known, hit.Area)
		}
		wantText := chatWaypointShowText
		if !known {
			wantText = chatWaypointGoneText
		}
		if row.waypointText.Text != wantText {
			t.Fatalf("button says %q", row.waypointText.Text)
		}
	}
}

func TestWaypointLine_WithoutAServiceHasNoButton(t *testing.T) {
	fynetest.NewTempApp(t)
	data := buildChatMessageData(chatMessageInput{Messages: []domain.ChatMessage{{
		Body: "📍 Camp", MetaJSON: `{"waypoint_id":7}`,
	}}})[0]
	if chatMessageGeometryFor(data, 500, 14).Waypoint.Box.W != 0 || data.Actions.ShowWaypoint {
		t.Fatalf("unexpected button: %+v", data.Actions)
	}
}

func TestMapWaypoints_ShowSwitchesTheLayerOnAndOpensTheCard(t *testing.T) {
	far := testWaypoint(9, "Far")
	far.Latitude, far.Longitude = 10, 20
	f, _ := waypointFixture(t, far)
	f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Waypoints = false })

	f.tab.showWaypoint(9)
	f.settle()

	if !f.tab.layers.Waypoints || f.tab.popup == nil || f.tab.popup.item != waypointSelection(9) {
		t.Fatal("no card of the waypoint")
	}
	badge := f.badge(9)
	center := badge.Position().AddXY(badge.Size().Width/2, badge.Size().Height/2)
	if distance(center, fyne.NewPos(400, 300)) > 2 {
		t.Fatalf("badge at %v", center)
	}
	if f.tab.wp.note.text != "The Waypoints layer was switched on" {
		t.Fatalf("note %q", f.tab.wp.note.text)
	}

	f.tab.showWaypoint(404)
	if f.tab.wp.note.text != "The waypoint is gone" {
		t.Fatalf("note %q", f.tab.wp.note.text)
	}
}

func TestChatsTab_WaypointLineFollowsTheWaypointAndOpensIt(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	store := domain.NewChatStore()
	store.UpsertChat(domain.Chat{Key: "channel:0", Title: "LongFast", Type: domain.ChatTypeChannel})
	store.AppendMessage(domain.ChatMessage{
		DeviceMessageID: "5", ChatKey: "channel:0", Direction: domain.MessageDirectionIn, Body: "📍 Camp",
		MetaJSON: `{"from":"!00000002","waypoint_id":7}`,
	})
	known := true
	var shown []uint32
	tab := chatsTabParts(newChatsTab(chatsTabOptions{
		Store: store, SelectedKey: "channel:0",
		WaypointKnown:  func(uint32) bool { return known },
		OnShowWaypoint: func(id uint32) { shown = append(shown, id) },
	}))

	if len(tab.messages) != 1 || !tab.messages[0].Actions.ShowWaypoint {
		t.Fatalf("messages %+v", tab.messages)
	}
	tab.showWaypoint(tab.messages[0])
	known = false
	tab.refreshWaypointLines()
	if !tab.messages[0].WaypointGone {
		t.Fatal("the line doesn't know that the waypoint is gone")
	}
	tab.showWaypoint(tab.messages[0])
	if len(shown) != 1 || shown[0] != 7 {
		t.Fatalf("shown %v", shown)
	}
}
