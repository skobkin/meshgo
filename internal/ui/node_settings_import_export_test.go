package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestProfileSkipNotes(t *testing.T) {
	old := app.Availability{Reason: app.UnavailableNeedsFirmware, Firmware: app.FirmwareVersion2_8}
	got := withSkippedSections("Done.", []app.NodeProfileSkip{
		{Section: app.NodeProfileSectionTAK, Availability: old},
		{Section: app.NodeProfileSectionTrafficManagement},
		{Section: app.NodeProfileSectionMeshBeacon},
		{Section: app.NodeProfileSectionLicensed},
		{Section: app.NodeProfileSectionUnknown},
	})
	want := "Done. Left out: TAK settings (requires firmware 2.8.0); " +
		"Traffic Management settings (MeshGo doesn't carry them over); " +
		"Mesh Beacon settings (MeshGo doesn't carry them over yet); " +
		"licensed mode (a profile doesn't switch it on); " +
		"settings which this version of MeshGo doesn't know."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	got = withSkippedSections("Done.", []app.NodeProfileSkip{{Section: app.NodeProfileSectionTAK}})
	if want = "Done. Left out: TAK settings (the node didn't send them)."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got = withSkippedSections("Done.", nil); got != "Done." {
		t.Fatalf("got %q", got)
	}
}

func TestProfileImportSummaryCountsTAKAndUnmessageable(t *testing.T) {
	unmessageable := false
	summary := buildDeviceProfileSummary(&generated.DeviceProfile{
		IsUnmessagable: &unmessageable,
		ModuleConfig:   &generated.LocalModuleConfig{Tak: &generated.ModuleConfig_TAKConfig{}},
	})
	for _, fragment := range []string{"Module sections: 1", "Unmessageable: false"} {
		if !strings.Contains(summary, fragment) {
			t.Fatalf("expected %q in %q", fragment, summary)
		}
	}
	if summary = buildDeviceProfileSummary(&generated.DeviceProfile{}); strings.Contains(summary, "Unmessageable") {
		t.Fatalf("unexpected unmessageable line in %q", summary)
	}
}

