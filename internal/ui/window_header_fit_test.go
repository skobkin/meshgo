package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
)

// headerTextWidth measures like the header does.
func headerTextWidth(text string, size float32, bold bool) float32 {
	return fyne.MeasureText(text, size, fyne.TextStyle{Bold: bold}).Width
}

func headerFitCases() map[string]headerWidths {
	longName := strings.Repeat("Жужелица 🛰️ 漢字 ", 12)
	longTarget := "/dev/serial/by-id/" + strings.Repeat("usb-Очень-длинный-Ω-", 10)
	longError := strings.Repeat("open port: доступ запрещён 🚫 ", 10)
	base := func(state string) headerWidths {
		return headerWidths{
			state: headerTextWidth(state, 13, true), transport: headerTextWidth("Bluetooth LE", 13, false),
			target: headerTextWidth(longTarget, 13, false), dot: headerTextWidth("· ", 13, false),
		}
	}
	identity := func(w headerWidths) headerWidths {
		w.word, w.id, w.chevron = headerTextWidth("Local", 12, false), headerTextWidth("!d4c15d14", 12, false), true
		w.name = headerTextWidth(longName, 13, true)

		return w
	}
	counts := identity(base("Connected"))
	counts.stage = headerTextWidth(headerCountsTemplate, 13, true)
	counts.shortStage = headerTextWidth(headerShortCountsTemplate, 13, true)
	counts.bar = true
	retry := identity(base("Connected"))
	retry.stage = headerTextWidth("Channels not ready · Retrying soon…", 13, true)
	retry.shortStage = headerTextWidth("Retrying soon…", 13, true)
	failing := base("Reconnecting")
	failing.stage = min(headerTextWidth(longError, 13, false), headerColumn-headerColumnGap)
	failing.shortStage = min(failing.stage, headerErrorMin)
	first := base("Connecting")
	first.bar = true
	paused := base("Connection failed")
	paused.button = headerTextWidth("Connect again", 12, true) + 2*headerButtonPadding

	return map[string]headerWidths{
		"ready": identity(base("Connected")), "counts": counts, "retry": retry,
		"error": failing, "first attempt": first, "paused": paused,
		"short names": {
			state: headerTextWidth("Connected", 13, true), target: headerTextWidth("a", 13, false),
			word: 31, name: 26, id: 58, chevron: true,
		},
	}
}

func TestFitWindowHeaderNeverOverlaps(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	for name, widths := range headerFitCases() {
		t.Run(name, func(t *testing.T) {
			for width := headerMinWidth; width <= 1600; width++ {
				fit := fitWindowHeader(width, 1, widths)
				spans := []headerSpan{
					fit.state, fit.divider, fit.transport, fit.target, fit.stage, fit.bar,
					fit.word, fit.name, fit.id, fit.chevron, fit.button,
				}
				end := float32(0)
				for i, span := range spans {
					if span.w <= 0 {
						continue
					}
					if span.x < end-0.01 || span.end() > width+0.01 {
						t.Fatalf("width %v: span %d %+v overlaps the one ending at %v: %+v", width, i, span, end, fit)
					}
					end = span.end()
				}
				if fit.state.w != widths.state {
					t.Fatalf("width %v: the state is not shown whole: %+v", width, fit)
				}
				if widths.button > 0 && fit.button.w != widths.button {
					t.Fatalf("width %v: the button is not shown whole: %+v", width, fit)
				}
				if widths.stage > 0 {
					need := widths.stage
					if fit.shortStage {
						need = widths.shortStage
					}
					if fit.stage.w < need-0.01 {
						t.Fatalf("width %v: the stage needs %v: %+v", width, need, fit)
					}
				}
			}
		})
	}
}

func TestFitWindowHeaderGivesUpInOrder(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	widths := headerFitCases()["counts"]
	// The levels at which each part is gone, from wide to narrow.
	gone := func(fit headerFit) []bool {
		return []bool{fit.id.w == 0, fit.word.w == 0, fit.shortStage, fit.bar.w == 0}
	}
	previous := gone(fitWindowHeader(1600, 1, widths))
	for width := float32(1600); width >= headerMinWidth; width-- {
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
		if (fit.transport.w == 0) != (fit.word.w == 0) {
			t.Fatalf("width %v: transport and \"Local\" go together: %+v", width, fit)
		}
		if got[0] && fit.name.w >= widths.name {
			t.Fatalf("width %v: expected the long name shortened before the ID goes", width)
		}
		previous = got
	}
	for i, value := range previous {
		if !value {
			t.Fatalf("expected part %d gone at the minimum width", i)
		}
	}
}

// The positions of the design's 998 units wide references.
func TestFitWindowHeaderFollowsReferences(t *testing.T) {
	widths := headerWidths{
		state: 69, transport: 80, target: 60, dot: 8, stage: 190, shortStage: 130, bar: true,
		word: 31, name: 27, id: 58, chevron: true,
	}
	fit := fitWindowHeader(998, 1, widths)
	for _, c := range []struct {
		name      string
		got, want float32
	}{
		{"state", fit.state.x, 50},
		{"divider", fit.divider.x, 136},
		{"transport", fit.transport.x, 153},
		{"stage", fit.stage.x, 398},
		{"bar", fit.bar.x, 602},
		{"bar width", fit.bar.w, 160},
		{"chevron", fit.chevron.x, 968},
		{"id", fit.id.x, 896},
		{"name", fit.name.x, 859},
		{"word", fit.word.x, 818},
	} {
		if d := c.got - c.want; d < -1.5 || d > 1.5 {
			t.Errorf("%s: expected %v, got %v", c.name, c.want, c.got)
		}
	}
}

func TestFitWindowHeaderScales(t *testing.T) {
	widths := headerWidths{state: 69, transport: 80, target: 60, dot: 8, bar: true}
	double := widths
	double.state, double.transport, double.target, double.dot = 138, 160, 120, 16
	one, two := fitWindowHeader(998, 1, widths), fitWindowHeader(1996, 2, double)
	if two.bar.x != 2*one.bar.x || two.bar.w != 2*one.bar.w || two.target.x != 2*one.target.x-1 {
		t.Fatalf("expected a doubled layout (the divider stays 1 wide), got %+v and %+v", one, two)
	}
}
