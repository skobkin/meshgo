package radio

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/transport"
)

const (
	initialRetryDelay = time.Second
	maxRetryDelay     = 15 * time.Second

	readTimeout = 30 * time.Second
	// A healthy node can be silent for a long time, so it is asked for something
	// before it is given up. Heartbeats don't help: older firmware ignores them.
	probeAfterIdleReads = 3
	dropAfterIdleReads  = 4
)

var errNodeNotResponding = errors.New("node is not responding")

// SendResult is the async outcome of a user message send request.
type SendResult struct {
	Message domain.ChatMessage
	Err     error
}

type sendRequest struct {
	chatKey string
	text    string
	opts    TextSendOptions
	result  chan SendResult
}

type ackTrackState struct {
	targetNodeNum uint32
}

// Service runs transport I/O, codec translation, and bus publication loops.
type Service struct {
	logger    *slog.Logger
	transport transport.Transport
	codec     Codec
	bus       bus.MessageBus
	outbox    chan sendRequest
	retryNow  chan struct{}

	connectingMu sync.Mutex
	connecting   bool

	// fullDownloadDone is true once the node has sent everything, including its
	// node list, on the current connection.
	fullDownloadDone atomic.Bool
	download         downloadState

	ackTrackMu sync.Mutex
	ackTrack   map[string]ackTrackState
}

type localNodeIDCodec interface {
	LocalNodeID() string
}

func NewService(logger *slog.Logger, b bus.MessageBus, tr transport.Transport, codec Codec) *Service {
	return &Service{
		logger:    logger,
		transport: tr,
		codec:     codec,
		bus:       b,
		outbox:    make(chan sendRequest, 128),
		ackTrack:  make(map[string]ackTrackState),
		retryNow:  make(chan struct{}, 1),
	}
}

// RetryNow makes the service reconnect without waiting for the next attempt, for
// example because the connection settings have changed.
//
// During an attempt it does nothing. Otherwise it would start another one right
// after this one, even if the user has just canceled it.
func (s *Service) RetryNow() {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	if s.connecting {
		return
	}
	select {
	case s.retryNow <- struct{}{}:
	default:
	}
}

// connect runs one connection attempt.
func (s *Service) connect(ctx context.Context) error {
	s.setConnecting(true)
	defer s.setConnecting(false)

	return s.transport.Connect(ctx)
}

func (s *Service) setConnecting(connecting bool) {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	s.connecting = connecting
	if connecting {
		// This attempt is what an earlier RetryNow has asked for.
		select {
		case <-s.retryNow:
		default:
		}
	}
}

// waitForUser waits until RetryNow is called. It reports false if ctx has ended.
func (s *Service) waitForUser(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-s.retryNow:
		return true
	}
}

// waitForRetry waits before the next attempt and returns the delay for the one
// after it. It reports false if ctx has ended.
func (s *Service) waitForRetry(ctx context.Context, backoff time.Duration) (time.Duration, bool) {
	timer := time.NewTimer(backoff)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return 0, false
	case <-s.retryNow:
		return initialRetryDelay, true
	case <-timer.C:
		if backoff < maxRetryDelay {
			backoff *= 2
		}

		return backoff, true
	}
}

func (s *Service) Start(ctx context.Context) {
	go s.runOutbox(ctx)
	go s.runTransport(ctx)
}

func (s *Service) SendText(chatKey, text string, opts TextSendOptions) <-chan SendResult {
	resCh := make(chan SendResult, 1)
	chatKey = strings.TrimSpace(chatKey)
	if chatKey == "" {
		resCh <- SendResult{Err: errors.New("chat key is required")}
		close(resCh)

		return resCh
	}
	if utf8.RuneCountInString(text) == 0 {
		resCh <- SendResult{Err: errors.New("message body is empty")}
		close(resCh)

		return resCh
	}
	if len([]byte(text)) > 200 {
		resCh <- SendResult{Err: fmt.Errorf("message body exceeds 200 bytes: %d", len([]byte(text)))}
		close(resCh)

		return resCh
	}

	s.outbox <- sendRequest{chatKey: chatKey, text: text, opts: opts, result: resCh}

	return resCh
}

func (s *Service) LocalNodeID() string {
	codec, ok := s.codec.(localNodeIDCodec)
	if !ok {
		return ""
	}

	return strings.TrimSpace(codec.LocalNodeID())
}

