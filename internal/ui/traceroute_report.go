package ui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// formatTracerouteResults builds the text report that is copied to the clipboard.
func formatTracerouteResults(update busmsg.TracerouteUpdate, nodeStore *domain.NodeStore) string {
	lines := []string{
		"Route traced toward destination:",
		cmp.Or(formatTraceroutePath(update.ForwardRoute, update.ForwardSNR, nodeStore), "No outbound route received"),
		"",
		"Route traced back to us:",
		cmp.Or(formatTraceroutePath(update.ReturnRoute, update.ReturnSNR, nodeStore), "No return route received"),
	}

	return strings.Join(lines, "\n")
}

// formatTraceroutePath returns an empty string for an empty route.
func formatTraceroutePath(nodeIDs []string, signals []int32, nodeStore *domain.NodeStore) string {
	if len(nodeIDs) == 0 {
		return ""
	}
	effectiveSignals := tracerouteHopSNRs(len(nodeIDs)-1, signals)

	lines := make([]string, 0, len(nodeIDs)*2)
	lines = append(lines, "■ "+tracerouteNodeDisplay(nodeIDs[0], nodeStore))
	for i := 1; i < len(nodeIDs); i++ {
		lines = append(lines, fmt.Sprintf("⇊ %s", tracerouteHopSignalLabel(effectiveSignals[i-1])))
		lines = append(lines, "■ "+tracerouteNodeDisplay(nodeIDs[i], nodeStore))
	}

	return strings.Join(lines, "\n")
}

func tracerouteHopSignalLabel(raw int32) string {
	if raw == tracerouteUnknownSNR {
		return "SNR: ?"
	}

	return fmt.Sprintf("SNR: %.2f dB", float64(raw)/4)
}

func tracerouteNodeDisplay(nodeID string, nodeStore *domain.NodeStore) string {
	id := strings.TrimSpace(nodeID)
	if id == "" {
		return "unknown"
	}
	if nodeStore == nil {
		return id
	}
	node, ok := nodeStore.Get(id)
	if !ok {
		return id
	}
	display := strings.TrimSpace(nodeDetailedName(node))
	if display == "" || display == id {
		return id
	}

	return fmt.Sprintf("%s (%s)", display, id)
}
