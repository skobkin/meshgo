package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	nodeSettingsOpTimeout = 10 * time.Second
	nodeSettingsChannel   = 0
	nodeSettingsReadRetry = 1
)

type adminSender interface {
	SendAdmin(to uint32, channel uint32, wantResponse bool, payload *generated.AdminMessage, localNodeID string) (string, error)
}

// fullConfigRequester is an adminSender which can also ask the node for its data
// again. The call must not wait.
type fullConfigRequester interface {
	RequestFullConfig()
}

// staleChannelRequester is an adminSender which knows that a node number change
// has left the channels stale, and asks for them again if so. The call must not
// wait.
type staleChannelRequester interface {
	RequestStaleChannels()
}

// NodeSettingsService exchanges admin messages with a connected node.
type NodeSettingsService struct {
	bus            bus.MessageBus
	radio          adminSender
	connStatus     func() (busmsg.ConnectionStatus, bool)
	logger         *slog.Logger
	saveInFlightMu sync.Mutex
	saveInFlight   bool
	capabilities   *NodeCapabilitiesTracker
	position       *LocalPositionTracker
}

func NewNodeSettingsService(
	messageBus bus.MessageBus,
	sender adminSender,
	connStatus func() (busmsg.ConnectionStatus, bool),
	logger *slog.Logger,
) *NodeSettingsService {
	if logger == nil {
		logger = slog.Default().With("component", "ui.node_settings")
	}

	return &NodeSettingsService{
		bus:        messageBus,
		radio:      sender,
		connStatus: connStatus,
		logger:     logger,
	}
}

// TrackCapabilities has saves of the owner and of the device role recorded. Call
// it before using the service.
func (s *NodeSettingsService) TrackCapabilities(tracker *NodeCapabilitiesTracker) {
	s.capabilities = tracker
}

// TrackPosition gives profile exports the node's fixed position. Call it before
// using the service.
func (s *NodeSettingsService) TrackPosition(tracker *LocalPositionTracker) {
	s.position = tracker
}

// Start makes the service follow number changes which happen at any time, for
// example by another client, until ctx ends.
func (s *NodeSettingsService) Start(ctx context.Context) {
	if _, ok := s.radio.(staleChannelRequester); !ok || s.bus == nil {
		return
	}
	changes := s.bus.Subscribe(bus.TopicLocalNode)
	go func() {
		defer s.bus.Unsubscribe(changes, bus.TopicLocalNode)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-changes:
				if !ok {
					return
				}
				if node, ok := raw.(busmsg.LocalNodeInfo); ok && node.PreviousNum != 0 {
					s.requestStaleChannels()
				}
			}
		}
	}()
}

// requestStaleChannels leaves the request to the end of a running save, as the
// download would hold up its answers.
func (s *NodeSettingsService) requestStaleChannels() {
	s.saveInFlightMu.Lock()
	defer s.saveInFlightMu.Unlock()
	if !s.saveInFlight {
		s.requestStaleChannelsLocked()
	}
}

func (s *NodeSettingsService) requestStaleChannelsLocked() {
	if requester, ok := s.radio.(staleChannelRequester); ok {
		requester.RequestStaleChannels()
	}
}

func (s *NodeSettingsService) beginSave() (func(), error) {
	s.saveInFlightMu.Lock()
	if s.saveInFlight {
		s.saveInFlightMu.Unlock()

		return nil, fmt.Errorf("another settings save is already in progress")
	}
	s.saveInFlight = true
	s.saveInFlightMu.Unlock()

	return func() {
		s.saveInFlightMu.Lock()
		s.saveInFlight = false
		s.requestStaleChannelsLocked()
		s.saveInFlightMu.Unlock()
	}, nil
}

// reloadChannels has the node's channels read again after a write. It doesn't
// wait, because the node may be rebooting and the save is over either way.
func (s *NodeSettingsService) reloadChannels() {
	if requester, ok := s.radio.(fullConfigRequester); ok {
		requester.RequestFullConfig()
	}
}

