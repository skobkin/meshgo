package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// Firmware 2.7.4 to 2.8.0 switches Bluetooth off as soon as it gets MQTT or
// Serial settings, even inside an edit session. The commit can't reach it then,
// so the node neither saves nor restarts. Without a session it does both by
// itself. Older firmware does this only without a session.
const (
	firmware2_7_4 FirmwareVersion = 20704
	firmware2_8_1 FirmwareVersion = 20801
)

// NodeProfileImportCompareTimeout is what an import may take on top to look at
// the settings which it leaves out.
const NodeProfileImportCompareTimeout = 10 * time.Second

// ErrSaveUnconfirmed tells of a save which was sent, or may have been, and which
// the node has not confirmed.
var ErrSaveUnconfirmed = errors.New("the node has not confirmed the save")

// sessionCutsBluetooth reports whether an edit session with MQTT or Serial
// settings would cut off the connection to the target. Firmware of unknown
// version is taken for an affected one.
func (s *NodeSettingsService) sessionCutsBluetooth(target NodeSettingsTarget) bool {
	if !target.IsLocal || s.connStatus == nil {
		return false
	}
	status, known := s.connStatus()
	if !known || status.TransportName != string(config.TransportBluetooth) {
		return false
	}
	version := s.targetCapabilities(target).FirmwareVersion()

	return !version.Known() || (version >= firmware2_7_4 && version < firmware2_8_1)
}

// saveWithoutSession writes the one message which read makes, outside of an edit
// session. The node restarts right after it, so the confirmation can get lost:
// the save is ErrSaveUnconfirmed then.
func (s *NodeSettingsService) saveWithoutSession(
	ctx context.Context,
	target NodeSettingsTarget,
	action string,
	read func(context.Context, *nodeLink) (*generated.AdminMessage, error),
) error {
	if !s.isConnected() {
		return fmt.Errorf("device is not connected")
	}
	nodeNum, err := parseNodeID(target.NodeID)
	if err != nil {
		return err
	}
	s.logger.Info(
		"saving node settings without an edit session",
		"action", action,
		"node_id", strings.TrimSpace(target.NodeID),
		"node_num", nodeNum,
	)

	release, err := s.beginSave()
	if err != nil {
		return err
	}
	defer release()

	node := s.openLink(ctx, target, nodeNum)
	defer s.closeSaveLink(node)

	message, err := read(ctx, node)
	if err != nil {
		return err
	}

	saveCtx, cancel := context.WithTimeout(ctx, nodeSettingsOpTimeout)
	defer cancel()

	answered := len(node.requests)
	err = s.sendAdminAndWaitStatus(saveCtx, node, action, message)
	if err == nil {
		return nil
	}
	written := len(node.requests) > answered
	// Once a copy is out, a refusal to send another one tells nothing about it.
	lostAfterwards := written && (errors.Is(err, errLinkLost) || saveCtx.Err() != nil ||
		errors.Is(err, radio.ErrNotConnected) || errors.Is(err, radio.ErrNodeChanged) ||
		errors.Is(err, radio.ErrNodeUnknown))
	if !lostAfterwards && !errors.Is(err, radio.ErrWriteFailed) && !errors.Is(err, radio.ErrWriteInterrupted) {
		return err
	}
	s.logger.Warn("node settings save is not confirmed", "action", action, "written", written, "error", err)

	return fmt.Errorf("%w: %w", ErrSaveUnconfirmed, err)
}
