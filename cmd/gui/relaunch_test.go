package main

import (
	"errors"
	"os"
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

func TestRelaunchSkipsUnusableStreams(t *testing.T) {
	closed, err := os.Create(filepath.Join(t.TempDir(), "closed"))
	if err != nil {
		t.Fatalf("create stream: %v", err)
	}
	if err := closed.Close(); err != nil {
		t.Fatalf("close stream: %v", err)
	}
	usable, err := os.Create(filepath.Join(t.TempDir(), "usable"))
	if err != nil {
		t.Fatalf("create stream: %v", err)
	}
	t.Cleanup(func() { _ = usable.Close() })

	stdout, stderr := os.Stdout, os.Stderr
	t.Cleanup(func() { os.Stdout, os.Stderr = stdout, stderr })
	os.Stdout, os.Stderr = closed, usable

	err = relaunch(filepath.Join(t.TempDir(), "meshgo"), func(cmd *exec.Cmd) error {
		if cmd.Stdout != nil {
			t.Errorf("expected unusable stdout to be left out, got %v", cmd.Stdout)
		}
		if cmd.Stderr != usable {
			t.Errorf("expected usable stderr to be inherited, got %v", cmd.Stderr)
		}

		return nil
	})
	if err != nil {
		t.Fatalf("relaunch: %v", err)
	}
}