// sendAdminAndWaitResponse is used for read requests where the device must return
// an admin payload (for example get_owner/get_config). It sends with
// wantResponse=true and correlates the response to the sent request ID.
func (s *NodeSettingsService) sendAdminAndWaitResponse(
	ctx context.Context,
	node *nodeLink,
	action string,
	message *generated.AdminMessage,
) (*generated.AdminMessage, error) {
	event, err := s.exchange(ctx, node, action, true, message, nil)
	if err != nil {
		return nil, err
	}
	s.logger.Info(
		"received node settings admin response",
		"action", action,
		"response_request_id", event.RequestID,
		"response_reply_id", event.ReplyID,
		"from", event.From,
	)
	if event.Message == nil {
		return nil, fmt.Errorf("empty admin response")
	}

	return event.Message, nil
}

// sendAdminAndWaitStatus is used for write/update requests where delivery status
// (sent/acked/failed) is sufficient and no admin response payload is expected.
func (s *NodeSettingsService) sendAdminAndWaitStatus(ctx context.Context, node *nodeLink, action string, message *generated.AdminMessage) error {
	return s.sendAdminUnlessApplied(ctx, node, action, message, nil)
}

// sendAdminUnlessApplied is sendAdminAndWaitStatus for a message which must not
// be repeated blindly after a number change: applied tells whether the node has
// already acted on it.
func (s *NodeSettingsService) sendAdminUnlessApplied(
	ctx context.Context,
	node *nodeLink,
	action string,
	message *generated.AdminMessage,
	applied func(context.Context) (bool, error),
) error {
	if _, err := s.exchange(ctx, node, action, false, message, applied); err != nil {
		return err
	}
	s.logger.Info("received node settings delivery status", "action", action)

	return nil
}

