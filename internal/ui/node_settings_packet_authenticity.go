package ui

import (
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// The wording is Android's (PacketAuthenticitySetting.kt).
var nodeSecuritySignaturePolicyOptions = []nodeSettingsInt32Option{
	{Label: "Compatible — Accept unsigned", Value: int32(generated.Config_SecurityConfig_PACKET_SIGNATURE_POLICY_COMPATIBLE)},
	{Label: "Balanced — Prefer authenticated", Value: int32(generated.Config_SecurityConfig_PACKET_SIGNATURE_POLICY_BALANCED)},
	{Label: "Strict — Require authentication", Value: int32(generated.Config_SecurityConfig_PACKET_SIGNATURE_POLICY_STRICT)},
}

var nodeSecuritySignaturePolicySummaries = map[generated.Config_SecurityConfig_PacketSignaturePolicy]string{
	generated.Config_SecurityConfig_PACKET_SIGNATURE_POLICY_COMPATIBLE: "Accept unsigned traffic for maximum compatibility. A signature that can be checked and is wrong still drops the packet.",
	generated.Config_SecurityConfig_PACKET_SIGNATURE_POLICY_BALANCED:   "Reject unsigned downgrade attempts from nodes known to sign.",
	generated.Config_SecurityConfig_PACKET_SIGNATURE_POLICY_STRICT:     "Only show and process cryptographically authenticated mesh packets. Older nodes and oversized packets may disappear.",
}

// packetAuthenticityControl is the signature policy select of the Security page.
// Strict is taken only after a confirmation.
type packetAuthenticityControl struct {
	dep      RuntimeDependencies
	selector *widget.Select
	field    *nodeGatedField
	onChange func()

	// accepted is the label to go back to while Strict isn't confirmed.
	accepted string
	setting  bool
}

func newPacketAuthenticityControl(dep RuntimeDependencies, onChange func()) *packetAuthenticityControl {
	selector := widget.NewSelect(nil, nil)
	c := &packetAuthenticityControl{dep: dep, selector: selector, field: newNodeGatedField(selector), onChange: onChange}
	selector.OnChanged = c.changed

	return c
}

func (c *packetAuthenticityControl) set(policy int32) {
	c.setting = true
	nodeSettingsSetInt32Select(c.selector, nodeSecuritySignaturePolicyOptions, policy, nodeSettingsCustomInt32Label)
	c.setting = false
	c.accepted = c.selector.Selected
}

func (c *packetAuthenticityControl) value() (int32, error) {
	return nodeSettingsParseInt32SelectLabel("packet authenticity", c.selector.Selected, nodeSecuritySignaturePolicyOptions)
}

func (c *packetAuthenticityControl) changed(selected string) {
	if c.setting {
		return
	}
	strict := nodeSettingsInt32OptionLabel(
		int32(generated.Config_SecurityConfig_PACKET_SIGNATURE_POLICY_STRICT), nodeSecuritySignaturePolicyOptions)
	if selected == strict && c.accepted != strict {
		c.show(c.accepted)
		c.confirmStrict(strict)

		return
	}
	c.accepted = selected
	c.onChange()
}

func (c *packetAuthenticityControl) show(label string) {
	c.setting = true
	c.selector.SetSelected(label)
	c.setting = false
}

func (c *packetAuthenticityControl) confirmStrict(strict string) {
	window := currentRuntimeWindow(c.dep)
	if window == nil {
		return
	}
	confirmation := dialog.NewConfirm(
		"Enable Strict authentication?",
		"Strict ignores every remote mesh packet that is not cryptographically authenticated.\n"+
			"Older firmware, licensed or ham nodes without PKI keys, and oversized packets may disappear.\n"+
			"PKI-authenticated direct messages remain available.",
		func(ok bool) {
			// The node may have changed while the dialog was open.
			if !ok || nodeCapabilitiesOf(c.dep).SignatureSupport() != app.SignatureSupported {
				return
			}
			c.show(strict)
			c.accepted = strict
			c.onChange()
		},
		window,
	)
	confirmation.SetConfirmText("Enable Strict")
	confirmation.SetDismissText("Cancel")
	confirmation.Show()
}

// update shows the summary of the selected policy, or why it can't be changed.
func (c *packetAuthenticityControl) update(saving bool) {
	capabilities := nodeCapabilitiesOf(c.dep)
	note := ""
	switch capabilities.SignatureSupport() {
	case app.SignatureSupported:
	case app.SignatureFirmwareTooOld:
		note = nodeFieldNote(capabilities, &generated.Config_SecurityConfig{}, "packet_signature_policy", false)
	case app.SignatureNotBuilt:
		note = "This connected device does not support packet signature verification."
	default:
		note = "The node hasn't reported whether it supports signature verification."
	}
	c.field.update(note, saving)
	if note != "" {
		return
	}
	if policy, err := c.value(); err == nil {
		c.field.show(nodeSecuritySignaturePolicySummaries[generated.Config_SecurityConfig_PacketSignaturePolicy(policy)])
	}
}
