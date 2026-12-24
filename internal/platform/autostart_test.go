package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeAutostartMode(t *testing.T) {
	if got := normalizeAutostartMode(AutostartModeBackground); got != AutostartModeBackground {
		t.Fatalf("expected %q, got %q", AutostartModeBackground, got)
	}
	if got := normalizeAutostartMode(AutostartMode("invalid")); got != AutostartModeNormal {
		t.Fatalf("expected invalid mode to normalize to %q, got %q", AutostartModeNormal, got)
	}
}

func TestLaunchArgsForMode(t *testing.T) {
	if got := launchArgsForMode(AutostartModeNormal); len(got) != 0 {
		t.Fatalf("expected no args for normal mode, got %#v", got)
	}

	got := launchArgsForMode(AutostartModeBackground)
	if len(got) != 1 || got[0] != startHiddenArg {
		t.Fatalf("unexpected args for background mode: %#v", got)
	}
}

func TestResolveExecutablePath(t *testing.T) {
	path, err := ResolveExecutablePath()
	if err != nil {
		t.Fatalf("resolve executable path: %v", err)
	}
	if !filepath.IsAbs(path) {
		t.Fatalf("expected absolute path, got %q", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected existing path: %v", err)
	}
}