func (s *Service) runTransport(ctx context.Context) {
	backoff := initialRetryDelay
	// silent is the status of a connection dropped because the node didn't answer.
	// Its error stays visible while connecting again, until the node is heard.
	var silent busmsg.ConnectionStatus
	for {
		if err := ctx.Err(); err != nil {
			return
		}

		status := s.connStatus(busmsg.ConnectionStateConnecting, nil)
		// Another target has not failed yet.
		if status.TransportName == silent.TransportName && status.Target == silent.Target {
			status.Err = silent.Err
		}
		s.bus.Publish(bus.TopicConnStatus, status)
		if err := s.connect(ctx); err != nil {
			silent = busmsg.ConnectionStatus{}
			if errors.Is(err, transport.ErrReplaced) {
				// RetryNow has no effect if the canceled attempt outlasts the change.
				s.logger.Info("connection settings have changed, connecting again")
				backoff = initialRetryDelay

				continue
			}
			if userAction := new(transport.UserActionError); errors.As(err, &userAction) {
				s.logger.Warn("transport connect needs the user, pausing", "error", err)
				s.publishPaused(err)
				if !s.waitForUser(ctx) {
					return
				}
				backoff = initialRetryDelay

				continue
			}
			s.publishConnStatus(busmsg.ConnectionStateReconnecting, err)
			s.logger.Error("transport connect failed", "error", err)
			var ok bool
			if backoff, ok = s.waitForRetry(ctx, backoff); !ok {
				return
			}

			continue
		}

		backoff = initialRetryDelay
		s.fullDownloadDone.Store(false)
		s.download.reset()
		s.requestConfig(ctx)

		keepAliveCtx, cancelKeepAlive := context.WithCancel(ctx)
		go s.runKeepAlive(keepAliveCtx)
		err := s.runReader(ctx)
		cancelKeepAlive()
		_ = s.transport.Close()
		dropped := s.connStatus(busmsg.ConnectionStateReconnecting, err)
		silent = busmsg.ConnectionStatus{}
		if errors.Is(err, errNodeNotResponding) {
			silent = dropped
		}
		s.bus.Publish(bus.TopicConnStatus, dropped)

		var ok bool
		if backoff, ok = s.waitForRetry(ctx, backoff); !ok {
			return
		}
	}
}

// runReader handles the frames of one connection until it fails. The connection
// is reported as established once the node has sent something.
func (s *Service) runReader(ctx context.Context) error {
	var frames, idleReads int
	lastFrame := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		readCtx, cancel := context.WithTimeout(ctx, readTimeout)
		payload, err := s.transport.ReadFrame(readCtx)
		cancel()
		idle := errors.Is(err, transport.ErrIdle)
		if idle {
			idleReads++
			if idleReads >= dropAfterIdleReads {
				err = errNodeNotResponding
			}
		}
		if err != nil && !errors.Is(err, transport.ErrIdle) {
			if ctx.Err() == nil {
				s.logger.Warn("connection dropped", "error", err, "silence", time.Since(lastFrame), "frames", frames)
			}

			return err
		}

		if !idle {
			frames++
			idleReads = 0
			lastFrame = time.Now()
			if frames == 1 {
				s.publishConnStatus(busmsg.ConnectionStateConnected, nil)
			}
			s.handleFrame(ctx, payload)
		}

		// Both rules may be due at once, and one request serves both.
		probe := idle && idleReads == probeAfterIdleReads
		repeat := s.download.repeatDue()
		if probe {
			s.logger.Info("node is silent, asking it for data", "silence", time.Since(lastFrame))
		}
		if repeat {
			s.logger.Info("download is incomplete, asking again", "silence", time.Since(lastFrame))
		}
		if probe || repeat {
			s.requestConfig(ctx)
		}
	}
}

