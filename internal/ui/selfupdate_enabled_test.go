//go:build !no_selfupdate

package ui

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skobkin/go4updates/selfupdate"

	"github.com/skobkin/meshgo/internal/app"
)

func TestSetupSelfUpdate(t *testing.T) {
	target := filepath.Join(t.TempDir(), app.Name)
	backup := target + selfupdate.BackupSuffix

	for _, path := range []string{target, backup} {
		if err := os.WriteFile(path, []byte("binary"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	setup := setupSelfUpdate(target, slog.New(slog.DiscardHandler))

	if setup.guard == nil || setup.selfUpdate.Updater != setup.guard {
		t.Fatal("expected the dialog to update through the install guard")
	}

	if setup.selfUpdate.Disabled || setup.selfUpdate.Restart != nil || setup.selfUpdate.OnApplied != nil {
		t.Fatalf("self-update = %+v, want it enabled with nothing else set", setup.selfUpdate)
	}

	if err := setup.cleanup(context.Background()); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	// The cleanup works next to the given executable, not the running one.
	if _, err := os.Stat(backup); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("backup left behind: %v", err)
	}
}

func TestSetupSelfUpdateFailure(t *testing.T) {
	var buf bytes.Buffer

	// A relative target path is rejected by the library.
	setup := setupSelfUpdate(app.Name, slog.New(slog.NewTextHandler(&buf, nil)))

	if !setup.selfUpdate.Disabled || setup.selfUpdate.DisabledReason == "" {
		t.Fatalf("self-update = %+v, want it disabled with a reason", setup.selfUpdate)
	}

	if setup.selfUpdate.Updater != nil || setup.guard != nil {
		t.Fatalf("self-update = %+v, want no updater wiring", setup.selfUpdate)
	}

	if err := setup.cleanup(context.Background()); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	if !strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("log = %q, want a warning", buf.String())
	}
}

// The published archive names must keep matching the name self-update looks
// for.
func TestReleaseAssetNamesMatch(t *testing.T) {
	tests := []struct {
		name string
		goos string
	}{
		{name: "meshgo_0.22.1_linux_amd64.tar.gz", goos: "linux"},
		{name: "meshgo_0.22.1_windows_amd64.zip", goos: "windows"},
	}

	for _, tc := range tests {
		if !selfupdate.MatchAssetName(tc.name, app.Name, tc.goos, "amd64") {
			t.Errorf("asset %q does not match %s/amd64", tc.name, tc.goos)
		}
	}
}
