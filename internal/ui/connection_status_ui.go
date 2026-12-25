package ui

import (
	"fmt"
	"strings"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
)

type connectionStatusPresenter struct {
	window         fyne.Window
	statusLabel    *widget.Label
	sidebarIcon    *widget.Icon
	localShortName func() string

	mu       sync.RWMutex
	current  busmsg.ConnectionStatus
	download busmsg.DownloadStatus
}

func newConnectionStatusPresenter(
	window fyne.Window,
	statusLabel *widget.Label,
	initialStatus busmsg.ConnectionStatus,
	initialVariant fyne.ThemeVariant,
	localShortName func() string,
) *connectionStatusPresenter {
	ready := busmsg.DownloadStatus{ChannelsReady: true}
	presenter := &connectionStatusPresenter{
		window:         window,
		statusLabel:    statusLabel,
		sidebarIcon:    widget.NewIcon(resources.UIIconResource(sidebarStatusIcon(initialStatus, ready), initialVariant)),
		localShortName: localShortName,
		current:        initialStatus,
		download:       ready,
	}
	presenter.applyUI(initialStatus, initialVariant)

	return presenter
}

func (p *connectionStatusPresenter) SidebarIcon() *widget.Icon {
	return p.sidebarIcon
}

func (p *connectionStatusPresenter) Set(status busmsg.ConnectionStatus, variant fyne.ThemeVariant) {
	p.mu.Lock()
	p.current = status
	p.mu.Unlock()
	p.applyUI(status, variant)
}

// SetDownload updates the icon, the only thing here which depends on the download.
func (p *connectionStatusPresenter) SetDownload(download busmsg.DownloadStatus, variant fyne.ThemeVariant) {
	p.mu.Lock()
	p.download = download
	p.mu.Unlock()
	p.ApplyTheme(variant)
}

func (p *connectionStatusPresenter) Refresh(variant fyne.ThemeVariant) {
	p.mu.RLock()
	status := p.current
	p.mu.RUnlock()
	p.applyUI(status, variant)
}

func (p *connectionStatusPresenter) ApplyTheme(variant fyne.ThemeVariant) {
	p.mu.RLock()
	status, download := p.current, p.download
	p.mu.RUnlock()
	if p.sidebarIcon != nil {
		setConnStatusIcon(p.sidebarIcon, status, download, variant)
	}
}

func (p *connectionStatusPresenter) CurrentStatus() busmsg.ConnectionStatus {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return p.current
}

func (p *connectionStatusPresenter) applyUI(status busmsg.ConnectionStatus, variant fyne.ThemeVariant) {
	localShortName := ""
	if p.localShortName != nil {
		localShortName = p.localShortName()
	}
	p.mu.RLock()
	download := p.download
	p.mu.RUnlock()
	applyConnStatusUI(p.window, p.statusLabel, p.sidebarIcon, status, download, variant, localShortName)
}

func formatConnStatus(status busmsg.ConnectionStatus, localShortName string) string {
	text := string(status.State)
	if transportName := transportDisplayName(status.TransportName); transportName != "" {
		text = transportName + " " + text
	}
	details := make([]string, 0, 2)
	if target := strings.TrimSpace(status.Target); target != "" {
		details = append(details, target)
	}
	if shortName := strings.TrimSpace(localShortName); shortName != "" {
		details = append(details, shortName)
	}
	if len(details) > 0 {
		text += " (" + strings.Join(details, ", ") + ")"
	}
	if status.Err != "" {
		text += " (" + status.Err + ")"
	}

	return text
}

func transportDisplayName(name string) string {
	normalized := config.TransportType(strings.ToLower(strings.TrimSpace(name)))
	switch normalized {
	case config.TransportIP, config.TransportSerial, config.TransportBluetooth:
		return transportOptionFromType(normalized)
	default:
		return strings.TrimSpace(name)
	}
}

func formatWindowTitle(status busmsg.ConnectionStatus, localShortName string) string {
	return fmt.Sprintf("MeshGo %s - %s", meshapp.BuildVersion(), formatConnStatus(status, localShortName))
}

func applyConnStatusUI(
	window fyne.Window,
	statusLabel *widget.Label,
	sidebarIcon *widget.Icon,
	status busmsg.ConnectionStatus,
	download busmsg.DownloadStatus,
	variant fyne.ThemeVariant,
	localShortName string,
) {
	if window != nil {
		window.SetTitle(formatWindowTitle(status, localShortName))
	}
	if statusLabel != nil {
		statusLabel.SetText(formatConnStatus(status, localShortName))
	}
	if sidebarIcon != nil {
		setConnStatusIcon(sidebarIcon, status, download, variant)
	}
}

func setConnStatusIcon(
	sidebarIcon *widget.Icon,
	status busmsg.ConnectionStatus,
	download busmsg.DownloadStatus,
	variant fyne.ThemeVariant,
) {
	sidebarIcon.SetResource(resources.UIIconResource(sidebarStatusIcon(status, download), variant))
}

// nothingConfigured reports an attempt which has nowhere to connect to. The
// service makes such attempts all the same while no connection is set up.
func nothingConfigured(status busmsg.ConnectionStatus) bool {
	switch status.State {
	case busmsg.ConnectionStateConnecting, busmsg.ConnectionStateReconnecting:
		return strings.TrimSpace(status.Target) == ""
	default:
		return false
	}
}

// sidebarStatusIcon is green only when channel messages can be sent.
func sidebarStatusIcon(status busmsg.ConnectionStatus, download busmsg.DownloadStatus) resources.UIIcon {
	if nothingConfigured(status) {
		return resources.UIIconDisconnected
	}
	switch status.State {
	case busmsg.ConnectionStateConnected:
		if download.ChannelsReady {
			return resources.UIIconConnected
		}

		return resources.UIIconConnecting
	case busmsg.ConnectionStateConnecting, busmsg.ConnectionStateReconnecting:
		return resources.UIIconConnecting
	default:
		return resources.UIIconDisconnected
	}
}

func localNodeDisplayName(localNodeSnapshot func() meshapp.LocalNodeSnapshot) string {
	if localNodeSnapshot == nil {
		return ""
	}
	snapshot := localNodeSnapshot()
	nodeID := strings.TrimSpace(snapshot.ID)
	if nodeID == "" {
		return ""
	}

	return domain.NodeDisplayName(snapshot.Node)
}
