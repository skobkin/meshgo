package logging

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/skobkin/meshgo/internal/config"
)

func TestManagerConfigure_LogFileStillReceivesLogsWhenStdoutFails(t *testing.T) {
	origDefault := slog.Default()
	t.Cleanup(func() { slog.SetDefault(origDefault) })

	origStdout := os.Stdout
	t.Cleanup(func() { os.Stdout = origStdout })

	brokenStdout, err := os.CreateTemp(t.TempDir(), "broken-stdout-*")
	if err != nil {
		t.Fatalf("create broken stdout: %v", err)
	}
	if err := brokenStdout.Close(); err != nil {
		t.Fatalf("close broken stdout: %v", err)
	}
	os.Stdout = brokenStdout

	logPath := filepath.Join(t.TempDir(), "app.log")
	m := NewManager()
	t.Cleanup(func() { _ = m.Close() })

	if err := m.Configure(config.LoggingConfig{Level: "debug", LogToFile: true}, logPath); err != nil {
		t.Fatalf("configure manager: %v", err)
	}

	slog.Info("file must receive this message")

	if err := m.Close(); err != nil {
		t.Fatalf("close manager: %v", err)
	}

	cleanLogPath := filepath.Clean(logPath)
	// #nosec G304 -- logPath is created from t.TempDir() in this test.
	raw, err := os.ReadFile(cleanLogPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !bytes.Contains(raw, []byte("file must receive this message")) {
		t.Fatalf("log file does not contain test message, contents: %q", string(raw))
	}
}

// earlyLogger is made before any Configure, like the loggers in package variables.
var earlyLogger = slog.With("component", "early")

func TestManagerConfigure_EarlyLoggersFollowTheLevel(t *testing.T) {
	tests := map[string]struct {
		want, unwanted []string
	}{
		"debug": {want: []string{"early debug", "early info", "early warning"}},
		"info":  {want: []string{"early info", "early warning"}, unwanted: []string{"early debug"}},
		"warn":  {want: []string{"early warning"}, unwanted: []string{"early debug", "early info"}},
	}
	for level, tt := range tests {
		t.Run(level, func(t *testing.T) {
			origDefault, origLevel := slog.Default(), slog.SetLogLoggerLevel(slog.LevelInfo)
			t.Cleanup(func() {
				slog.SetDefault(origDefault)
				slog.SetLogLoggerLevel(origLevel)
			})
			logPath := filepath.Join(t.TempDir(), "app.log")
			m := NewManager()
			t.Cleanup(func() { _ = m.Close() })
			if err := m.Configure(config.LoggingConfig{Level: level, LogToFile: true}, logPath); err != nil {
				t.Fatalf("configure manager: %v", err)
			}

			earlyLogger.Debug("early debug")
			earlyLogger.Info("early info")
			earlyLogger.Warn("early warning")

			// #nosec G304 -- logPath is created from t.TempDir() in this test.
			raw, err := os.ReadFile(filepath.Clean(logPath))
			if err != nil {
				t.Fatalf("read log file: %v", err)
			}
			for _, text := range tt.want {
				if !bytes.Contains(raw, []byte(text)) {
					t.Errorf("no %q in %q", text, raw)
				}
			}
			for _, text := range tt.unwanted {
				if bytes.Contains(raw, []byte(text)) {
					t.Errorf("unexpected %q in %q", text, raw)
				}
			}
		})
	}
}

// Saving any setting configures the logging again, while the services keep the
// loggers they were started with.
func TestManagerConfigure_AgainKeepsTheFileOfEarlierLoggers(t *testing.T) {
	origDefault, origLevel := slog.Default(), slog.SetLogLoggerLevel(slog.LevelInfo)
	t.Cleanup(func() {
		slog.SetDefault(origDefault)
		slog.SetLogLoggerLevel(origLevel)
	})
	logPath := filepath.Join(t.TempDir(), "app.log")
	m := NewManager()
	t.Cleanup(func() { _ = m.Close() })
	configure := func(cfg config.LoggingConfig) {
		t.Helper()
		if err := m.Configure(cfg, logPath); err != nil {
			t.Fatalf("configure manager: %v", err)
		}
	}

	configure(config.LoggingConfig{Level: "debug", LogToFile: true})
	service := m.Logger("service")
	configure(config.LoggingConfig{Level: "debug", LogToFile: true})
	service.Debug("after the same settings")
	configure(config.LoggingConfig{Level: "info", LogToFile: true})
	service.Info("after another level")
	slog.Info("from the new logger")
	configure(config.LoggingConfig{Level: "info"})
	service.Info("after the file was turned off")

	// #nosec G304 -- logPath is created from t.TempDir() in this test.
	raw, err := os.ReadFile(filepath.Clean(logPath))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	for _, text := range []string{"after the same settings", "after another level", "from the new logger"} {
		if !bytes.Contains(raw, []byte(text)) {
			t.Errorf("no %q in %q", text, raw)
		}
	}
	if bytes.Contains(raw, []byte("after the file was turned off")) {
		t.Errorf("the file is still written: %q", raw)
	}
}

func TestManagerConfigure_AgainRecreatesADeletedFile(t *testing.T) {
	origDefault, origLevel := slog.Default(), slog.SetLogLoggerLevel(slog.LevelInfo)
	t.Cleanup(func() {
		slog.SetDefault(origDefault)
		slog.SetLogLoggerLevel(origLevel)
	})
	logPath := filepath.Join(t.TempDir(), "app.log")
	m := NewManager()
	t.Cleanup(func() { _ = m.Close() })
	cfg := config.LoggingConfig{Level: "info", LogToFile: true}
	if err := m.Configure(cfg, logPath); err != nil {
		t.Fatalf("configure manager: %v", err)
	}
	if err := os.Remove(logPath); err != nil {
		t.Skipf("the system keeps an open file: %v", err)
	}

	if err := m.Configure(cfg, logPath); err != nil {
		t.Fatalf("configure manager again: %v", err)
	}
	slog.Info("after the deletion")

	// #nosec G304 -- logPath is created from t.TempDir() in this test.
	raw, err := os.ReadFile(filepath.Clean(logPath))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !bytes.Contains(raw, []byte("after the deletion")) {
		t.Errorf("the new file misses the message: %q", raw)
	}
}

// Services keep the loggers which they were given at the start.
func TestManagerConfigure_LoggersMadeBeforeFollowChanges(t *testing.T) {
	origDefault, origLevel := slog.Default(), slog.SetLogLoggerLevel(slog.LevelInfo)
	t.Cleanup(func() {
		slog.SetDefault(origDefault)
		slog.SetLogLoggerLevel(origLevel)
	})
	logPath := filepath.Join(t.TempDir(), "app.log")
	m := NewManager()
	t.Cleanup(func() { _ = m.Close() })
	service := m.Logger("service")
	configure := func(cfg config.LoggingConfig) {
		t.Helper()
		if err := m.Configure(cfg, logPath); err != nil {
			t.Fatalf("configure manager: %v", err)
		}
	}

	// Writes go on while the settings change.
	var writers sync.WaitGroup
	stop := make(chan struct{})
	writers.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				service.Info("meanwhile")
			}
		}
	})
	configure(config.LoggingConfig{Level: "info", LogToFile: true})
	service.Debug("too early for debug")
	configure(config.LoggingConfig{Level: "debug", LogToFile: true})
	service.Debug("after turning on debug")
	configure(config.LoggingConfig{Level: "error", LogToFile: true})
	service.Warn("after turning the level up")
	configure(config.LoggingConfig{Level: "info"})
	service.Error("after turning the file off")
	configure(config.LoggingConfig{Level: "info", LogToFile: true})
	service.Info("after turning the file on again")
	close(stop)
	writers.Wait()

	// #nosec G304 -- logPath is created from t.TempDir() in this test.
	raw, err := os.ReadFile(filepath.Clean(logPath))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	for _, text := range []string{"after turning on debug", "after turning the file on again", "component=service"} {
		if !bytes.Contains(raw, []byte(text)) {
			t.Errorf("no %q in the file", text)
		}
	}
	for _, text := range []string{"too early for debug", "after turning the level up", "after turning the file off"} {
		if bytes.Contains(raw, []byte(text)) {
			t.Errorf("unexpected %q in the file", text)
		}
	}
}

