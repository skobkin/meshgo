package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
)

// relaunch starts executable without waiting for it.
//
// No arguments are passed: the restart is requested from a visible window, so
// --start-hidden must not be repeated.
func relaunch(executable string, start func(*exec.Cmd) error) error {
	// #nosec G204 -- restarting this very program.
	cmd := exec.Command(executable)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := start(cmd); err != nil {
		return fmt.Errorf("start %s: %w", executable, err)
	}

	return nil
}

// reportRestartFailure reports a failed relaunch. It is called after the app's
// log file has been closed, so it also writes to stderr.
func reportRestartFailure(err error) {
	slog.Error("restart app", "error", err)

	_, _ = fmt.Fprintf(os.Stderr, "meshgo: restart: %v\n", err)
}
