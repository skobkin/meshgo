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
	// Assigned only when usable, as an invalid handle makes the start fail.
	if usableStream(os.Stdout) {
		cmd.Stdout = os.Stdout
	}
	if usableStream(os.Stderr) {
		cmd.Stderr = os.Stderr
	}

	if err := start(cmd); err != nil {
		return fmt.Errorf("start %s: %w", executable, err)
	}

	return nil
}

// usableStream reports whether a child process can inherit stream. A Windows
// GUI process may have been started with standard handles that are not valid.
func usableStream(stream *os.File) bool {
	_, err := stream.Stat()

	return err == nil
}

// reportRestartFailure reports a failed relaunch. It is called after the app's
// log file has been closed, so it also writes to stderr.
func reportRestartFailure(err error) {
	slog.Error("restart app", "error", err)

	_, _ = fmt.Fprintf(os.Stderr, "meshgo: restart: %v\n", err)
}
