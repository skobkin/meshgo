package ui

import (
	"log/slog"
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const mqttProxyCheckText = "Allow proxying MQTT for the node"

func TestDescribeMQTTProxyStatus(t *testing.T) {
	const broker = "broker.lan:1883"
	tests := map[string]struct {
		status busmsg.MQTTProxyStatus
		want   string
	}{
		"disallowed":    {busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyDisallowed}, "Off"},
		"no node":       {busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyNoNode}, "Not connected to a node"},
		"loading":       {busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyLoading}, "Loading the node's settings…"},
		"not requested": {busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyNotRequested}, "The node doesn't ask for the proxy"},
		"connecting":    {busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnecting, Broker: broker}, "Connecting to broker.lan:1883…"},
		"connected": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Broker: broker, Subscriptions: 2}, "Connected to broker.lan:1883",
		},
		"nothing to receive": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Broker: broker},
			"Connected to broker.lan:1883. Nothing is received: no channel has downlink enabled",
		},
		"refused subscriptions": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Broker: broker, Subscriptions: 2, Refused: 1},
			"Connected to broker.lan:1883. The broker refused 1 of 3 subscriptions",
		},
		"skipped channels": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Broker: broker, Subscriptions: 1, Skipped: 2},
			"Connected to broker.lan:1883. 2 channels can't be received because of their names",
		},
		"skipped channel": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Broker: broker, Subscriptions: 1, Skipped: 1},
			"Connected to broker.lan:1883. 1 channel can't be received because of its name",
		},
		"refused and skipped": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Broker: broker, Refused: 1, Skipped: 2},
			"Connected to broker.lan:1883. The broker refused 1 of 1 subscriptions. 2 channels can't be received because of their names",
		},
		"retrying": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyRetrying, Broker: broker, Err: "lookup on 192.0.2.53:53"},
			"Can't connect to broker.lan:1883, trying again",
		},
		"retrying with a cause": {
			busmsg.MQTTProxyStatus{
				State: busmsg.MQTTProxyRetrying, Broker: broker, Cause: busmsg.MQTTProxyCauseRefused,
				Err: "dial tcp 192.0.2.10:1883: connect: connection refused",
			},
			"Can't connect to broker.lan:1883, trying again: the connection is refused",
		},
		"certificate": {
			busmsg.MQTTProxyStatus{
				State: busmsg.MQTTProxyRetrying, Broker: broker, Problem: busmsg.MQTTProxyProblemCertificate, Err: "x509",
			},
			"broker.lan:1883 has a certificate which this computer doesn't trust. " +
				"The node itself doesn't check certificates, so it may work there without MeshGo",
		},
		"login": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyFailed, Broker: broker, Problem: busmsg.MQTTProxyProblemLogin, Err: "x"},
			"broker.lan:1883 refused the login. Check the username and password in the node's MQTT settings. " +
				"If you change them on the broker instead, reconnect to the node",
		},
		"address": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyFailed, Problem: busmsg.MQTTProxyProblemAddress},
			"The broker address in the node's MQTT settings is not valid",
		},
		"root topic": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyFailed, Problem: busmsg.MQTTProxyProblemRootTopic},
			"The root topic in the node's MQTT settings must not contain + or #",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := describeMQTTProxyStatus(tt.status); got != tt.want {
				t.Fatalf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestSettingsTabHasMQTTAfterMap(t *testing.T) {
	fynetest.NewTempApp(t)
	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
	var titles []string
	walkCanvasObjects(tab, func(object fyne.CanvasObject) bool {
		tabs, ok := object.(*container.AppTabs)
		if !ok {
			return false
		}
		for _, item := range tabs.Items {
			titles = append(titles, item.Text)
		}

		return true
	})
	i := slices.Index(titles, "Map")
	if i < 0 || len(titles) < i+3 || titles[i+1] != "MQTT" || titles[i+2] != "History" {
		t.Fatalf("tabs: %q", titles)
	}
}

func TestSettingsTabSavesTheMQTTProxySetting(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	var saved *config.AppConfig
	tab := newSettingsTab(RuntimeDependencies{
		Data:    DataDependencies{Config: config.Default()},
		UIHooks: synchronousUIHooks(),
		Actions: ActionDependencies{OnSave: func(next config.AppConfig) error {
			saved = &next

			return nil
		}},
	}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "MQTT")

	allow := mustFindCheckByText(t, tab, mqttProxyCheckText)
	if !allow.Checked {
		t.Fatal("the proxy is not allowed by default")
	}
	fynetest.Tap(allow)
	fynetest.Tap(mustFindButtonByText(t, tab, "Revert"))
	if !allow.Checked {
		t.Fatal("the setting was not reverted")
	}
	fynetest.Tap(allow)
	if saved != nil {
		t.Fatal("saved without the button")
	}
	fynetest.Tap(mustFindButtonByText(t, tab, "Save"))
	if saved == nil || saved.MQTT.AllowProxy {
		t.Fatalf("saved: %+v", saved)
	}
}

func TestMQTTProxySettingsFollowTheStatus(t *testing.T) {
	fynetest.NewTempApp(t)
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	t.Cleanup(messageBus.Close)
	status := busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyNoNode}
	updates := make(chan func(), 1)
	form := newMQTTProxySettings(RuntimeDependencies{Data: DataDependencies{
		Bus: messageBus, CurrentMQTTProxyStatus: func() busmsg.MQTTProxyStatus { return status },
	}}, true, func(update func()) { updates <- update })
	if form.status.Text != "Not connected to a node" {
		t.Fatalf("at first: %q", form.status.Text)
	}

	status = busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Broker: "broker.lan:1883", Subscriptions: 1}
	messageBus.Publish(bus.TopicMQTTProxyStatus, busmsg.MQTTProxyStatusChanged{})
	select {
	case update := <-updates:
		update()
	case <-time.After(5 * time.Second):
		t.Fatal("no update")
	}
	if form.status.Text != "Connected to broker.lan:1883" {
		t.Fatalf("after the change: %q", form.status.Text)
	}
}