// handleFrame decodes one frame and publishes what it contains.
func (s *Service) handleFrame(ctx context.Context, payload []byte) {
	s.bus.Publish(bus.TopicRawFrameIn, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(payload)), Len: len(payload)})
	decoded, err := s.codec.DecodeFromRadio(payload)
	if err != nil {
		s.logger.Warn("decode fromradio failed", "error", err)

		return
	}
	if decoded.DownloadFrame {
		s.download.progressed()
	}
	if decoded.WantConfigReady {
		s.download.reset()
		// Only full requests are sent until the first one completes.
		if s.fullDownloadDone.CompareAndSwap(false, true) {
			s.logger.Debug("full download completed")
		}
	}
	if decoded.Rebooted {
		// The node sends nothing after a reboot until it is asked.
		s.logger.Info("node has rebooted, asking it for data")
		s.requestConfig(ctx)
	}
	s.bus.Publish(bus.TopicRadioFrom, decoded)

	if decoded.NodeCoreUpdate != nil {
		s.bus.Publish(bus.TopicNodeCore, *decoded.NodeCoreUpdate)
	}
	if decoded.NodePositionUpdate != nil {
		s.bus.Publish(bus.TopicNodePosition, *decoded.NodePositionUpdate)
	}
	if decoded.NodeTelemetryUpdate != nil {
		s.bus.Publish(bus.TopicNodeTelemetry, *decoded.NodeTelemetryUpdate)
	}
	if decoded.Channels != nil {
		s.bus.Publish(bus.TopicChannels, *decoded.Channels)
	}
	if decoded.ConfigSnapshot != nil {
		s.bus.Publish(bus.TopicConfigSnapshot, *decoded.ConfigSnapshot)
	}
	if decoded.TextMessage != nil {
		s.bus.Publish(bus.TopicTextMessage, *decoded.TextMessage)
	}
	if decoded.AdminMessage != nil {
		s.bus.Publish(bus.TopicAdminMessage, *decoded.AdminMessage)
	}
	if decoded.Traceroute != nil {
		s.bus.Publish(bus.TopicTraceroute, *decoded.Traceroute)
	}
	if decoded.MessageStatus != nil {
		status := s.normalizeMessageStatus(*decoded.MessageStatus)
		s.bus.Publish(bus.TopicMessageStatus, status)
	}
}

func (s *Service) runKeepAlive(ctx context.Context) {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			payload, err := s.codec.EncodeHeartbeat()
			if err != nil {
				s.logger.Debug("encode heartbeat failed", "error", err)

				continue
			}
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = s.transport.WriteFrame(writeCtx, payload)
			cancel()
			if err != nil {
				s.logger.Debug("heartbeat write failed", "error", err)

				continue
			}
			s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(payload)), Len: len(payload)})
		}
	}
}

func (s *Service) runOutbox(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-s.outbox:
			res := s.handleSend(ctx, req)
			req.result <- res
			close(req.result)
		}
	}
}

func (s *Service) handleSend(ctx context.Context, req sendRequest) SendResult {
	encoded, err := s.codec.EncodeText(req.chatKey, req.text, req.opts)
	if err != nil {
		return SendResult{Err: fmt.Errorf("encode outgoing message: %w", err)}
	}
	writeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	err = s.transport.WriteFrame(writeCtx, encoded.Payload)
	cancel()
	if err != nil {
		return SendResult{Err: fmt.Errorf("send outgoing frame: %w", err)}
	}

	now := time.Now()
	initialStatus := domain.MessageStatusPending
	if encoded.WantAck {
		s.markAckTracked(encoded.DeviceMessageID, encoded.TargetNodeNum)
	}
	msg := domain.ChatMessage{
		DeviceMessageID:        encoded.DeviceMessageID,
		ReplyToDeviceMessageID: strings.TrimSpace(req.opts.ReplyToDeviceMessageID),
		Emoji:                  req.opts.Emoji,
		ChatKey:                req.chatKey,
		Direction:              domain.MessageDirectionOut,
		Body:                   req.text,
		Status:                 initialStatus,
		At:                     now,
		MetaJSON:               outgoingMessageMetaJSON(s.LocalNodeID()),
	}

	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})
	s.bus.Publish(bus.TopicTextMessage, msg)

	return SendResult{Message: msg}
}

// requestConfig asks the node for its data and logs a failure.
func (s *Service) requestConfig(ctx context.Context) {
	if err := s.sendWantConfig(ctx); err != nil {
		s.logger.Warn("want_config send failed", "error", err)
	}
}

// sendWantConfig is the only place which chooses between a full download and the
// config alone.
func (s *Service) sendWantConfig(ctx context.Context) error {
	encode := s.codec.EncodeWantConfig
	if s.fullDownloadDone.Load() {
		encode = s.codec.EncodeWantConfigOnly
	}
	payload, _, err := encode()
	if err != nil {
		return err
	}
	// Before writing, so that a quick reply can't come first. A failed write is
	// repeated like a lost request.
	s.download.requested()
	writeCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if err := s.transport.WriteFrame(writeCtx, payload); err != nil {
		return err
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(payload)), Len: len(payload)})

	return nil
}

