package ui

import (
	"log/slog"
	"strings"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

var appLogger = slog.With("component", "ui.app")

// Run runs the UI until the application exits. restart reports that the user
// chose to restart after an update: the caller has to start the new version
// once it has released what this instance holds.
func Run(dep RuntimeDependencies) (restart bool, err error) {
	return runWithApp(dep, newFyneApp())
}

func initialConnStatus(dep RuntimeDependencies) busmsg.ConnectionStatus {
	return meshapp.ConnectionStatusFromConfig(dep.Data.Config.Connection)
}

func resolveInitialConnStatus(dep RuntimeDependencies) busmsg.ConnectionStatus {
	fallback := initialConnStatus(dep)
	status, ok := currentConnStatus(dep)
	if !ok || status.State == "" {
		return fallback
	}
	if strings.TrimSpace(status.TransportName) == "" {
		status.TransportName = fallback.TransportName
	}
	if strings.TrimSpace(status.Target) == "" {
		status.Target = fallback.Target
	}

	return status
}

func currentConnStatus(dep RuntimeDependencies) (busmsg.ConnectionStatus, bool) {
	if dep.Data.CurrentConnStatus == nil {
		return busmsg.ConnectionStatus{}, false
	}

	return dep.Data.CurrentConnStatus()
}
