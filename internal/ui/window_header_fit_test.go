package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// headerFitStates are all the states the header can take, with the texts which
// are hardest to place.
func headerFitStates() map[string]windowHeaderState {
	long := "/dev/serial/by-id/" + strings.Repeat("usb-Очень-длинный-Ω-", 10)
	longName := strings.Repeat("Жужелица 🛰️ 漢字 ", 12)
	longError := strings.Repeat("open port: доступ запрещён 🚫 ", 10)
	targets := map[string][2]string{
		"serial path": {"serial", long},
		"IPv6":        {"ip", "[2001:db8:ffff:ffff:ffff:ffff:ffff:ffff]:4403"},
		"BLE":         {"bluetooth", "demo_0001"},
		"no target":   {"serial", ""},
		"other":       {"a transport which nobody knows", long},
	}
	connections := map[string]struct {
		state    busmsg.ConnectionState
		pause    busmsg.ConnectionPause
		download busmsg.DownloadStatus
		failed   bool
		offer    bool
	}{
		"connecting":   {state: busmsg.ConnectionStateConnecting},
		"reconnecting": {state: busmsg.ConnectionStateReconnecting, failed: true},
		"offering":     {state: busmsg.ConnectionStateReconnecting, failed: true, offer: true},
		"ready":        {state: busmsg.ConnectionStateConnected, download: busmsg.DownloadStatus{ChannelsReady: true}},
		"settings":     {state: busmsg.ConnectionStateConnected},
		"counts": {state: busmsg.ConnectionStateConnected, download: busmsg.DownloadStatus{
			Stage: busmsg.DownloadStageNodes, NodesReceived: 9999, NodesTotal: 9999,
		}},
		"retry": {
			state:    busmsg.ConnectionStateConnected,
			download: busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry},
		},
		"failed":       {state: busmsg.ConnectionStateDisconnected, pause: busmsg.ConnectionPauseFailed},
		"canceled":     {state: busmsg.ConnectionStateDisconnected, pause: busmsg.ConnectionPauseCanceled},
		"disconnected": {state: busmsg.ConnectionStateDisconnected},
		"unknown":      {},
	}
	states := map[string]windowHeaderState{}
	for targetName, target := range targets {
		for connName, c := range connections {
			for _, proxy := range []busmsg.MQTTProxyState{"", busmsg.MQTTProxyConnected} {
				for _, notices := range []int{0, 12} {
					for nodeName, name := range map[string]string{"long name": longName, "short name": "Demo Node"} {
						key := fmt.Sprintf("%s, %s, proxy %q, %d notices, %s", connName, targetName, proxy, notices, nodeName)
						states[key] = describeWindowHeader(windowHeaderInput{
							Conn: busmsg.ConnectionStatus{
								State: c.state, Paused: c.pause, TransportName: target[0], Target: target[1], Err: longError,
								OfferRetry: c.offer,
							},
							Download: c.download, FailedBefore: c.failed, CanRetry: true,
							LocalNode: headerLocalSnapshot(name), Notices: notices, Unread: notices,
							Proxy: busmsg.MQTTProxyStatus{State: proxy},
						})
					}
				}
			}
		}
	}

	return states
}

// At any width from the minimum on, and at any text size, nothing overlaps and
// nothing is cut without an ellipsis, and what has to stay does.
func TestFitWindowHeaderNeverOverlaps(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	states := headerFitStates()
	for _, textScale := range []float32{1, 1.25, 1.5, 2} {
		app.Settings().SetTheme(tracerouteTestTheme{
			Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: textScale,
		})
		header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
		header.actions.Notices = testNotices()
		s := header.scale()
		for name, state := range states {
			header.state = state
			header.apply()
			widths := header.widths(s)
			for width := headerMinWidth * s; width <= max(1600, headerMinWidth*s+600); width++ {
				fit := fitWindowHeader(width, s, widths)
				if err := checkHeaderFit(fit, widths, width, s); err != "" {
					t.Fatalf("%s at %v, width %v: %s: %+v", name, textScale, width, err, fit)
				}
			}
		}
	}
}

