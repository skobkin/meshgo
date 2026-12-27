package ui

import (
	"fmt"
	"math/rand/v2"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestOverviewLongerValuesAreNotCut(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	level, util, lux := uint32(94), 1.82, 8.0
	node.BatteryLevel, node.ChannelUtilization, node.Lux = &level, &util, &lux
	h := newOverviewHarness(t, overviewHostDialog, node)

	external, busier, brighter := uint32(101), 12.82, 1852.0
	node.BatteryLevel, node.ChannelUtilization, node.Lux = &external, &busier, &brighter
	h.store.Upsert(node)
	h.view.render()

	h.assertShows("External", "12.82%", "1852.0 lx")
}

func TestOverviewBatteryIconMakesRoomWhenItAppears(t *testing.T) {
	external, charge := uint32(101), uint32(60)
	for name, test := range map[string]struct {
		id     string
		before *uint32
	}{
		"power card from external": {overviewTestRemote, &external},
		"power card from unknown":  {overviewTestRemote, nil},
		"summary from external":    {overviewTestLocal, &external},
		"summary from unknown":     {overviewTestLocal, nil},
	} {
		t.Run(name, func(t *testing.T) {
			node := overviewFullNode(test.id)
			node.BatteryLevel = test.before
			// Without a signal, our own node's summary shows its power.
			if test.id == overviewTestLocal {
				node.RSSI, node.SNR = nil, nil
			}
			h := newOverviewHarness(t, overviewHostDialog, node)

			node.BatteryLevel = &charge
			h.store.Upsert(node)
			h.view.render()

			driver := fyne.CurrentApp().Driver()
			icon := overviewFind[*nodeBattery](h.view)[0]
			var text *canvas.Text
			for _, drawn := range overviewFind[*canvas.Text](h.view) {
				if drawn.Text == "60%" {
					text = drawn
				}
			}
			if text == nil {
				t.Fatalf("60%% is not shown in %q", renderedTexts(h.view))
			}
			if got, least := icon.Size().Width, icon.MinSize().Width; got < least {
				t.Errorf("the icon has no room: %v of %v", got, least)
			}
			iconEnd := driver.AbsolutePositionForObject(icon).X + icon.Size().Width
			if textStart := driver.AbsolutePositionForObject(text).X; textStart < iconEnd {
				t.Errorf("the text starts at %v, the icon ends at %v", textStart, iconEnd)
			}
		})
	}
}

func TestOverviewHeaderFollowsMarksOfALongName(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	off, on := false, true
	node.IsFavorite, node.IsUnmessageable = &off, &off
	// Fits on one line without marks, not with them.
	node.LongName = "North ridge weather station, experimental relay of the north"
	h := newOverviewHarness(t, overviewHostDialog, node)
	without := h.view.scroll.Position().Y

	for _, step := range []struct {
		marks  *bool
		higher bool
	}{{&on, true}, {&off, false}} {
		node.IsFavorite, node.IsUnmessageable = step.marks, step.marks
		h.store.Upsert(node)
		h.view.render()

		body := h.view.scroll.Position().Y
		if step.higher != (body > without) || (!step.higher && body != without) {
			t.Errorf("marks %t: the body starts at %v, without them at %v", *step.marks, body, without)
		}
		driver := fyne.CurrentApp().Driver()
		bottom := driver.AbsolutePositionForObject(h.view.idRow).Y + h.view.idRow.Size().Height
		if bottom > body {
			t.Errorf("marks %t: the ID line ends at %v, below %v", *step.marks, bottom, body)
		}
	}
}

// overviewDrawing is where every visible object is and what every text says.
func overviewDrawing(root fyne.CanvasObject) []string {
	var lines []string
	var walk func(object fyne.CanvasObject, at fyne.Position)
	walk = func(object fyne.CanvasObject, at fyne.Position) {
		if object == nil || !object.Visible() {
			return
		}
		at = at.Add(object.Position())
		line := fmt.Sprintf("%T at %.1f,%.1f size %.1fx%.1f", object, at.X, at.Y, object.Size().Width, object.Size().Height)
		switch o := object.(type) {
		case *canvas.Text:
			line += fmt.Sprintf(" %q %.1f %v", o.Text, o.TextSize, toNRGBA(o.Color))
		case *fyne.Container:
			lines = append(lines, line)
			for _, child := range o.Objects {
				walk(child, at)
			}

			return
		case fyne.Widget:
			lines = append(lines, line)
			for _, child := range fynetest.WidgetRenderer(o).Objects() {
				walk(child, at)
			}

			return
		}
		lines = append(lines, line)
	}
	walk(root, fyne.Position{}.Subtract(root.Position()))

	return lines
}

// overviewState is everything an overview shows.
type overviewState struct {
	node    domain.Node
	present bool
	localID string
	width   float32
	scale   float32
	variant fyne.ThemeVariant
}

func overviewPick[T any](r *rand.Rand, values ...T) T { return values[r.IntN(len(values))] }

// change alters one thing and says which.
func (s *overviewState) change(r *rand.Rand) string {
	n := &s.node
	number := func(values ...float64) *float64 {
		if v := overviewPick(r, values...); v >= 0 {
			return &v
		}

		return nil
	}
	count := func(values ...int) *uint32 {
		if v := overviewPick(r, values...); v >= 0 {
			u := uint32(v) //nolint:gosec

			return &u
		}

		return nil
	}
	flag := func() *bool {
		v := r.IntN(2) == 0

		return &v
	}
	switch r.IntN(14) {
	case 0:
		n.BatteryLevel = count(-1, 5, 60, 100, 101)

		return "battery"
	case 1:
		n.ChannelUtilization, n.Voltage = number(-1, 1.82, 12.82, 100), number(-1, 4.06, 12.5)

		return "utilization and voltage"
	case 2:
		n.Lux, n.UVLux = number(-1, 8, 1852, 100000), number(-1, 2.7)

		return "light"
	case 3:
		n.LongName = overviewPick(r, "", "Al", "Alex Solar",
			"North ridge weather station, experimental relay of the north")

		return "long name"
	case 4:
		n.ShortName = overviewPick(r, "", "AB", "ASOL")

		return "short name"
	case 5:
		n.IsUnmessageable, n.IsFavorite, n.HasXeddsaSigned = flag(), flag(), flag()

		return "marks"
	case 6:
		n.PublicKey = []byte(strings.Repeat("k", overviewPick(r, 0, 4, 32, 96)))

		return "key"
	case 7:
		n.UptimeSeconds = count(-1, 61, 10_000_000)
		n.RSSI, n.SNR = nil, number(-1, 0, 12.25)
		if v := overviewPick(r, 0, -7, -119); v != 0 {
			n.RSSI = &v
		}

		return "uptime and signal"
	case 8:
		n.BoardModel = overviewPick(r, "", "T_ECHO", "SEEED_WIO_TRACKER_L1_EINK_VERY_LONG_BOARD_NAME")
		n.FirmwareVersion = overviewPick(r, "", "2.7", "2.7.15.567b8ea")

		return "board and firmware"
	case 9:
		s.localID = overviewPick(r, "", overviewTestLocal, overviewTestRemote)

		return "locality"
	case 10:
		s.present = r.IntN(4) != 0

		return "presence"
	case 11:
		s.width = overviewPick[float32](r, 500, 604, 700, 760, 900, 1400)

		return "width"
	case 12:
		s.scale = overviewPick[float32](r, 1, 1, 1.25, 1.5)

		return "text size"
	default:
		s.variant = overviewPick(r, theme.VariantDark, theme.VariantLight)

		return "theme"
	}
}

// An updated overview must look like one built for what it shows now.
func TestOverviewUpdatedLooksLikeNew(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	for _, host := range []nodeOverviewHost{overviewHostDialog, overviewHostEmbedded} {
		for seed := range uint64(3) {
			t.Run(fmt.Sprintf("host %d seed %d", host, seed), func(t *testing.T) {
				overviewCompareWithNew(t, host, rand.New(rand.NewPCG(seed, 1)), 30) //nolint:gosec
			})
		}
	}
}

func overviewCompareWithNew(t *testing.T, host nodeOverviewHost, r *rand.Rand, steps int) {
	t.Helper()
	fynetest.NewTempApp(t)
	node := overviewFullNode(overviewTestRemote)
	node.LastHeardAt = time.Now().Add(-16 * time.Minute)
	state := overviewState{
		node: node, present: true, localID: overviewTestLocal, width: 760, scale: 1, variant: theme.VariantDark,
	}
	store := domain.NewNodeStore()
	build := func(window fyne.Window) *nodeOverview {
		content, stop := newNodeOverviewContent(nodeOverviewOptions{
			Host: host, NodeStore: store,
			NodeID:         func() string { return overviewTestRemote },
			LocalNodeID:    func() string { return state.localID },
			Dispatch:       func(string, NodeAction) {},
			PositionMapURL: overviewTestMapURL,
		})
		t.Cleanup(stop)
		window.SetContent(content)

		view, ok := content.(*nodeOverview)
		if !ok {
			t.Fatalf("the content is %T", content)
		}

		return view
	}
	show := func(window fyne.Window, view *nodeOverview) {
		window.Resize(fyne.NewSize(state.width, 700))
		view.Resize(fyne.NewSize(state.width, 700))
	}
	apply := func() {
		store.Reset()
		if state.present {
			store.Upsert(state.node)
		}
		fyne.CurrentApp().Settings().SetTheme(
			tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: state.variant, textScale: state.scale})
	}
	newWindow := func() fyne.Window {
		window := fynetest.NewTempWindow(t, canvas.NewRectangle(nil))
		window.SetPadded(false)

		return window
	}
	apply()
	window := newWindow()
	updated := build(window)
	show(window, updated)

	var history []string
	for step := range steps {
		history = append(history, state.change(r))
		apply()
		updated.Refresh()
		updated.render()
		show(window, updated)
		updated.scroll.ScrollToTop()

		freshWindow := newWindow()
		fresh := build(freshWindow)
		show(freshWindow, fresh)

		got, want := overviewDrawing(updated), overviewDrawing(fresh)
		if !slices.Equal(got, want) {
			i := 0
			for i < min(len(got), len(want))-1 && got[i] == want[i] {
				i++
			}
			t.Fatalf("step %d after %q: object %d of %d/%d is\n%s\nin a new overview\n%s",
				step, history, i, len(got), len(want), got[i], want[i])
		}
		freshWindow.SetContent(canvas.NewRectangle(nil))
	}
}

func overviewTestMapURL(node domain.Node) *url.URL {
	return &url.URL{Scheme: "https", Host: "example.com", Path: node.NodeID}
}
