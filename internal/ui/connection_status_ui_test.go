package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
)

func TestFormatWindowTitle(t *testing.T) {
	got := formatWindowTitle(busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateConnected,
		TransportName: "ip",
	}, "")
	want := "MeshGo " + meshapp.BuildVersion() + " - IP connected"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestFormatConnStatus_WithTargetAndLocalNodeName(t *testing.T) {
	got := formatConnStatus(busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateConnected,
		TransportName: "serial",
		Target:        "/dev/ttyACM2",
	}, "ABCD")
	want := "Serial connected (/dev/ttyACM2, ABCD)"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestTransportDisplayName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "ip", in: "ip", want: "IP"},
		{name: "serial", in: "serial", want: "Serial"},
		{name: "bluetooth", in: "bluetooth", want: "Bluetooth LE"},
		{name: "fallback", in: "custom", want: "custom"},
		{name: "empty", in: " ", want: ""},
	}

	for _, tt := range tests {
		got := transportDisplayName(tt.in)
		if got != tt.want {
			t.Fatalf("%s: expected %q, got %q", tt.name, tt.want, got)
		}
	}
}

func TestSidebarStatusIcon(t *testing.T) {
	ready := busmsg.DownloadStatus{ChannelsReady: true}
	loading := busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
	tests := []struct {
		state    busmsg.ConnectionState
		download busmsg.DownloadStatus
		noTarget bool
		want     resources.UIIcon
	}{
		{state: busmsg.ConnectionStateConnected, download: ready, want: resources.UIIconConnected},
		{state: busmsg.ConnectionStateConnected, download: loading, want: resources.UIIconConnecting},
		{state: busmsg.ConnectionStateConnecting, download: ready, want: resources.UIIconConnecting},
		{state: busmsg.ConnectionStateReconnecting, download: loading, want: resources.UIIconConnecting},
		{state: busmsg.ConnectionStateConnecting, download: loading, noTarget: true, want: resources.UIIconDisconnected},
		{state: busmsg.ConnectionStateReconnecting, download: loading, noTarget: true, want: resources.UIIconDisconnected},
		// A node which answers is there, whatever it is called.
		{state: busmsg.ConnectionStateConnected, download: ready, noTarget: true, want: resources.UIIconConnected},
		{state: busmsg.ConnectionStateDisconnected, download: ready, want: resources.UIIconDisconnected},
		{state: busmsg.ConnectionStateDisconnected, download: loading, want: resources.UIIconDisconnected},
		{state: "", download: ready, want: resources.UIIconDisconnected},
	}

	for _, tt := range tests {
		target := "node"
		if tt.noTarget {
			target = " "
		}
		got := sidebarStatusIcon(busmsg.ConnectionStatus{State: tt.state, Target: target}, tt.download)
		if got != tt.want {
			t.Fatalf("%q, ready %v: expected %q, got %q", tt.state, tt.download.ChannelsReady, tt.want, got)
		}
	}
}

func TestConnectionStatusPresenterDownloadChangesOnlyTheIcon(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	window := app.NewWindow("status")
	label := widget.NewLabel("")
	presenter := newConnectionStatusPresenter(
		window,
		label,
		busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected, TransportName: "ip"},
		theme.VariantLight,
		nil,
	)
	title, text := window.Title(), label.Text
	expectIcon := func(step string, icon resources.UIIcon, variant fyne.ThemeVariant) {
		t.Helper()
		want := resources.UIIconResource(icon, variant)
		if got := presenter.SidebarIcon().Resource; got != want {
			t.Fatalf("%s: expected %q, got %q", step, want.Name(), got.Name())
		}
	}

	expectIcon("without a download status", resources.UIIconConnected, theme.VariantLight)
	presenter.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}, theme.VariantLight)
	expectIcon("loading", resources.UIIconConnecting, theme.VariantLight)
	presenter.Refresh(theme.VariantLight)
	expectIcon("refresh", resources.UIIconConnecting, theme.VariantLight)
	presenter.ApplyTheme(theme.VariantDark)
	expectIcon("theme change", resources.UIIconConnecting, theme.VariantDark)
	presenter.SetDownload(busmsg.DownloadStatus{ChannelsReady: true}, theme.VariantDark)
	expectIcon("ready", resources.UIIconConnected, theme.VariantDark)

	if window.Title() != title || label.Text != text {
		t.Fatalf("expected title and status text to stay, got %q and %q", window.Title(), label.Text)
	}
}