// checkHeaderFit says what is wrong with a fit, if anything.
func checkHeaderFit(fit headerFit, w headerWidths, width, s float32) string {
	overlap := func(kind string, spans ...headerSpan) string {
		end := float32(0)
		for i, span := range spans {
			if span.w <= 0 {
				continue
			}
			if span.x < end-0.01 || span.end() > width+0.01 {
				return fmt.Sprintf("%s %d %+v overlaps the one ending at %v", kind, i, span, end)
			}
			end = span.end()
		}

		return ""
	}
	if err := overlap("part", fit.glyph, fit.transport, fit.dot, fit.target, fit.divider, fit.cloud,
		fit.stage, fit.detail, fit.bar, fit.bell, fit.word, fit.name, fit.id, fit.chevron, fit.button); err != "" {
		return err
	}
	// The center comes between the areas of the two sides.
	if err := overlap("area", fit.groupArea, fit.cloudArea, fit.stage, fit.detail, fit.bar,
		fit.bell, fit.localArea, fit.button); err != "" {
		return err
	}
	type kept struct {
		part      string
		got, want float32
	}
	parts := []kept{
		{"transport", fit.transport.w, w.transport},
		{"bell", fit.bell.w, w.bell},
		{"button", fit.button.w, w.button},
		{"stage", fit.stage.w, w.stage[fit.stageForm]},
	}
	if w.glyph {
		parts = append(parts, kept{"glyph", fit.glyph.w, headerIconSize * s})
	}
	if w.cloud {
		parts = append(parts, kept{"cloud", fit.cloud.w, headerIconSize * s},
			kept{"cloud area", fit.cloudArea.w, headerCloudArea * s})
	}
	if w.chevron && w.button == 0 {
		parts = append(parts, kept{"chevron", fit.chevron.w, headerChevron * s})
	}
	if fit.bar.w > 0 {
		parts = append(parts, kept{"bar", fit.bar.w, progressBarWidth * s})
	}
	for _, p := range parts {
		if p.got < p.want-0.01 {
			return fmt.Sprintf("the %s needs %v, got %v", p.part, p.want, p.got)
		}
	}

	// The node's ID and "Local" give way before the target or the name is cut
	// below a comfortable width.
	if fit.id.w > 0 || fit.word.w > 0 {
		if fit.target.w < min(w.target, headerComfort*s)-0.01 {
			return "the target is cut while the optional identity is shown"
		}
		if fit.name.w < min(w.name, headerComfort*s)-0.01 {
			return "the name is cut while the optional identity is shown"
		}
	}

	return ""
}

func TestFitWindowHeaderGivesUpInOrder(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
	state := headerNodesState(45, 120)
	state.nodeName = strings.Repeat("Очень длинное имя ", 10)
	state.target = strings.Repeat("usb-Ω-", 20)
	header.state = state
	header.apply()
	widths := header.widths(1)
	// The parts which go one by one, from wide to narrow.
	gone := func(fit headerFit) []bool {
		return []bool{
			fit.id.w == 0, fit.word.w == 0, fit.stageForm >= headerStageShort, fit.bar.w == 0,
			fit.target.w == 0, fit.name.w == 0, fit.stageForm == headerStageShortest,
		}
	}
	previous := gone(fitWindowHeader(1600, 1, widths))
	for width := float32(1600); width >= 150; width-- {
		fit := fitWindowHeader(width, 1, widths)
		got := gone(fit)
		for i := range got {
			if previous[i] && !got[i] {
				t.Fatalf("width %v: part %d came back: %+v", width, i, fit)
			}
			if i > 0 && got[i] && !got[i-1] {
				t.Fatalf("width %v: part %d gone before %d: %+v", width, i, i-1, fit)
			}
		}
		if !got[1] && fit.name.w < headerComfort {
			t.Fatalf("width %v: expected \"Local\" gone before the long name is cut this far", width)
		}
		previous = got
	}
	for i, value := range previous {
		if !value {
			t.Fatalf("expected part %d gone when there is hardly room", i)
		}
	}
}

// Around the reference's 672 units the target and the name are whole beside the
// progress bar, and the node's ID is gone. At 360 "Local" goes before the name
// is cut.
func TestFitWindowHeaderDropsTheOptionalIdentityFirst(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1})

	header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
	fitted := func(state windowHeaderState, width float32) (headerFit, headerWidths) {
		header.state = state
		header.apply()
		widths := header.widths(1)

		return fitWindowHeader(width, 1, widths), widths
	}
	for _, width := range []float32{670, 672} {
		fit, widths := fitted(headerNodesState(128, 374), width)
		if fit.target.w != widths.target || fit.name.w != widths.name || fit.bar.w == 0 ||
			fit.id.w != 0 {
			t.Fatalf("width %v: unexpected fit %+v of %+v", width, fit, widths)
		}
	}
	fit, widths := fitted(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)), headerMinWidth)
	if fit.name.w != widths.name || fit.word.w != 0 || fit.id.w != 0 {
		t.Fatalf("expected the whole name without \"Local\", got %+v of %+v", fit, widths)
	}
	// A long serial path doesn't cost the ID in a wide window.
	state := headerReadyState("Demo Node")
	state.target = "/dev/serial/by-id/" + strings.Repeat("usb-Demo_", 20)
	if fit, _ := fitted(state, 916); fit.id.w == 0 || fit.word.w == 0 {
		t.Fatalf("expected the ID and \"Local\", got %+v", fit)
	}
}