// exchange sends one message and waits for the answer: an admin payload if
// wantResponse, a delivery status otherwise. A message which is still unanswered
// when the node changes its number is sent again, unless applied says that it
// has had its effect, and an answer to any copy counts.
func (s *NodeSettingsService) exchange(
	ctx context.Context,
	node *nodeLink,
	action string,
	wantResponse bool,
	message *generated.AdminMessage,
	applied func(context.Context) (bool, error),
) (*busmsg.AdminMessageEvent, error) {
	var adminSub bus.Subscription
	if wantResponse {
		adminSub = s.bus.Subscribe(bus.TopicAdminMessage)
		defer s.bus.Unsubscribe(adminSub, bus.TopicAdminMessage)
	}
	statusSub := s.bus.Subscribe(bus.TopicMessageStatus)
	defer s.bus.Unsubscribe(statusSub, bus.TopicMessageStatus)

	var (
		requestIDs []uint32
		sentTo     uint32
		// noAnswer runs once a read of the local node is acknowledged.
		noAnswer <-chan time.Time
		// refusal is the failure reported for the last copy.
		refusal *deliveryError
	)
	// copyOf returns which of the copies a status is about, or -1.
	copyOf := func(update domain.MessageStatusUpdate) int {
		return slices.IndexFunc(requestIDs, func(id uint32) bool {
			return strings.TrimSpace(update.DeviceMessageID) == strconv.FormatUint(uint64(id), 10)
		})
	}
	delivered := func(update domain.MessageStatusUpdate) bool {
		return !wantResponse && (update.Status == domain.MessageStatusAcked || update.Status == domain.MessageStatusSent)
	}
	// noteRefusal keeps a failure of the copy sent last. An older one fails once
	// nothing answers to its number.
	noteRefusal := func(update domain.MessageStatusUpdate) {
		if update.Status == domain.MessageStatusFailed && copyOf(update) == len(requestIDs)-1 {
			refusal = &deliveryError{wantResponse: wantResponse, reason: strings.TrimSpace(update.Reason)}
		}
	}
	response := func(raw any) (*busmsg.AdminMessageEvent, bool) {
		event, ok := raw.(busmsg.AdminMessageEvent)
		if !ok || !slices.ContainsFunc(requestIDs, func(id uint32) bool { return matchesAdminResponse(event, id) }) {
			return nil, false
		}

		return &event, true
	}
	// answered takes what has arrived and looks for a good answer in it.
	answered := func() (*busmsg.AdminMessageEvent, bool) {
		for {
			select {
			case raw, ok := <-statusSub:
				if !ok {
					return nil, false
				}
				update, ok := raw.(domain.MessageStatusUpdate)
				if !ok || copyOf(update) < 0 {
					continue
				}
				if delivered(update) {
					return nil, true
				}
				noteRefusal(update)
			case raw, ok := <-adminSub:
				if !ok {
					return nil, false
				}
				if event, ok := response(raw); ok {
					return event, true
				}
			default:
				return nil, false
			}
		}
	}
	// failed ends the exchange, unless the answer is already there: a node may
	// drop the connection right after it. So does a refusal, unless the node has
	// changed its number since.
	failed := func(err error) (*busmsg.AdminMessageEvent, bool, error) {
		if event, ok := answered(); ok {
			return event, true, nil
		}
		if refusal != nil && node.num == sentTo {
			return nil, false, refusal
		}

		return nil, false, err
	}
	// sendIfNeeded sends the first copy, and another one after a number change.
	// It reports true if there is nothing left to wait for.
	sendIfNeeded := func() (*busmsg.AdminMessageEvent, bool, error) {
		if err := node.update(); err != nil {
			return failed(err)
		}
		if len(requestIDs) > 0 && node.num == sentTo {
			return nil, false, nil
		}
		if len(requestIDs) > 0 && applied != nil {
			if event, ok := answered(); ok {
				return event, true, nil
			}
			done, err := applied(ctx)
			if err != nil {
				return failed(fmt.Errorf("check whether %s was applied: %w", action, err))
			}
			if done {
				return nil, true, nil
			}
			if event, ok := answered(); ok {
				return event, true, nil
			}
		}
		requestID, err := s.sendAdmin(node, wantResponse, message)
		if err != nil {
			return failed(err)
		}
		noAnswer, refusal = nil, nil
		requestIDs = append(requestIDs, requestID)
		node.requests = append(node.requests, requestID)
		sentTo = node.num
		s.logger.Info("sent node settings admin message", "action", action, "request_id", requestID, "to", sentTo)

		return nil, false, nil
	}

	for {
		if event, done, err := sendIfNeeded(); done || err != nil {
			return event, err
		}
		var lost error
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for the answer to %s: %w", action, ctx.Err())
		case raw, ok := <-statusSub:
			if !ok {
				return nil, fmt.Errorf("message status subscription closed")
			}
			update, ok := raw.(domain.MessageStatusUpdate)
			if !ok {
				continue
			}
			index := copyOf(update)
			if index < 0 {
				continue
			}
			if update.Status == domain.MessageStatusFailed {
				// The old number fails once nothing answers to it.
				noteRefusal(update)
				if event, done, err := sendIfNeeded(); done || err != nil {
					return event, err
				}
				if index < len(requestIDs)-1 {
					continue
				}

				return nil, &deliveryError{wantResponse: wantResponse, reason: strings.TrimSpace(update.Reason)}
			}
			if delivered(update) {
				return nil, nil
			}
			// The local node sends one reply to a read: the response, or else a
			// plain acknowledgement. Over the mesh the two can come apart.
			if wantResponse && node.local != nil && update.Status == domain.MessageStatusAcked && index == len(requestIDs)-1 {
				noAnswer = time.After(adminAnswerGrace)
			}
		case <-noAnswer:
			event, _, err := failed(errAdminUnanswered)

			return event, err
		case raw, ok := <-adminSub:
			if !ok {
				return nil, fmt.Errorf("admin response subscription closed")
			}
			if event, ok := response(raw); ok {
				return event, nil
			}
		case raw, ok := <-node.conn:
			if ok {
				lost = node.noteConn(raw)
			}
		case raw, ok := <-node.local:
			if ok {
				lost = node.takeLocal(raw)
			}
		case raw, ok := <-node.notices:
			if ok {
				node.noteNotice(raw)
			}
		}
		if lost != nil {
			event, _, err := failed(lost)

			return event, err
		}
	}
}

