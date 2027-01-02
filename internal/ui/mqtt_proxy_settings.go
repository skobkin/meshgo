package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const mqttProxyHelp = "Lets a node without its own network use MQTT through this computer. " +
	"It works only while MeshGo is running and connected to the node, and only if the node's MQTT settings have " +
	"\"MQTT enabled\" and \"Proxy to client enabled\" on."

// mqttProxySettings is the card about relaying the node's MQTT traffic. The
// broker itself is set on the node's MQTT page.
type mqttProxySettings struct {
	allow   *widget.Check
	blink   *widget.Check
	status  *widget.Label
	content fyne.CanvasObject
}

// newMQTTProxySettings makes the card. It follows the proxy's status by means of
// schedule, which must run its argument on the UI thread.
func newMQTTProxySettings(dep RuntimeDependencies, allowed bool, schedule func(func())) *mqttProxySettings {
	data := dep.Data
	form := &mqttProxySettings{
		allow:  widget.NewCheck("Allow proxying MQTT for the node", nil),
		blink:  widget.NewCheck(activityBlinkText, nil),
		status: widget.NewLabel(""),
	}
	form.allow.SetChecked(allowed)
	form.status.Wrapping = fyne.TextWrapWord
	help := widget.NewLabel(mqttProxyHelp)
	help.Wrapping = fyne.TextWrapWord
	content := container.NewVBox(
		container.NewHBox(form.allow, newExperimentalMark(dep, experimentalMQTTProxy)), help, form.blink,
	)
	if data.CurrentMQTTProxyStatus != nil {
		content.Add(widget.NewForm(widget.NewFormItem("Status", form.status)))
		showStatus := func() { form.status.SetText(describeMQTTProxyStatus(data.CurrentMQTTProxyStatus())) }
		// Before the first look, so that no change is missed.
		listenChangesOn(data.Bus, bus.TopicMQTTProxyStatus, schedule, showStatus)
		showStatus()
	}
	form.content = newSurfaceCard("MQTT proxy", content)

	return form
}

func describeMQTTProxyStatus(status busmsg.MQTTProxyStatus) string {
	switch status.State {
	case busmsg.MQTTProxyDisallowed:
		return "Off"
	case busmsg.MQTTProxyNoNode:
		return "Not connected to a node"
	case busmsg.MQTTProxyLoading:
		return "Loading the node's settings…"
	case busmsg.MQTTProxyNotRequested:
		return "The node doesn't ask for the proxy"
	case busmsg.MQTTProxyConnecting:
		return fmt.Sprintf("Connecting to %s…", status.Broker)
	case busmsg.MQTTProxyConnected:
		return describeMQTTProxyConnection(status)
	case busmsg.MQTTProxyRetrying, busmsg.MQTTProxyFailed:
		return describeMQTTProxyFailure(status)
	default:
		return ""
	}
}

func describeMQTTProxyConnection(status busmsg.MQTTProxyStatus) string {
	parts := []string{"Connected to " + status.Broker}
	if status.Subscriptions == 0 && status.Refused == 0 && status.Skipped == 0 {
		parts = append(parts, "Nothing is received: no channel has downlink enabled")
	}
	if status.Refused > 0 {
		parts = append(parts, fmt.Sprintf(
			"The broker refused %d of %d subscriptions", status.Refused, status.Subscriptions+status.Refused,
		))
	}
	if skipped := describeMQTTProxySkipped(status.Skipped); skipped != "" {
		parts = append(parts, skipped)
	}

	return strings.Join(parts, ". ")
}

func describeMQTTProxySkipped(skipped int) string {
	switch skipped {
	case 0:
		return ""
	case 1:
		return "1 channel can't be received because of its name"
	default:
		return fmt.Sprintf("%d channels can't be received because of their names", skipped)
	}
}

func describeMQTTProxyFailure(status busmsg.MQTTProxyStatus) string {
	switch status.Problem {
	case busmsg.MQTTProxyProblemLogin:
		return status.Broker + " refused the login. Check the username and password in the node's MQTT settings. " +
			"If you change them on the broker instead, reconnect to the node"
	case busmsg.MQTTProxyProblemCertificate:
		return status.Broker + " has a certificate which this computer doesn't trust. " +
			"The node itself doesn't check certificates, so it may work there without MeshGo"
	case busmsg.MQTTProxyProblemAddress:
		return "The broker address in the node's MQTT settings is not valid"
	case busmsg.MQTTProxyProblemRootTopic:
		return "The root topic in the node's MQTT settings must not contain + or #"
	default:
		// Not status.Err, which can name local details.
		text := fmt.Sprintf("Can't connect to %s, trying again", status.Broker)
		if cause := describeMQTTProxyCause(status.Cause); cause != "" {
			text += ": " + cause
		}

		return text
	}
}

func describeMQTTProxyCause(cause busmsg.MQTTProxyCause) string {
	switch cause {
	case busmsg.MQTTProxyCauseLookup:
		return "the broker's name can't be looked up"
	case busmsg.MQTTProxyCauseNoAnswer:
		return "the broker doesn't answer"
	case busmsg.MQTTProxyCauseRefused:
		return "the connection is refused"
	case busmsg.MQTTProxyCauseUnreachable:
		return "the broker can't be reached"
	case busmsg.MQTTProxyCauseTLS:
		return "the secure connection failed. Check the TLS setting and the port"
	case busmsg.MQTTProxyCauseClosed:
		return "the broker closed the connection"
	case busmsg.MQTTProxyCauseRejected:
		return "the broker refused the connection"
	default:
		return ""
	}
}