// A retry and the dial after it look alike, so that nothing moves or blinks.
func TestRetryAndNextDialLookAlike(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	presenter := newConnectionStatusPresenter(RuntimeDependencies{}, window, widget.NewLabel(""), header)
	conn := func(state busmsg.ConnectionState, err string) busmsg.ConnectionStatus {
		return busmsg.ConnectionStatus{
			State: state, TransportName: "serial", Err: err,
			Target: "/dev/serial/by-id/usb-Demo_Device_With_A_Long_Name_0001-if00-port0",
		}
	}
	fits := func() []headerFit {
		var fits []headerFit
		widths := header.widths(1)
		for width := headerMinWidth; width <= 1200; width++ {
			fits = append(fits, fitWindowHeader(width, 1, widths))
		}

		return fits
	}
	presenter.SetConnection(conn(busmsg.ConnectionStateConnecting, ""))
	presenter.SetConnection(conn(busmsg.ConnectionStateReconnecting, "open port: no such file"))
	state, backoff, rows := header.State(), fits(), nodeDetails(header.State()).rows
	presenter.SetConnection(conn(busmsg.ConnectionStateConnecting, ""))

	if state.errorLine == "" || header.State() != state {
		t.Fatalf("expected the same state, got %+v after %+v", header.State(), state)
	}
	if !slices.Equal(fits(), backoff) || !slices.Equal(nodeDetails(header.State()).rows, rows) {
		t.Fatal("expected the same places and dialog rows")
	}
}

// The error after the stage goes before the stage is shortened.
func TestFitWindowHeaderDropsTheErrorDetail(t *testing.T) {
	widths := headerWidths{
		glyph: true, transport: 23, dot: 3, target: 70,
		stage: [headerStageForms]float32{100, 70, 70}, detail: 300,
	}
	wide, narrow := fitWindowHeader(916, 1, widths), fitWindowHeader(headerMinWidth-100, 1, widths)
	if wide.detail.w < headerDetailMin || wide.stage.w != 100 || wide.detail.x != wide.stage.end()+headerDetailGap {
		t.Fatalf("expected the error after the stage, got %+v", wide)
	}
	if narrow.detail.w != 0 {
		t.Fatalf("expected no error in a narrow header, got %+v", narrow)
	}
}

// The positions of the design's 916 units wide reference.
func TestFitWindowHeaderFollowsReferences(t *testing.T) {
	widths := headerWidths{
		glyph: true, transport: 23, dot: 3, target: 70, cloud: true,
		stage: [headerStageForms]float32{178, 150, 80}, bar: true,
		word: 29, name: 76, id: 58, chevron: true,
	}
	fit := fitWindowHeader(916, 1, widths)
	for _, c := range []struct {
		name      string
		got, want float32
	}{
		{"glyph", fit.glyph.x, 19},
		{"transport", fit.transport.x, 46},
		{"dot", fit.dot.x, 79},
		{"target", fit.target.x, 90},
		{"divider", fit.divider.x, 174},
		{"cloud", fit.cloud.x, 185},
		{"stage", fit.stage.x, 330},
		{"bar", fit.bar.x, 520},
		{"chevron", fit.chevron.x, 886},
		{"id", fit.id.x, 814},
		{"name", fit.name.x, 728},
		{"word", fit.word.x, 689},
	} {
		if d := c.got - c.want; d < -1.5 || d > 1.5 {
			t.Errorf("%s: expected %v, got %v", c.name, c.want, c.got)
		}
	}
}

func TestFitWindowHeaderScales(t *testing.T) {
	widths := headerWidths{glyph: true, transport: 80, target: 60, dot: 8, cloud: true}
	double := widths
	double.transport, double.target, double.dot = 160, 120, 16
	one, two := fitWindowHeader(998, 1, widths), fitWindowHeader(1996, 2, double)
	if two.target.x != 2*one.target.x || two.target.w != 2*one.target.w || two.cloud.x != 2*one.cloud.x-1 {
		t.Fatalf("expected a doubled layout (the divider stays 1 wide), got %+v and %+v", one, two)
	}
}