// errAdminUnanswered means that the node has no code for the request, although no
// excluded module announces it.
var errAdminUnanswered = errors.New("the node acknowledged the request without answering: its firmware lacks this, or managed mode is on")

// adminAnswerGrace is how long a response may still follow an acknowledgement.
const adminAnswerGrace = time.Second

// deliveryError is a message which ends as failed.
type deliveryError struct {
	wantResponse bool
	// reason is the name of a routing error, if one is known.
	reason string
}

func (e *deliveryError) Error() string {
	text := "device reported settings failure"
	if e.wantResponse {
		text = "device rejected admin request"
	}
	if e.reason != "" {
		text += ": " + e.reason
	}

	return text
}

// unacknowledged reports whether the reason is a missing answer, which is no
// refusal: the message may have arrived.
func (e *deliveryError) unacknowledged() bool {
	switch generated.Routing_Error(generated.Routing_Error_value[e.reason]) {
	case generated.Routing_MAX_RETRANSMIT, generated.Routing_TIMEOUT, generated.Routing_NO_RESPONSE:
		return true
	default:
		return false
	}
}

// sendAdmin is a low-level helper that sends one admin message and normalizes the
// returned packet ID string into uint32 so higher-level wait helpers can correlate events.
func (s *NodeSettingsService) sendAdmin(node *nodeLink, wantResponse bool, message *generated.AdminMessage) (uint32, error) {
	switch message.GetPayloadVariant().(type) {
	case *generated.AdminMessage_SetFixedPosition, *generated.AdminMessage_RemoveFixedPosition:
		s.position.Forget()
	}
	packetIDRaw, err := s.radio.SendAdmin(node.num, nodeSettingsChannel, wantResponse, message, node.localNodeID())
	if err != nil {
		return 0, nodeRequestError(err)
	}
	packetID, err := parsePacketID(packetIDRaw)
	if err != nil {
		return 0, err
	}

	return packetID, nil
}

func (s *NodeSettingsService) isConnected() bool {
	if s.connStatus == nil {
		return false
	}
	status, known := s.connStatus()

	return known && status.State == busmsg.ConnectionStateConnected
}

func parseNodeID(raw string) (uint32, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("node id is empty")
	}
	if strings.HasPrefix(raw, "!") {
		v, err := strconv.ParseUint(strings.TrimPrefix(raw, "!"), 16, 32)
		if err != nil {
			return 0, fmt.Errorf("parse node id %q: %w", raw, err)
		}

		return uint32(v), nil
	}
	if strings.HasPrefix(strings.ToLower(raw), "0x") {
		v, err := strconv.ParseUint(raw, 0, 32)
		if err != nil {
			return 0, fmt.Errorf("parse node id %q: %w", raw, err)
		}

		return uint32(v), nil
	}
	v, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("parse node id %q: %w", raw, err)
	}

	return uint32(v), nil
}

func parsePacketID(raw string) (uint32, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("empty packet id")
	}
	v, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("parse packet id %q: %w", raw, err)
	}

	return uint32(v), nil
}

func boolPtr(value bool) *bool {
	return &value
}

func cloneBytes(value []byte) []byte {
	if len(value) == 0 {
		return nil
	}

	out := make([]byte, len(value))
	copy(out, value)

	return out
}

func cloneBytesList(values [][]byte) [][]byte {
	if len(values) == 0 {
		return nil
	}

	out := make([][]byte, 0, len(values))
	for _, value := range values {
		out = append(out, cloneBytes(value))
	}

	return out
}

func matchesAdminResponse(event busmsg.AdminMessageEvent, requestID uint32) bool {
	if event.ReplyID != 0 {
		return event.ReplyID == requestID
	}

	return event.RequestID == requestID
}

func isRetriableReadError(err error) bool {
	return errors.Is(err, context.DeadlineExceeded)
}