func TestLocalNodeDisplayName(t *testing.T) {
	if got := localNodeDisplayName(func() meshapp.LocalNodeSnapshot {
		return meshapp.LocalNodeSnapshot{
			ID:   "!11111111",
			Node: domain.Node{NodeID: "!11111111", ShortName: "ABCD", LongName: "Alpha Bravo"},
		}
	}); got != "Alpha Bravo" {
		t.Fatalf("expected long name, got %q", got)
	}
	if got := localNodeDisplayName(func() meshapp.LocalNodeSnapshot {
		return meshapp.LocalNodeSnapshot{
			ID:   "!22222222",
			Node: domain.Node{NodeID: "!22222222", ShortName: "EFGH"},
		}
	}); got != "EFGH" {
		t.Fatalf("expected short name fallback, got %q", got)
	}
	if got := localNodeDisplayName(func() meshapp.LocalNodeSnapshot {
		return meshapp.LocalNodeSnapshot{
			ID:   "!33333333",
			Node: domain.Node{NodeID: "!33333333"},
		}
	}); got != "!33333333" {
		t.Fatalf("expected node id fallback, got %q", got)
	}
	if got := localNodeDisplayName(func() meshapp.LocalNodeSnapshot {
		return meshapp.LocalNodeSnapshot{
			ID:   "!44444444",
			Node: domain.Node{NodeID: "!44444444"},
		}
	}); got != "!44444444" {
		t.Fatalf("expected unknown node id fallback, got %q", got)
	}
	if got := localNodeDisplayName(func() meshapp.LocalNodeSnapshot {
		return meshapp.LocalNodeSnapshot{}
	}); got != "" {
		t.Fatalf("expected empty for empty node id, got %q", got)
	}
	if got := localNodeDisplayName(nil); got != "" {
		t.Fatalf("expected empty for nil local node snapshot provider, got %q", got)
	}
}

func TestConnectionStatusPresenterSetRefreshAndApplyTheme(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	window := app.NewWindow("status")
	label := widget.NewLabel("")
	var localNameCalls int
	presenter := newConnectionStatusPresenter(
		window,
		label,
		busmsg.ConnectionStatus{
			State:         busmsg.ConnectionStateConnecting,
			TransportName: "ip",
		},
		theme.VariantLight,
		func() string {
			localNameCalls++

			return "ABCD"
		},
	)

	if presenter.SidebarIcon() == nil {
		t.Fatalf("expected sidebar icon")
	}
	if !strings.Contains(label.Text, "ABCD") {
		t.Fatalf("expected initial label to include local name, got %q", label.Text)
	}
	if !strings.Contains(window.Title(), "ABCD") {
		t.Fatalf("expected initial title to include local name, got %q", window.Title())
	}

	presenter.Set(busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateConnected,
		TransportName: "serial",
		Target:        "/dev/ttyACM0",
	}, theme.VariantDark)
	if !strings.Contains(label.Text, "connected") || !strings.Contains(label.Text, "/dev/ttyACM0") {
		t.Fatalf("expected connected status in label, got %q", label.Text)
	}
	presenter.Refresh(theme.VariantLight)
	presenter.ApplyTheme(theme.VariantDark)
	if presenter.SidebarIcon().Resource == nil {
		t.Fatalf("expected sidebar icon resource after theme application")
	}
	if localNameCalls == 0 {
		t.Fatalf("expected local name callback to be used")
	}
}

func TestApplyConnStatusUIHandlesNilTargets(t *testing.T) {
	applyConnStatusUI(nil, nil, nil, busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateDisconnected,
		TransportName: "serial",
	}, busmsg.DownloadStatus{ChannelsReady: true}, theme.VariantLight, "")
}
