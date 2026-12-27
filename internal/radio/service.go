package radio

import (
	"cmp"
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
	// sendTimeout bounds writing a message, and waiting to be allowed to.
	sendTimeout = 8 * time.Second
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
	// confirmed is set once a broadcast was heard from somewhere else.
	confirmed bool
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
	// retryAsked is set by a RetryNow during the running or the last attempt.
	retryAsked bool

	// fullDownloadDone is true once the node has sent everything, including its
	// node list, on the current connection.
	fullDownloadDone atomic.Bool
	download         downloadState
	channels         channelState
	progress         downloadProgress
	// requestLock is held from encoding a want_config until it is written, so
	// that the last one written is the one which is awaited.
	requestLock chanLock
	// refresh asks the current connection for a full config.
	refresh chan struct{}
	node    connectedNode

	nodeNumbers nodeNumbers
	proxyGate   proxyGate

	ackTrackMu sync.Mutex
	ackTrack   map[string]ackTrackState
}

type localNodeIDCodec interface {
	LocalNodeID() string
}

func NewService(logger *slog.Logger, b bus.MessageBus, tr transport.Transport, codec Codec, options ...ServiceOption) *Service {
	s := &Service{
		logger:    logger,
		transport: tr,
		codec:     codec,
		bus:       b,
		outbox:    make(chan sendRequest, 128),
		ackTrack:  make(map[string]ackTrackState),
		retryNow:  make(chan struct{}, 1),

		channels:    channelState{lock: make(chanLock, 1)},
		requestLock: make(chanLock, 1),
		refresh:     make(chan struct{}, 1),
		node:        connectedNode{lock: make(chanLock, 1)},
	}
	s.newEpoch()
	for _, option := range options {
		option(s)
	}

	return s
}

// RequestFullConfig asks a connected node for everything without waiting. Call
// it after changing something which only a full download shows.
func (s *Service) RequestFullConfig() {
	s.nodeNumbers.takeStale()
	s.download.requireFull()
	select {
	case s.refresh <- struct{}{}:
	default:
	}
}

// RetryNow makes the service reconnect without waiting for the next attempt, for
// example because the connection settings have changed.
//
// During an attempt it starts no other one. Otherwise there would be another one
// right after this one, even if the user has just canceled it. Only an attempt
// which fails with an offer to retry, or because a pairing is needed, is followed
// at once: the request may have come too late for it.
func (s *Service) RetryNow() {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	if s.connecting {
		s.retryAsked = true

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
		s.retryAsked = false
		// This attempt is what an earlier RetryNow has asked for.
		select {
		case <-s.retryNow:
		default:
		}
	}
}

