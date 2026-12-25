package ui

import (
	"testing"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestTracerouteHopSignalLabel(t *testing.T) {
	if got := tracerouteHopSignalLabel(-128); got != "SNR: ?" {
		t.Fatalf("expected unknown marker, got %q", got)
	}
	if got := tracerouteHopSignalLabel(22); got != "SNR: 5.50 dB" {
		t.Fatalf("unexpected SNR label: %q", got)
	}
	if got := tracerouteHopSignalLabel(-101); got != "SNR: -25.25 dB" {
		t.Fatalf("unexpected SNR label: %q", got)
	}
}

func TestFormatTracerouteResults(t *testing.T) {
	tests := []struct {
		name   string
		update busmsg.TracerouteUpdate
		want   string
	}{
		{
			name: "populated",
			update: busmsg.TracerouteUpdate{
				ForwardRoute: []string{tracerouteFixtureLocalID, tracerouteFixtureUnstoredID, tracerouteFixtureTargetID},
				ForwardSNR:   []int32{-43, -128},
				ReturnRoute:  []string{tracerouteFixtureTargetID, "!ffffffff", "", tracerouteFixtureLocalID},
				ReturnSNR:    []int32{-33},
			},
			want: "Route traced toward destination:\n" +
				"■ [smp] SMP (!d4c15d14)\n" +
				"⇊ SNR: -10.75 dB\n" +
				"■ !dc96475a\n" +
				"⇊ SNR: ?\n" +
				"■ [omv] omavel (!0acb125c)\n" +
				"\n" +
				"Route traced back to us:\n" +
				"■ [omv] omavel (!0acb125c)\n" +
				"⇊ SNR: ?\n" +
				"■ !ffffffff\n" +
				"⇊ SNR: ?\n" +
				"■ unknown\n" +
				"⇊ SNR: ?\n" +
				"■ [smp] SMP (!d4c15d14)",
		},
		{
			name: "missing return",
			update: busmsg.TracerouteUpdate{
				ForwardRoute: []string{tracerouteFixtureLocalID, tracerouteFixtureTargetID},
				ForwardSNR:   []int32{-49},
			},
			want: "Route traced toward destination:\n" +
				"■ [smp] SMP (!d4c15d14)\n" +
				"⇊ SNR: -12.25 dB\n" +
				"■ [omv] omavel (!0acb125c)\n" +
				"\n" +
				"Route traced back to us:\n" +
				"No return route received",
		},
		{
			name: "no routes",
			want: "Route traced toward destination:\n" +
				"No outbound route received\n" +
				"\n" +
				"Route traced back to us:\n" +
				"No return route received",
		},
	}

	store := tracerouteFixtureStore()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatTracerouteResults(tc.update, store); got != tc.want {
				t.Fatalf("unexpected report:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