func (s *Service) SendAdmin(to uint32, channel uint32, wantResponse bool, payload *generated.AdminMessage) (string, error) {
	if payload == nil {
		return "", fmt.Errorf("admin payload is required")
	}
	encoded, err := s.codec.EncodeAdmin(to, channel, wantResponse, payload)
	if err != nil {
		return "", fmt.Errorf("encode admin payload: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err = s.transport.WriteFrame(writeCtx, encoded.Payload)
	cancel()
	if err != nil {
		return "", fmt.Errorf("send admin frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

func (s *Service) SendTraceroute(to uint32, channel uint32) (string, error) {
	encoded, err := s.codec.EncodeTraceroute(to, channel)
	if err != nil {
		return "", fmt.Errorf("encode traceroute packet: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err = s.transport.WriteFrame(writeCtx, encoded.Payload)
	cancel()
	if err != nil {
		return "", fmt.Errorf("send traceroute frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

func (s *Service) SendNodeInfoRequest(to uint32, channel uint32, requester *generated.User) (string, error) {
	encoded, err := s.codec.EncodeNodeInfoRequest(to, channel, requester)
	if err != nil {
		return "", fmt.Errorf("encode node info request: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err = s.transport.WriteFrame(writeCtx, encoded.Payload)
	cancel()
	if err != nil {
		return "", fmt.Errorf("send node info request frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

func (s *Service) SendTelemetryRequest(to uint32, channel uint32, kind TelemetryRequestKind) (string, error) {
	encoded, err := s.codec.EncodeTelemetryRequest(to, channel, kind)
	if err != nil {
		return "", fmt.Errorf("encode telemetry request: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err = s.transport.WriteFrame(writeCtx, encoded.Payload)
	cancel()
	if err != nil {
		return "", fmt.Errorf("send telemetry request frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

func (s *Service) publishConnStatus(state busmsg.ConnectionState, err error) {
	s.bus.Publish(bus.TopicConnStatus, s.connStatus(state, err))
}

func (s *Service) publishPaused(err error) {
	status := s.connStatus(busmsg.ConnectionStateDisconnected, err)
	status.Paused = busmsg.ConnectionPauseFailed
	if errors.Is(err, transport.ErrPairingCanceled) {
		status.Paused = busmsg.ConnectionPauseCanceled
	}
	s.bus.Publish(bus.TopicConnStatus, status)
}

func (s *Service) connStatus(state busmsg.ConnectionState, err error) busmsg.ConnectionStatus {
	status := busmsg.ConnectionStatus{
		State:         state,
		TransportName: s.transport.Name(),
		Timestamp:     time.Now(),
	}
	if provider, ok := s.transport.(transport.StatusTargetResolver); ok {
		status.Target = strings.TrimSpace(provider.StatusTarget())
	}
	if err != nil {
		status.Err = err.Error()
	}

	return status
}

func outgoingMessageMetaJSON(localNodeID string) string {
	localNodeID = strings.TrimSpace(localNodeID)
	if localNodeID == "" {
		return ""
	}
	raw, err := json.Marshal(map[string]any{
		"from": localNodeID,
	})
	if err != nil {
		return ""
	}

	return string(raw)
}

func (s *Service) markAckTracked(deviceMessageID string, targetNodeNum uint32) {
	deviceMessageID = strings.TrimSpace(deviceMessageID)
	if deviceMessageID == "" {
		return
	}
	s.ackTrackMu.Lock()
	s.ackTrack[deviceMessageID] = ackTrackState{targetNodeNum: targetNodeNum}
	s.ackTrackMu.Unlock()
}

func (s *Service) clearAckTracked(deviceMessageID string) {
	deviceMessageID = strings.TrimSpace(deviceMessageID)
	if deviceMessageID == "" {
		return
	}
	s.ackTrackMu.Lock()
	delete(s.ackTrack, deviceMessageID)
	s.ackTrackMu.Unlock()
}

func (s *Service) ackTrackStateFor(deviceMessageID string) (ackTrackState, bool) {
	deviceMessageID = strings.TrimSpace(deviceMessageID)
	if deviceMessageID == "" {
		return ackTrackState{}, false
	}
	s.ackTrackMu.Lock()
	state, ok := s.ackTrack[deviceMessageID]
	s.ackTrackMu.Unlock()

	return state, ok
}

func (s *Service) normalizeMessageStatus(update domain.MessageStatusUpdate) domain.MessageStatusUpdate {
	switch update.Status {
	case domain.MessageStatusPending, domain.MessageStatusSent:
		// No normalization needed for these statuses.
	case domain.MessageStatusAcked:
		state, tracked := s.ackTrackStateFor(update.DeviceMessageID)
		if !tracked {
			return update
		}
		if state.targetNodeNum == broadcastNodeNum {
			update.Status = domain.MessageStatusSent
			s.clearAckTracked(update.DeviceMessageID)

			return update
		}
		if update.FromNodeNum != 0 && update.FromNodeNum != state.targetNodeNum {
			update.Status = domain.MessageStatusSent

			return update
		}
		s.clearAckTracked(update.DeviceMessageID)
	case domain.MessageStatusFailed:
		s.clearAckTracked(update.DeviceMessageID)
	}

	return update
}