func (s *Service) retryWasAsked() bool {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()

	return s.retryAsked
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
	// carried is a failure which stays visible while connecting again: of a
	// connection dropped because the node didn't answer, until it is heard, or of
	// an attempt which offers a retry, which is hard to catch between attempts.
	var carried busmsg.ConnectionStatus
	for {
		if err := ctx.Err(); err != nil {
			return
		}

		status := s.connStatus(busmsg.ConnectionStateConnecting, nil)
		// Another target has not failed yet.
		if status.TransportName == carried.TransportName && status.Target == carried.Target {
			status.Err, status.OfferRetry = carried.Err, carried.OfferRetry
		}
		s.bus.Publish(bus.TopicConnStatus, status)
		if err := s.connect(ctx); err != nil {
			carried = busmsg.ConnectionStatus{}
			if errors.Is(err, transport.ErrReplaced) {
				// RetryNow has no effect if the canceled attempt outlasts the change.
				s.logger.Info("connection settings have changed, connecting again")
				backoff = initialRetryDelay

				continue
			}
			if userAction := new(transport.UserActionError); errors.As(err, &userAction) {
				if errors.Is(err, transport.ErrPairingNeeded) && s.retryWasAsked() {
					s.logger.Info("pairing is needed and was asked for, connecting again", "error", err)
					backoff = initialRetryDelay

					continue
				}
				s.logger.Warn("transport connect needs the user, pausing", "error", err)
				s.publishPaused(err)
				if !s.waitForUser(ctx) {
					return
				}
				backoff = initialRetryDelay

				continue
			}
			failed := s.connStatus(busmsg.ConnectionStateReconnecting, err)
			s.bus.Publish(bus.TopicConnStatus, failed)
			s.logger.Error("transport connect failed", "error", err)
			if failed.OfferRetry {
				carried = failed
				if s.retryWasAsked() {
					backoff = initialRetryDelay

					continue
				}
			}
			var ok bool
			if backoff, ok = s.waitForRetry(ctx, backoff); !ok {
				return
			}

			continue
		}

		backoff = initialRetryDelay
		// There is nothing to retry anymore, although the node isn't heard yet.
		if carried.OfferRetry {
			carried = busmsg.ConnectionStatus{}
			s.publishConnStatus(busmsg.ConnectionStateConnecting, nil)
		}
		s.fullDownloadDone.Store(false)
		s.download.reset()
		s.newEpoch()
		s.announceDownload()
		s.channels.forgetWrites()
		// Whatever was asked for before is covered by the request below.
		select {
		case <-s.refresh:
		default:
		}
		s.requestConfig(ctx)

		connCtx, cancelConn := context.WithCancel(ctx)
		go s.runKeepAlive(connCtx)
		go s.runRefresh(connCtx)
		err := s.runReader(ctx)
		cancelConn()
		s.proxyGate.shut(0)
		s.newEpoch()
		// Before the status, so that no one learns of the next connection first.
		s.nodeNumbers.forget()
		_ = s.transport.Close()
		s.node.forget(ctx)
		dropped := s.connStatus(busmsg.ConnectionStateReconnecting, err)
		carried = busmsg.ConnectionStatus{}
		if errors.Is(err, errNodeNotResponding) {
			carried = dropped
		}
		s.bus.Publish(bus.TopicConnStatus, dropped)
		// After the status, so that the UI doesn't take the download which now
		// has to be made for one which is under way.
		s.announceDownload()

		var ok bool
		if backoff, ok = s.waitForRetry(ctx, backoff); !ok {
			return
		}
	}
}

