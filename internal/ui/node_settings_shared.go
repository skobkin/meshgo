package ui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const (
	nodeSettingsOpTimeout = 12 * time.Second
	// A save reads the node's settings before it writes them.
	nodeSettingsSaveTimeout = 2 * nodeSettingsOpTimeout
)

// nodeSettingsUnconfirmedStatus is for a save which app.ErrSaveUnconfirmed ends.
const nodeSettingsUnconfirmedStatus = "No confirmation from the node. If it restarts, press Reload once it is " +
	"connected again to check the settings. If it doesn't come back, restart it by hand."

// nodeSettingsRemoteUnconfirmedStatus is the same for a node reached over the
// mesh, which the user can't watch or restart.
const nodeSettingsRemoteUnconfirmedStatus = "No confirmation from the remote node, so the settings may or may not " +
	"have been saved. Press Reload to check them once it answers."

// nodeSettingsSaveFailureStatus tells what err, which has ended a save, means
// for it.
func nodeSettingsSaveFailureStatus(target app.NodeSettingsTarget, err error) string {
	switch {
	case !errors.Is(err, app.ErrSaveUnconfirmed):
		return "Save failed: " + err.Error()
	case target.IsLocal:
		return nodeSettingsUnconfirmedStatus
	default:
		return nodeSettingsRemoteUnconfirmedStatus
	}
}

var nodeSettingsTabLogger = slog.With("component", "ui.node_settings_tab")

type nodeSettingsSaveGate struct {
	mu   sync.Mutex
	page string
}

func (g *nodeSettingsSaveGate) TryAcquire(page string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(g.page) != "" {
		return false
	}
	g.page = strings.TrimSpace(page)

	return true
}

func (g *nodeSettingsSaveGate) Release(page string) {
	g.mu.Lock()
	if strings.TrimSpace(g.page) == strings.TrimSpace(page) {
		g.page = ""
	}
	g.mu.Unlock()
}

func (g *nodeSettingsSaveGate) ActivePage() string {
	g.mu.Lock()
	active := g.page
	g.mu.Unlock()

	return active
}

func localNodeSnapshot(dep RuntimeDependencies) app.LocalNodeSnapshot {
	if dep.Data.LocalNodeSnapshot != nil {
		snapshot := dep.Data.LocalNodeSnapshot()
		snapshot.ID = strings.TrimSpace(snapshot.ID)
		if snapshot.ID != "" && strings.TrimSpace(snapshot.Node.NodeID) == "" {
			snapshot.Node.NodeID = snapshot.ID
		}

		return snapshot
	}

	if dep.Data.LocalNodeID == nil {
		return app.LocalNodeSnapshot{}
	}
	id := strings.TrimSpace(dep.Data.LocalNodeID())
	if id == "" {
		return app.LocalNodeSnapshot{}
	}

	snapshot := app.LocalNodeSnapshot{
		ID:   id,
		Node: domain.Node{NodeID: id},
	}
	if dep.Data.NodeStore == nil {
		return snapshot
	}
	node, ok := dep.Data.NodeStore.Get(id)
	if !ok {
		return snapshot
	}
	if strings.TrimSpace(node.NodeID) == "" {
		node.NodeID = id
	}
	snapshot.Node = node
	snapshot.Present = true

	return snapshot
}

func isNodeSettingsConnected(dep RuntimeDependencies) bool {
	if dep.Data.CurrentConnStatus == nil {
		return false
	}
	status, known := dep.Data.CurrentConnStatus()
	if !known {
		return false
	}

	return status.State == busmsg.ConnectionStateConnected
}

func localNodeSettingsTarget(dep RuntimeDependencies) (app.NodeSettingsTarget, bool) {
	nodeID := localNodeSnapshot(dep).ID
	if nodeID == "" {
		return app.NodeSettingsTarget{}, false
	}

	return app.NodeSettingsTarget{NodeID: nodeID, IsLocal: true}, true
}

func copyTextToClipboard(value string) error {
	app := fyne.CurrentApp()
	if app == nil || app.Clipboard() == nil {
		return fmt.Errorf("clipboard is unavailable")
	}

	app.Clipboard().SetContent(value)

	return nil
}

func orUnknown(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "unknown"
	}

	return v
}

// newNodeSettingsSaveContext returns the context of a save and the report of what
// the node says about it.
func newNodeSettingsSaveContext(timeout time.Duration) (context.Context, context.CancelFunc, *app.SaveReport) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	ctx, report := app.WithSaveReport(ctx)

	return ctx, cancel, report
}

// withSaveWarnings adds the node's warnings to the status of a save: the node may
// have rejected a change which it has acknowledged.
func withSaveWarnings(status string, report *app.SaveReport) string {
	warnings := report.Warnings()
	if len(warnings) == 0 {
		return status
	}

	return status + " Node warning: " + strings.Join(warnings, "; ")
}