func TestProfileSkipNotesForCoordinatesAndLongName(t *testing.T) {
	coordinates := app.NodeProfileSkip{Section: app.NodeProfileSectionFixedCoordinates}
	longName := app.NodeProfileSkip{Section: app.NodeProfileSectionLongName, Limit: 24}
	got := withSkippedSections("Done.", []app.NodeProfileSkip{coordinates, longName})
	want := "Done. Left out: the end of the long name (the node keeps 24 bytes). " +
		"Fixed position is on, but MeshGo doesn't know its coordinates."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// profileSpy leaves TAK out, and then fails if err is set.
type profileSpy struct {
	nodeSettingsActionSpy
	err  error
	left time.Duration
}

func (s *profileSpy) ImportProfile(
	ctx context.Context,
	_ app.NodeSettingsTarget,
	_ *generated.DeviceProfile,
	_ app.NodeProfileImportOptions,
) error {
	deadline, _ := ctx.Deadline()
	s.left = time.Until(deadline)
	app.ReportSkipped(ctx, app.NodeProfileSkip{Section: app.NodeProfileSectionTAK})

	return s.err
}

func (s *profileSpy) ExportProfile(ctx context.Context, _ app.NodeSettingsTarget) (*generated.DeviceProfile, error) {
	app.ReportSkipped(ctx, app.NodeProfileSkip{Section: app.NodeProfileSectionTAK})

	return &generated.DeviceProfile{}, s.err
}

func TestImportProfileStatus(t *testing.T) {
	for _, failure := range []error{nil, errors.New("boom")} {
		spy := &profileSpy{err: failure}

		status, err := importProfileStatus(spy, app.NodeSettingsTarget{}, &generated.DeviceProfile{}, app.NodeProfileImportOptions{}, "a.cfg")

		if !errors.Is(err, failure) || !strings.Contains(status, "Left out: TAK settings") {
			t.Fatalf("status %q, error %v", status, err)
		}
		// The import's own limit is 45 seconds, and it reads before that.
		if spy.left < 60*time.Second {
			t.Fatalf("only %v left", spy.left)
		}
	}
}

func TestExportProfileStatus(t *testing.T) {
	export, err := readProfileExport(&profileSpy{}, app.NodeSettingsTarget{})
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	status := export.status("a.cfg")

	if !strings.HasPrefix(status, "Exported profile to a.cfg.") || !strings.Contains(status, "Left out: TAK settings") {
		t.Fatalf("status %q", status)
	}
}

func TestExportProfileStatusTellsAboutCoordinates(t *testing.T) {
	export := profileExport{profile: &generated.DeviceProfile{}, coordinatesLeftOut: true}

	got := export.status("a.cfg")

	if want := "Exported profile to a.cfg. You left out the coordinates of the fixed position."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestProfileImportSummaryFollowsTheNode(t *testing.T) {
	profile := &generated.DeviceProfile{
		ModuleConfig: &generated.LocalModuleConfig{
			Tak:               &generated.ModuleConfig_TAKConfig{},
			Mqtt:              &generated.ModuleConfig_MQTTConfig{},
			TrafficManagement: &generated.ModuleConfig_TrafficManagementConfig{},
		},
	}
	old := app.NewNodeCapabilities(app.NodeCapabilitiesSource{
		Metadata: &generated.DeviceMetadata{FirmwareVersion: "2.7.26"},
	})
	if summary := buildDeviceProfileImportSummary(profile, false, old); !strings.Contains(summary, "Module sections: 1\n") {
		t.Fatalf("unexpected summary %q", summary)
	}

	const warning = "same identity"
	if summary := buildDeviceProfileSummary(profile); !strings.Contains(summary, "Module sections: 2\n") || strings.Contains(summary, warning) {
		t.Fatalf("unexpected summary %q", summary)
	}
	profile.Config = &generated.LocalConfig{Security: &generated.Config_SecurityConfig{PrivateKey: []byte{1}}}
	if summary := buildDeviceProfileSummary(profile); !strings.Contains(summary, warning) {
		t.Fatalf("no key warning in %q", summary)
	}
}

func TestProfileSkipNotesForMissingStrings(t *testing.T) {
	got := withSkippedSections("Done.", []app.NodeProfileSkip{
		{Section: app.NodeProfileSectionRingtone},
		{Section: app.NodeProfileSectionCannedMessages},
	})
	want := "Done. Left out: ringtone (the node doesn't provide it); canned messages (the node doesn't provide them)."
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// exportSpy reads a node with or without a fixed position, whose coordinates
// the service may know.
type exportSpy struct {
	nodeSettingsActionSpy
	fixed  bool
	known  bool
	err    error
	onRead func()
}

func (s *exportSpy) ExportProfile(ctx context.Context, _ app.NodeSettingsTarget) (*generated.DeviceProfile, error) {
	if s.onRead != nil {
		s.onRead()
	}
	profile := &generated.DeviceProfile{Config: &generated.LocalConfig{
		Position: &generated.Config_PositionConfig{FixedPosition: s.fixed},
	}}
	if s.fixed && s.known {
		latitude, longitude := int32(-338688197), int32(1512092955)
		profile.FixedPosition = &generated.Position{LatitudeI: &latitude, LongitudeI: &longitude}
	} else if s.fixed {
		app.ReportSkipped(ctx, app.NodeProfileSkip{Section: app.NodeProfileSectionFixedCoordinates})
	}

	return profile, s.err
}

type exportPage struct {
	window       fyne.Window
	button       *widget.Button
	importButton *widget.Button
	status       *widget.Label
	home         string
	nodeID       string
	errors       []error
	actions      *exportSpy
}

func newExportPage(t *testing.T, actions *exportSpy) *exportPage {
	t.Helper()
	skipGUIUnderRace(t)
	// The file dialog starts in the home directory.
	p := &exportPage{home: t.TempDir(), nodeID: "!00000001", actions: actions}
	t.Setenv("HOME", p.home)
	p.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	p.window.Resize(fyne.NewSize(900, 700))
	page := newNodeImportExportPage(RuntimeDependencies{
		Data:    DataDependencies{LocalNodeID: func() string { return p.nodeID }},
		Actions: ActionDependencies{NodeSettings: actions},
		UIHooks: UIHooks{
			CurrentWindow:   func() fyne.Window { return p.window },
			ShowErrorDialog: func(err error, _ fyne.Window) { p.errors = append(p.errors, err) },
		},
	})
	p.window.SetContent(page)
	p.button = mustFindButtonByText(t, page, "Export profile…")
	p.importButton = mustFindButtonByText(t, page, "Import profile…")
	p.status = mustFindLabelByPrefix(t, page, "Import and export")

	return p
}

// export taps the button and waits until the page asks something or gives up.
func (p *exportPage) export(t *testing.T) {
	t.Helper()
	fynetest.Tap(p.button)
	p.waitFor(t, func() bool { return p.window.Canvas().Overlays().Top() != nil || !p.button.Disabled() })
}

func (p *exportPage) waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out with status %q", p.status.Text)
		}
	}
}

// dialogObject finds a button or a checkbox in the open dialog.
func (p *exportPage) dialogObject(text string) fyne.CanvasObject {
	top := p.window.Canvas().Overlays().Top()
	if top == nil {
		return nil
	}
	for _, object := range fynetest.LaidOutObjects(top) {
		switch item := object.(type) {
		case *widget.Button:
			if item.Text == text {
				return item
			}
		case *widget.Check:
			if item.Text == text {
				return item
			}
		}
	}

	return nil
}

