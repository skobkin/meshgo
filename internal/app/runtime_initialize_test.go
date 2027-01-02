package app

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/skobkin/meshgo/internal/config"
)

func TestInitialize_StartsWithoutAUsableLogFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the user's directories are only redirected on Linux")
	}
	origDefault, origLevel := slog.Default(), slog.SetLogLoggerLevel(slog.LevelInfo)
	t.Cleanup(func() {
		slog.SetDefault(origDefault)
		slog.SetLogLoggerLevel(origLevel)
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	paths, err := ResolvePaths()
	if err != nil {
		t.Fatalf("resolve paths: %v", err)
	}
	cfg := config.Default()
	cfg.Logging = config.LoggingConfig{Level: "debug", LogToFile: true}
	if err := config.Save(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	// A directory can't be opened as a log file.
	if err := os.MkdirAll(paths.LogFile, 0o750); err != nil {
		t.Fatalf("block the log file: %v", err)
	}

	rt, err := Initialize(t.Context())
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	if !rt.Core.LogManager.Logger("test").Enabled(t.Context(), slog.LevelDebug) {
		t.Fatal("the configured level was not applied")
	}
}
