package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRelaunchStartsExecutableWithoutArguments(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "meshgo")

	var started []*exec.Cmd
	err := relaunch(executable, func(cmd *exec.Cmd) error {
		started = append(started, cmd)

		return nil
	})
	if err != nil {
		t.Fatalf("relaunch: %v", err)
	}

	if len(started) != 1 {
		t.Fatalf("expected one start, got %d", len(started))
	}
	cmd := started[0]
	if cmd.Path != executable || len(cmd.Args) != 1 || cmd.Args[0] != executable {
		t.Fatalf("expected bare %q, got path %q with args %q", executable, cmd.Path, cmd.Args)
	}
}

func TestRelaunchReturnsStartFailure(t *testing.T) {
	errStart := errors.New("exec format error")
	executable := filepath.Join(t.TempDir(), "meshgo")

	err := relaunch(executable, func(*exec.Cmd) error { return errStart })
	if !errors.Is(err, errStart) {
		t.Fatalf("expected wrapped start failure, got %v", err)
	}
}
