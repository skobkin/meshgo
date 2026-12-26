package main

import (
	"testing"
	"time"
)

func TestFormatHeard(t *testing.T) {
	t.Parallel()

	if got := formatHeard(time.Time{}); got != "unknown" {
		t.Errorf("unknown time: %q", got)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if got := formatHeard(at); got != "2026-01-02T03:04:05Z" {
		t.Errorf("time: %q", got)
	}
}
