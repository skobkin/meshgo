package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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
		"Fixed position is on, but its coordinates aren't exported."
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
	written := false
	status, err := exportProfileStatus(&profileSpy{}, app.NodeSettingsTarget{}, "a.cfg", func([]byte) error {
		written = true

		return nil
	})

	if err != nil || !written || !strings.HasPrefix(status, "Exported profile to a.cfg.") || !strings.Contains(status, "Left out: TAK settings") {
		t.Fatalf("status %q, error %v, written %t", status, err, written)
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
