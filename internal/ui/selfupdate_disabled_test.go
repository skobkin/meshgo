//go:build no_selfupdate

package ui

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/skobkin/meshgo/internal/app"
)

func TestSetupSelfUpdateDisabledBuild(t *testing.T) {
	setup := setupSelfUpdate(filepath.Join(t.TempDir(), app.Name), slog.New(slog.DiscardHandler))

	if !setup.selfUpdate.Disabled || setup.selfUpdate.DisabledReason != "Updates are managed by your package manager." {
		t.Fatalf("self-update = %+v, want it disabled with a reason", setup.selfUpdate)
	}

	if setup.selfUpdate.Updater != nil || setup.selfUpdate.Restart != nil || setup.guard != nil {
		t.Fatalf("self-update = %+v, want no updater wiring", setup.selfUpdate)
	}

	if err := setup.cleanup(context.Background()); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
}
