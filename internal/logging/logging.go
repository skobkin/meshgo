package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/skobkin/meshgo/internal/config"
)

// Manager owns app logger configuration and optional log file lifecycle.
type Manager struct {
	// mu serializes Configure and Close.
	mu sync.Mutex
	// All loggers share one handler for the life of the manager, so that those
	// handed out before follow a change of the level or the file.
	level  slog.LevelVar
	out    *output
	logger *slog.Logger
}

func NewManager() *Manager {
	m := &Manager{out: &output{stdout: os.Stdout}}
	m.logger = slog.New(slog.NewTextHandler(m.out, &slog.HandlerOptions{Level: &m.level}))

	return m
}

// Configure applies the level and the log file. On failure both stay as they were.
func (m *Manager) Configure(cfg config.LoggingConfig, filePath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	level, err := parseLevel(cfg.Level)
	if err != nil {
		return err
	}

	cleanPath := filepath.Clean(filePath)
	var file *os.File
	if cfg.LogToFile {
		file = m.out.current()
		// An open file is kept if it is still the one to use. One which was
		// deleted or moved meanwhile isn't.
		if file == nil || !isFileAt(file, cleanPath) {
			// #nosec G304 -- path is resolved by app runtime and points to user config dir.
			file, err = os.OpenFile(cleanPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				return fmt.Errorf("open log file: %w", err)
			}
		}
	}

	if previous := m.out.swap(file); previous != nil && previous != file {
		_ = previous.Close()
	}
	m.level.Set(level)
	slog.SetDefault(m.logger)
	// Loggers in package variables are made before this and write through the log
	// package, which has a level of its own.
	slog.SetLogLoggerLevel(level)

	return nil
}

func (m *Manager) Logger(component string) *slog.Logger {
	return m.logger.With("component", component)
}

func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if file := m.out.swap(nil); file != nil {
		return file.Close()
	}

	return nil
}

// output writes to stdout and, if set, to the log file.
type output struct {
	mu     sync.Mutex
	stdout io.Writer
	file   *os.File
}

func (o *output) current() *os.File {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.file
}

func (o *output) swap(file *os.File) (previous *os.File) {
	o.mu.Lock()
	defer o.mu.Unlock()
	previous, o.file = o.file, file

	return previous
}

// Write succeeds if one destination takes the data: a closed stdout must not
// keep it from the file.
func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	_, err := o.stdout.Write(p)
	if o.file != nil {
		if _, fileErr := o.file.Write(p); fileErr == nil {
			err = nil
		}
	}
	if err != nil {
		return 0, err
	}

	return len(p), nil
}

// isFileAt tells whether the path still leads to the open file.
func isFileAt(file *os.File, path string) bool {
	opened, err := file.Stat()
	if err != nil {
		return false
	}
	current, err := os.Stat(path)

	return err == nil && os.SameFile(opened, current)
}

func parseLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("unsupported log level: %q", raw)
	}
}