func (p *exportPage) tap(t *testing.T, text string) {
	t.Helper()
	object, ok := p.dialogObject(text).(fyne.Tappable)
	if !ok {
		t.Fatalf("no %q in the dialog", text)
	}
	object.Tapped(&fyne.PointEvent{})
}

// save accepts the file dialog and returns the written profile.
func (p *exportPage) save(t *testing.T) *generated.DeviceProfile {
	t.Helper()
	p.tap(t, "Save")
	p.waitFor(t, func() bool { return !p.button.Disabled() })
	files := p.files(t)
	if len(files) != 1 {
		t.Fatalf("files %v", files)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	profile, err := app.DecodeDeviceProfile(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	return profile
}

func (p *exportPage) files(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(p.home, "*.cfg"))
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	return files
}

func TestExportAsksAboutCoordinates(t *testing.T) {
	for _, include := range []bool{true, false} {
		t.Run(fmt.Sprintf("include %t", include), func(t *testing.T) {
			p := newExportPage(t, &exportSpy{fixed: true, known: true})
			p.export(t)
			check, ok := p.dialogObject("Include coordinates").(*widget.Check)
			if !ok || !check.Checked || !p.button.Disabled() || !p.importButton.Disabled() {
				t.Fatalf("no question with a checked box, status %q", p.status.Text)
			}
			check.SetChecked(include)

			p.tap(t, "Continue")
			profile := p.save(t)

			if got := profile.GetFixedPosition(); include != (got != nil) || include && got.GetLatitudeI() != -338688197 {
				t.Fatalf("fixed position %v", got)
			}
			if leftOut := strings.Contains(p.status.Text, "You left out"); leftOut == include {
				t.Fatalf("status %q", p.status.Text)
			}
			if strings.Contains(p.status.Text, "doesn't know its coordinates") {
				t.Fatalf("status %q", p.status.Text)
			}
		})
	}
}

func TestExportWithoutQuestion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fixed bool
		note  bool
	}{
		{name: "fixed position is off"},
		{name: "the coordinates are unknown", fixed: true, note: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newExportPage(t, &exportSpy{fixed: tc.fixed})
			p.export(t)
			if p.dialogObject("Include coordinates") != nil {
				t.Fatal("asked about coordinates")
			}
			profile := p.save(t)

			if profile.FixedPosition != nil || strings.Contains(p.status.Text, "doesn't know its coordinates") != tc.note {
				t.Fatalf("fixed position %v, status %q", profile.FixedPosition, p.status.Text)
			}
		})
	}
}

func TestExportCancelled(t *testing.T) {
	for name, taps := range map[string][]string{
		"at the question":    {"Cancel"},
		"at the file dialog": {"Continue", "Cancel"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newExportPage(t, &exportSpy{fixed: true, known: true})
			p.export(t)

			for _, text := range taps {
				p.tap(t, text)
			}

			if p.button.Disabled() || p.importButton.Disabled() || !strings.HasPrefix(p.status.Text, "Export cancelled") ||
				len(p.files(t)) != 0 || len(p.errors) != 0 {
				t.Fatalf("status %q, files %v, errors %v", p.status.Text, p.files(t), p.errors)
			}
		})
	}
}

func TestExportFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*exportPage)
		want string
	}{
		{name: "the read fails", set: func(p *exportPage) { p.actions.err = errors.New("boom") }, want: "boom"},
		{
			name: "another node is connected",
			set: func(p *exportPage) {
				p.actions.onRead = func() { p.nodeID = "!00000002" }
			},
			want: "connected node changed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newExportPage(t, &exportSpy{fixed: true, known: true})
			tc.set(p)

			p.export(t)
			p.waitFor(t, func() bool { return !p.button.Disabled() })

			if p.window.Canvas().Overlays().Top() != nil || len(p.errors) != 1 ||
				!strings.HasPrefix(p.status.Text, "Export failed: ") || !strings.Contains(p.status.Text, tc.want) {
				t.Fatalf("status %q, errors %v", p.status.Text, p.errors)
			}
		})
	}
}

func TestImportKeepsExportAway(t *testing.T) {
	p := newExportPage(t, &exportSpy{})

	fynetest.Tap(p.importButton)
	if !p.button.Disabled() || !p.importButton.Disabled() {
		t.Fatal("both buttons must be disabled")
	}
	p.tap(t, "Cancel")

	if p.button.Disabled() || p.importButton.Disabled() {
		t.Fatal("both buttons must be enabled again")
	}
}
