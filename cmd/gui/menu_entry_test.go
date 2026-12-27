package main

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/platform"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui"
)

type fakeLauncherManager struct {
	requests []platform.LauncherRequest
	result   platform.LauncherResult
	err      error
}

func (f *fakeLauncherManager) Sync(req platform.LauncherRequest) (platform.LauncherResult, error) {
	f.requests = append(f.requests, req)

	return f.result, f.err
}

func (f *fakeLauncherManager) assertLast(t *testing.T, count int, icon config.ApplicationIcon) {
	t.Helper()
	if len(f.requests) != count {
		t.Fatalf("%d syncs, want %d", len(f.requests), count)
	}
	req := f.requests[count-1]
	if !bytes.Equal(req.Icon, resources.LauncherIconSVG(icon)) {
		t.Errorf("sync %d: not the icon of %q", count, icon)
	}
}

// menuDeps is a runtime whose stored config has the icon; save replaces OnSave.
func menuDeps(icon config.ApplicationIcon, stored *config.AppConfig, save func(config.AppConfig) error) *ui.RuntimeDependencies {
	*stored = config.Default()
	stored.UI.ApplicationIcon = icon

	return &ui.RuntimeDependencies{
		Data: ui.DataDependencies{
			Config:        *stored,
			CurrentConfig: func() config.AppConfig { return *stored },
		},
		Actions: ui.ActionDependencies{OnSave: save},
	}
}

func lastIcon() config.ApplicationIcon {
	icons := config.ApplicationIcons()

	return icons[len(icons)-1].ID
}

func TestKeepMenuEntryRequest(t *testing.T) {
	tests := []struct {
		name            string
		executable      string
		version         string
		managed         bool
		release         bool
		result          platform.LauncherResult
		synchronization error
	}{
		{
			name: "release", executable: "/home/u/bin/meshgo", version: "1.2.3", release: true,
			result: platform.LauncherResult{IconWritten: true, EntryWritten: true},
		},
		{name: "dev version", executable: "/home/u/bin/meshgo", version: "dev"},
		{name: "managed build", executable: "/home/u/bin/meshgo", version: "1.2.3", release: true, managed: true},
		{
			name: "executable unknown", version: "1.2.3", release: true,
			result: platform.LauncherResult{Skipped: platform.LauncherSkipExecutableMissing},
		},
		{name: "sync error", version: "1.2.3", release: true, synchronization: errors.New("read-only")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := &fakeLauncherManager{result: tt.result, err: tt.synchronization}
			var stored config.AppConfig
			dep := menuDeps(lastIcon(), &stored, nil)

			keepMenuEntry(dep, manager, tt.executable, tt.version, tt.managed)

			manager.assertLast(t, 1, lastIcon())
			req := manager.requests[0]
			if req.Executable != tt.executable || req.Release != tt.release || req.Managed != tt.managed {
				t.Errorf("request %q release %t managed %t", req.Executable, req.Release, req.Managed)
			}
			icons := config.ApplicationIcons()
			if len(req.KnownIcons) != len(icons) {
				t.Fatalf("%d known icons for %d icons", len(req.KnownIcons), len(icons))
			}
			for _, icon := range icons {
				svg := resources.LauncherIconSVG(icon.ID)
				if !slices.ContainsFunc(req.KnownIcons, func(known []byte) bool { return bytes.Equal(known, svg) }) {
					t.Errorf("%q is not known", icon.ID)
				}
			}
			if dep.Actions.OnSave != nil {
				t.Error("a save action appeared")
			}
		})
	}
}

func TestKeepMenuEntrySyncsAfterSave(t *testing.T) {
	next := lastIcon()
	tests := []struct {
		name    string
		err     error
		written bool
		syncErr error
	}{
		{name: "saved", written: true},
		{name: "failed before the write", err: errors.New("disk full")},
		{name: "failed after the write", err: errors.New("transport"), written: true},
		{name: "sync fails too", err: errors.New("transport"), written: true, syncErr: errors.New("read-only")},
		{name: "only the sync fails", written: true, syncErr: errors.New("read-only")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := &fakeLauncherManager{}
			var stored config.AppConfig
			dep := menuDeps(config.DefaultApplicationIcon, &stored, func(cfg config.AppConfig) error {
				if tt.written {
					stored = cfg
				}

				return tt.err
			})
			keepMenuEntry(dep, manager, "/home/u/bin/meshgo", "1.2.3", false)
			manager.assertLast(t, 1, config.DefaultApplicationIcon)
			manager.err = tt.syncErr

			cfg := stored
			cfg.UI.ApplicationIcon = next
			// The very error of the save, not a wrapped or replaced one.
			if err := dep.Actions.OnSave(cfg); err != tt.err { //nolint:errorlint
				t.Errorf("save returned %v, want %v", err, tt.err)
			}

			want := config.DefaultApplicationIcon
			if tt.written {
				want = next
			}
			manager.assertLast(t, 2, want)
		})
	}
}