// runRefresh sends the requests of RequestFullConfig, because the reader may be
// waiting for a frame.
func (s *Service) runRefresh(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.refresh:
			s.requestConfig(ctx)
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
			// Nothing is being loaded until the node starts to answer. Without
			// this, a node which only passes on mesh traffic seems to load for ever.
			if s.progress.retry() {
				s.announceDownload()
			}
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
	if start := decoded.DownloadStart; start != nil && start.NodeID != "" {
		s.node.identify(start.NodeID)
	}
	// Before the completion below, which ends the progress.
	if s.progress.apply(decoded) {
		s.announceDownload()
	}
	if decoded.WantConfigReady {
		// Only full requests are sent until the first one completes.
		if s.fullDownloadDone.CompareAndSwap(false, true) {
			s.logger.Debug("full download completed")
		}
		s.proxyGate.answered(decoded.ConfigCompleteID)
		// Before the completion is published and the next frame is read, so that
		// whatever follows finds the chats in step with the channels.
		s.finishDownload(ctx, decoded)
	}
	if decoded.Rebooted {
		// The node sends nothing after a reboot until it is asked.
		s.logger.Info("node has rebooted, asking it for data")
		s.nodeNumbers.rebooted()
		s.newEpoch()
		s.announceDownload()
		s.download.expect()
		s.requestConfig(ctx)
	}
	if decoded.MessageStatus != nil {
		s.confirmWrite(ctx, decoded.MessageStatus.DeviceMessageID)
	}
	if decoded.TextMessage != nil {
		if !domain.IsDMKey(decoded.TextMessage.ChatKey) {
			s.retrySync(ctx)
		}
		decoded.TextMessage.ChatRevision = s.channels.revision.Load()
	}
	if decoded.LocalNode != nil {
		decoded.LocalNode.PreviousNum = s.nodeNumbers.note(decoded.LocalNode.NodeNum)
	}
	s.bus.Publish(bus.TopicRadioFrom, decoded)
	// Before the statuses, so that a save learns of a new number or a warning
	// no later than of the answer which follows it.
	if decoded.LocalNode != nil {
		s.bus.Publish(bus.TopicLocalNode, *decoded.LocalNode)
	}
	if notification := decoded.ClientNotification; notification != nil {
		s.logger.Debug("notification from the node", "level", notification.Level, "message", notification.Message)
		s.bus.Publish(bus.TopicClientNotification, *notification)
	}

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

// finishDownload stops waiting for the last request if the node has answered it
// with everything that was needed.
func (s *Service) finishDownload(ctx context.Context, decoded DecodedFrame) {
	number, epoch, ok := s.download.answered(decoded.ConfigCompleteID)
	if !ok {
		return
	}
	if s.channels.sync != nil {
		if decoded.ChannelDownload == nil {
			s.logger.Warn("download has no complete channel list or no LoRa config, asking again later")
			s.downloadFailed()

			return
		}
		if !s.syncDownload(ctx, decoded.ChannelDownload, epoch) {
			s.channels.unsynced = &unsyncedList{download: decoded.ChannelDownload, number: number, epoch: epoch}
			s.downloadFailed()

			return
		}
		s.channels.unsynced = nil
	}
	s.download.completed(number)
}

// downloadFailed keeps a download which was of no use to be repeated.
func (s *Service) downloadFailed() {
	s.download.failed()
	if s.progress.retry() {
		s.announceDownload()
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
	revision := s.channels.revision.Load()
	// DM keys never move, so only channel messages depend on the channel list.
	if s.channels.sync != nil && !domain.IsDMKey(req.chatKey) {
		// Other messages wait in line behind this one, so it can't wait for ever.
		lockCtx, cancel := context.WithTimeout(ctx, sendTimeout)
		locked := s.channels.lock.lock(lockCtx)
		cancel()
		if !locked {
			if err := ctx.Err(); err != nil {
				return SendResult{Err: err}
			}

			return SendResult{Err: ErrChannelsUnknown}
		}
		// Held until the message is published.
		defer s.channels.lock.unlock()
		if err := s.checkChannel(req.opts.ChatRevision); err != nil {
			return SendResult{Err: err}
		}
		revision = req.opts.ChatRevision
	}
	if req.opts.LocalNodeID != "" {
		lockCtx, cancel := context.WithTimeout(ctx, sendTimeout)
		locked := s.node.lock.lock(lockCtx)
		cancel()
		if !locked {
			return SendResult{Err: cmp.Or(ctx.Err(), ErrNodeUnknown)}
		}
		// Held until the message is written.
		defer s.node.lock.unlock()
		if err := s.node.check(req.opts.LocalNodeID); err != nil {
			return SendResult{Err: err}
		}
	}
	encoded, err := s.codec.EncodeText(req.chatKey, req.text, req.opts)
	if err != nil {
		return SendResult{Err: fmt.Errorf("encode outgoing message: %w", err)}
	}
	// Before the write, as the node can answer before the write returns.
	if encoded.WantAck {
		s.markAckTracked(encoded.DeviceMessageID, encoded.TargetNodeNum)
	}
	writeCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	err = s.transport.WriteFrame(writeCtx, encoded.Payload)
	cancel()
	if err != nil {
		s.clearAckTracked(encoded.DeviceMessageID)

		return SendResult{Err: fmt.Errorf("send outgoing frame: %w", err)}
	}

	now := time.Now()
	initialStatus := domain.MessageStatusPending
	replaces := strings.TrimSpace(req.opts.ReplacesDeviceMessageID)
	// Nothing more is expected of the attempt which this one takes over from.
	s.clearAckTracked(replaces)
	msg := domain.ChatMessage{
		DeviceMessageID:        encoded.DeviceMessageID,
		ReplyToDeviceMessageID: strings.TrimSpace(req.opts.ReplyToDeviceMessageID),
		Emoji:                  req.opts.Emoji,
		ChatKey:                req.chatKey,
		ChatRevision:           revision,
		Direction:              domain.MessageDirectionOut,
		Body:                   req.text,
		Status:                 initialStatus,
		At:                     now,
		MetaJSON:               outgoingMessageMetaJSON(s.LocalNodeID()),

		ReplacesDeviceMessageID: replaces,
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
	if !s.requestLock.lock(ctx) {
		return ctx.Err()
	}
	defer s.requestLock.unlock()

	encode := s.codec.EncodeWantConfig
	// A config-only id is the same every time, so a late answer to an earlier one
	// could pass for the answer to a request made after a change.
	if s.fullDownloadDone.Load() && !s.download.needsFull() {
		encode = s.codec.EncodeWantConfigOnly
	}
	payload, id, err := encode()
	if err != nil {
		return err
	}
	// Before writing, so that a quick reply can't come first. A failed write is
	// repeated like a lost request.
	s.download.requested(id, &s.channels.epoch)
	s.proxyGate.shut(id)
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
	defer cancel()
	if payload.GetSetChannel() != nil {
		// No want_config may be written between here and set_channel, or its
		// answer would pass for a list from after the change.
		if !s.requestLock.lock(writeCtx) {
			return "", fmt.Errorf("send admin frame: %w", writeCtx.Err())
		}
		defer s.requestLock.unlock()
		if err := s.invalidateChannels(writeCtx, encoded.DeviceMessageID); err != nil {
			return "", fmt.Errorf("send admin frame: %w", err)
		}
	}
	if err := s.transport.WriteFrame(writeCtx, encoded.Payload); err != nil {
		return "", fmt.Errorf("send admin frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

// invalidateChannels makes the slots unknown because they are about to change.
// It waits for a channel message which is going out, to keep it before the change.
func (s *Service) invalidateChannels(ctx context.Context, writeID string) error {
	if !s.channels.lock.lock(ctx) {
		return fmt.Errorf("wait for the channel list: %w", ctx.Err())
	}
	// Deferred first, to announce after the lock is free.
	defer s.announceDownload()
	defer s.channels.lock.unlock()
	s.newEpoch()
	// Should nobody ask for the new list, the request is repeated.
	s.download.requireFull()
	s.channels.rememberWrite(channelWrite{id: writeID, requests: s.download.requestCount()})

	return nil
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
		status.OfferRetry = errors.Is(err, transport.ErrPairingMayBeBroken) ||
			errors.Is(err, transport.ErrPairingMayBeNeeded)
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

func (s *Service) confirmAckTracked(deviceMessageID string) {
	deviceMessageID = strings.TrimSpace(deviceMessageID)
	s.ackTrackMu.Lock()
	defer s.ackTrackMu.Unlock()
	if state, ok := s.ackTrack[deviceMessageID]; ok {
		state.confirmed = true
		s.ackTrack[deviceMessageID] = state
	}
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
			// Stays tracked: an echo through MQTT doesn't stop the node from
			// repeating the broadcast. It confirms every repetition which comes
			// back and reports a failure in the end.
			s.confirmAckTracked(update.DeviceMessageID)
			update.Status = domain.MessageStatusSent

			return update
		}
		if update.FromNodeNum != 0 && update.FromNodeNum != state.targetNodeNum {
			update.Status = domain.MessageStatusSent

			return update
		}
		s.clearAckTracked(update.DeviceMessageID)
	case domain.MessageStatusFailed:
		if state, _ := s.ackTrackStateFor(update.DeviceMessageID); state.confirmed {
			update.Status, update.Reason = domain.MessageStatusSent, ""
		}
		// Stays tracked: a message which waited for the MQTT broker is confirmed
		// after the node has given up, and that is no delivery.
	}

	return update
}