func TestManagerConfigure_FailureLeavesEverythingAsItWas(t *testing.T) {
	origDefault, origLevel := slog.Default(), slog.SetLogLoggerLevel(slog.LevelInfo)
	t.Cleanup(func() {
		slog.SetDefault(origDefault)
		slog.SetLogLoggerLevel(origLevel)
	})
	logPath := filepath.Join(t.TempDir(), "app.log")
	m := NewManager()
	t.Cleanup(func() { _ = m.Close() })
	if err := m.Configure(config.LoggingConfig{Level: "info", LogToFile: true}, logPath); err != nil {
		t.Fatalf("configure manager: %v", err)
	}
	service := m.Logger("service")

	// A directory can't be opened as a log file.
	if err := m.Configure(config.LoggingConfig{Level: "debug", LogToFile: true}, t.TempDir()); err == nil {
		t.Fatal("a directory was taken for a log file")
	}
	service.Debug("debug after the failure")
	service.Info("info after the failure")

	// #nosec G304 -- logPath is created from t.TempDir() in this test.
	raw, err := os.ReadFile(filepath.Clean(logPath))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !bytes.Contains(raw, []byte("info after the failure")) {
		t.Errorf("the previous file is no longer written: %q", raw)
	}
	if bytes.Contains(raw, []byte("debug after the failure")) {
		t.Errorf("the level has changed: %q", raw)
	}
}
