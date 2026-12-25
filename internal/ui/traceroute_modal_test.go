package ui

import (
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestTracerouteProgressValue_CompletedAlwaysFull(t *testing.T) {
	update := busmsg.TracerouteUpdate{Status: busmsg.TracerouteStatusCompleted}
	if got := tracerouteProgressValue(update, 5*time.Second); got != 1 {
		t.Fatalf("expected completed progress to be full, got %f", got)
	}
}

func TestTracerouteProgressValue_ClampsBounds(t *testing.T) {
	update := busmsg.TracerouteUpdate{Status: busmsg.TracerouteStatusProgress}
	if got := tracerouteProgressValue(update, -1*time.Second); got != 0 {
		t.Fatalf("expected negative progress clamp to 0, got %f", got)
	}
	if got := tracerouteProgressValue(update, app.DefaultTracerouteRequestTimeout*2); got != 1 {
		t.Fatalf("expected over-time progress clamp to 1, got %f", got)
	}
}

func TestIsTracerouteCopyAvailable(t *testing.T) {
	if isTracerouteCopyAvailable(busmsg.TracerouteStatusStarted) {
		t.Fatalf("copy must be unavailable while traceroute is started")
	}
	if isTracerouteCopyAvailable(busmsg.TracerouteStatusProgress) {
		t.Fatalf("copy must be unavailable while traceroute is in progress")
	}
	if !isTracerouteCopyAvailable(busmsg.TracerouteStatusCompleted) {
		t.Fatalf("copy must be available when traceroute is completed")
	}
	if !isTracerouteCopyAvailable(busmsg.TracerouteStatusFailed) {
		t.Fatalf("copy must be available when traceroute failed")
	}
	if !isTracerouteCopyAvailable(busmsg.TracerouteStatusTimedOut) {
		t.Fatalf("copy must be available when traceroute timed out")
	}
}

func TestTracerouteStatusText(t *testing.T) {
	cases := []struct {
		name   string
		status busmsg.TracerouteStatus
		want   string
	}{
		{name: "started", status: busmsg.TracerouteStatusStarted, want: "Started"},
		{name: "progress", status: busmsg.TracerouteStatusProgress, want: "Waiting"},
		{name: "completed", status: busmsg.TracerouteStatusCompleted, want: "Complete"},
		{name: "failed", status: busmsg.TracerouteStatusFailed, want: "Failed"},
		{name: "timed out", status: busmsg.TracerouteStatusTimedOut, want: "Timed out"},
		{name: "unknown", status: "unknown", want: "Update"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			update := busmsg.TracerouteUpdate{Status: tc.status}
			if got := tracerouteStatusText(update); got != tc.want {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}
}
