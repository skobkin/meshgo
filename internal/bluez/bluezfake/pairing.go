//go:build linux

package bluezfake

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const agentIface = "org.bluez.Agent1"

type agent struct {
	path       dbus.ObjectPath
	capability string
}

// NodePairing describes how the node pairs.
type NodePairing struct {
	// PIN is what the node shows on its screen. Empty means no PIN.
	PIN string
	// PairedWithPIN and PairedWithoutPIN describe an existing pairing. Without
	// the PIN, a node that has one refuses access to its data.
	PairedWithPIN    bool
	PairedWithoutPIN bool

	// RejectsPairing makes the node refuse to pair before a PIN is requested. The
	// connection stays open, but BlueZ is going to close it.
	RejectsPairing bool
	// CancelsPairing makes BlueZ cancel the pairing before a PIN is requested.
	CancelsPairing bool
	// PairLosesConnection makes the connection fail before pairing starts.
	PairLosesConnection bool
	// ForgotPairing makes the node reject connections with the existing pairing.
	ForgotPairing bool
	// PairNeverReplies makes a successful Pair call hang.
	PairNeverReplies bool
	// PasskeyTimeout makes BlueZ stop waiting for the PIN. Zero means never.
	PasskeyTimeout time.Duration
	// AsksForOtherDevice requests the PIN for a different device first.
	AsksForOtherDevice bool
	// CannotBeForgotten makes RemoveDevice succeed without doing anything.
	CannotBeForgotten bool
	// DropsOnRead makes the node disconnect when its data is read.
	DropsOnRead bool
}

func (n *Node) paired() bool { return n.PairedWithPIN || n.PairedWithoutPIN }

// Agents returns how many pairing agents are registered.
func (s *Service) Agents() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.agents)
}

type agentManagerMethods struct{ s *Service }

func (m agentManagerMethods) RegisterAgent(path dbus.ObjectPath, capability string, sender dbus.Sender) *dbus.Error {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if _, exists := m.s.agents[sender]; exists {
		return bluezError("AlreadyExists", "Already Exists")
	}
	m.s.agents[sender] = agent{path: path, capability: capability}

	return nil
}

func (m agentManagerMethods) UnregisterAgent(_ dbus.ObjectPath, sender dbus.Sender) *dbus.Error {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	delete(m.s.agents, sender)

	return nil
}

func (m deviceMethods) Pair(sender dbus.Sender) *dbus.Error {
	m.s.count("Pair")
	if m.node.paired() {
		return bluezError("AlreadyExists", "Already Exists")
	}
	if m.s.Flag(m.node, "Connected") {
		m.s.count("Pair while connected")
	}
	if m.node.PairLosesConnection {
		return bluezError("Failed", "Software caused connection abort")
	}
	if m.node.CancelsPairing {
		return bluezError("AuthenticationCanceled", "Authentication Canceled")
	}
	if m.node.RejectsPairing {
		m.s.connect(m.node)
		m.s.mu.Lock()
		m.node.closing = true
		m.s.mu.Unlock()

		return bluezError("AuthenticationFailed", "Authentication Failed")
	}

	withPIN := false
	if m.node.PIN != "" {
		var err *dbus.Error
		if withPIN, err = m.requestPIN(sender); err != nil {
			m.s.disconnect(m.node)

			return err
		}
	}

	m.s.mu.Lock()
	m.node.PairedWithPIN = withPIN
	m.node.PairedWithoutPIN = !withPIN
	m.s.mu.Unlock()
	m.s.setProperty(m.node.path, deviceIface, "Bonded", true)
	m.s.connect(m.node)
	m.s.setProperty(m.node.path, deviceIface, "Paired", true)
	if m.node.PairNeverReplies {
		m.s.mu.Lock()
		abort := m.node.abort
		m.s.mu.Unlock()
		<-abort
	}

	return nil
}

// requestPIN behaves like BlueZ with a node that only has a display: an agent
// without a keyboard leads to pairing without a PIN.
func (m deviceMethods) requestPIN(sender dbus.Sender) (withPIN bool, failure *dbus.Error) {
	m.s.mu.Lock()
	registered, ok := m.s.agents[sender]
	abort := m.node.abort
	m.s.mu.Unlock()
	if !ok || !strings.HasPrefix(registered.capability, "Keyboard") {
		return false, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-abort:
			cancel()
		case <-ctx.Done():
		}
	}()
	object := m.s.conn.Object(string(sender), registered.path)
	if m.node.AsksForOtherDevice {
		var passkey uint32
		if object.CallWithContext(ctx, agentIface+".RequestPasskey", 0, adapterPath+"/dev_00").Store(&passkey) == nil {
			m.s.count("Answered for other device")
		}
	}

	if m.node.PasskeyTimeout > 0 {
		timer := time.AfterFunc(m.node.PasskeyTimeout, func() {
			_ = object.Call(agentIface+".Cancel", 0).Err
		})
		defer timer.Stop()
	}
	var passkey uint32
	if err := object.CallWithContext(ctx, agentIface+".RequestPasskey", 0, m.node.path).Store(&passkey); err != nil {
		return false, bluezError("AuthenticationCanceled", "Authentication Canceled")
	}
	if fmt.Sprintf("%06d", passkey) != m.node.PIN {
		return false, bluezError("AuthenticationFailed", "Authentication Failed")
	}

	return true, nil
}

func (m deviceMethods) CancelPairing() *dbus.Error {
	m.s.count("CancelPairing")
	m.s.disconnect(m.node)

	return nil
}

func (m adapterMethods) RemoveDevice(path dbus.ObjectPath) *dbus.Error {
	m.s.count("RemoveDevice")
	m.s.mu.Lock()
	node := m.s.nodes[path]
	m.s.mu.Unlock()
	if node == nil || !m.s.Known(node) {
		return bluezError("DoesNotExist", "Does Not Exist")
	}
	if node.CannotBeForgotten {
		return nil
	}
	m.s.mu.Lock()
	node.PairedWithPIN, node.PairedWithoutPIN, node.ForgotPairing = false, false, false
	m.s.mu.Unlock()
	m.s.disconnect(node)
	m.s.removeObject(path)

	return nil
}
