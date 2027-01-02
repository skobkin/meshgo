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
	// Waypoint is set instead of Message by SendWaypoint.
	Waypoint domain.WaypointPacket
	Err      error
}

type sendRequest struct {
	chatKey string
	// chatRevision and localNodeID are what the sender meant, as in
	// TextSendOptions.
	chatRevision uint64
	localNodeID  string
	payload      outboxPayload
	result       chan SendResult
	// link is the connection which was there when the message was queued.
	link linkTicket
}

// outboxPayload is what one kind of message does on its way out.
type outboxPayload struct {
	// encode is called once the channel and the node have been checked.
	encode func() (EncodedText, error)
	// publish tells about a frame which was written. revision is the chat revision
	// which the chat key belongs to.
	publish func(sent EncodedText, revision uint64) SendResult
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

	// connectingMu guards what the connection loop is doing and what the user
	// wants from it.
	connectingMu sync.Mutex
	connecting   bool
	// retryAsked is set by a RetryNow or Connect during the running or the last attempt.
	retryAsked bool
	linked     bool
	// cancelRound is nil once Disconnect has used it, until the next round.
	cancelRound context.CancelCauseFunc
	prepare     func()
	// stopped is set from Disconnect until Connect. It changes under connectingMu.
	stopped atomic.Bool
	// wake is signalled by Disconnect and Connect, see await.
	wake chan struct{}

	// Only the connection loop uses these: the status published last, whether it
	// announces an attempt which is still to start, and the Disconnect which was
	// last logged.
	published   busmsg.ConnectionStatus
	announced   bool
	loggedStops uint64

	// See writeFrame.
	writeGate chanLock
	link      atomic.Pointer[linkState]
	stops     atomic.Uint64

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
	identity    nodeIdentity
	proxyGate   proxyGate

	activity bus.Activity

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
		wake:      make(chan struct{}, 1),

		channels:    channelState{lock: make(chanLock, 1)},
		requestLock: make(chanLock, 1),
		refresh:     make(chan struct{}, 1),
		writeGate:   make(chanLock, 1),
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

// waitForUser waits until RetryNow or Connect is called. It reports false if ctx
// has ended.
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
	// Before anything can be sent, which would otherwise pass for a service
	// without connections.
	s.link.Store(&linkState{})
	s.activity.Start(ctx, s.bus)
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

	s.outbox <- sendRequest{
		chatKey:      chatKey,
		chatRevision: opts.ChatRevision,
		localNodeID:  opts.LocalNodeID,
		payload:      s.textPayload(chatKey, text, opts),
		result:       resCh,
		link:         s.ticket(),
	}

	return resCh
}

// SendWaypoint sends a waypoint to the chat waypoint.ChatKey, which was chosen
// at waypoint.ChatRevision, through the node waypoint.From. Once written,
// it is published like a received one, as the node doesn't send it back.
func (s *Service) SendWaypoint(waypoint domain.WaypointPacket, opts WaypointSendOptions) <-chan SendResult {
	resCh := make(chan SendResult, 1)
	// Without a node there is nobody to send it as.
	if domain.NormalizeNodeID(waypoint.From) == "" {
		resCh <- SendResult{Err: ErrNodeUnknown}
		close(resCh)

		return resCh
	}
	s.outbox <- sendRequest{
		chatKey:      waypoint.ChatKey,
		chatRevision: waypoint.ChatRevision,
		localNodeID:  waypoint.From,
		payload:      s.waypointPayload(waypoint, opts),
		result:       resCh,
		link:         s.ticket(),
	}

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
	// From here on there are connections. Start has done it already, unless a test
	// runs the loop alone.
	s.link.CompareAndSwap(nil, &linkState{})
	state := retryState{backoff: initialRetryDelay}
	for ctx.Err() == nil {
		round, cancel, ok := s.beginRound(ctx)
		if !ok {
			// Disconnect may have come right after a round which it didn't end.
			state = retryState{backoff: initialRetryDelay}
			// Nothing is in progress now, so the status can be asked for. It may
			// differ from what was published while something was.
			s.publishOffline(s.connStatus(busmsg.ConnectionStateDisconnected, nil))
			select {
			case <-ctx.Done():
				return
			case <-s.retryNow:
				// Either Connect, or the settings have changed and the status with them.
			}

			continue
		}
		stopped := s.runRound(ctx, round, &state)
		cancel(nil)
		if stopped {
			state = retryState{backoff: initialRetryDelay}
		}
	}
}

// retryState is what one round leaves to the next.
type retryState struct {
	backoff time.Duration
	// carried is a failure which stays visible while connecting again: of a
	// connection dropped because the node didn't answer, until it is heard, or of
	// an attempt which offers a retry, which is hard to catch between attempts.
	carried busmsg.ConnectionStatus
}

// runRound makes one connection attempt and serves the connection until it ends.
// It reports whether the user has disconnected.
func (s *Service) runRound(ctx, round context.Context, state *retryState) bool {
	status := s.connStatus(busmsg.ConnectionStateConnecting, nil)
	// Another target has not failed yet.
	if status.TransportName == state.carried.TransportName && status.Target == state.carried.Target {
		status.Err, status.OfferRetry = state.carried.Err, state.carried.OfferRetry
	}
	if !s.announced || !sameStatus(s.published, status) {
		s.publishStatus(status)
	}
	s.announced = false
	told, err := s.dial(ctx, round, status)
	// Before the error is looked at, as it may only tell about the cancellation.
	if stoppedByUser(round) {
		if !told {
			s.publishOffline(s.published)
		}
		s.finish(func() {
			// Closed before writes are let through to the transport again.
			if err == nil {
				_ = s.transport.Close()
			}
			s.setDialing(ctx, false)
		})

		return true
	}
	if err != nil {
		s.setDialing(ctx, false)
		state.carried = busmsg.ConnectionStatus{}
		if errors.Is(err, transport.ErrReplaced) {
			// RetryNow has no effect if the canceled attempt outlasts the change.
			s.logger.Info("connection settings have changed, connecting again")
			state.backoff = initialRetryDelay

			return false
		}
		if userAction := new(transport.UserActionError); errors.As(err, &userAction) {
			// An address can be saved while the attempt without one is ending.
			askedFor := errors.Is(err, transport.ErrPairingNeeded) || errors.Is(err, transport.ErrNotConfigured)
			if askedFor && s.retryWasAsked() {
				s.logger.Info("connecting again as asked for", "error", err)
				state.backoff = initialRetryDelay

				return s.endStopped(round)
			}
			if errors.Is(err, transport.ErrNotConfigured) {
				s.logger.Info("no node is set up, waiting for its address", "transport", status.TransportName)
			} else {
				s.logger.Warn("transport connect needs the user, pausing", "error", err)
			}
			s.publishPaused(err)
			if s.waitForUser(round) {
				state.backoff = initialRetryDelay
			}
		} else {
			failed := s.connStatus(busmsg.ConnectionStateReconnecting, err)
			s.publishStatus(failed)
			s.logger.Error("transport connect failed", "error", err)
			if failed.OfferRetry {
				state.carried = failed
				if s.retryWasAsked() {
					state.backoff = initialRetryDelay

					return s.endStopped(round)
				}
			}
			if backoff, ok := s.waitForRetry(round, state.backoff); ok {
				state.backoff = backoff
			}
		}

		return s.endStopped(round)
	}

	state.backoff = initialRetryDelay
	// There is nothing to retry anymore, although the node isn't heard yet.
	if state.carried.OfferRetry {
		state.carried = busmsg.ConnectionStatus{}
		s.publishConnStatus(busmsg.ConnectionStateConnecting, nil)
	}

	return s.runLink(ctx, round, state)
}

// dial connects the transport. Disconnect is told about at once, although the
// attempt may take a while to end, as not every transport can be interrupted.
// told reports whether that has happened.
func (s *Service) dial(ctx, round context.Context, connecting busmsg.ConnectionStatus) (told bool, err error) {
	defer s.setConnecting(false)
	s.setDialing(ctx, true)
	if prepare := s.takePrepare(round); prepare != nil {
		prepare()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		err = s.transport.Connect(round)
	}()
	select {
	case <-done:
	case <-round.Done():
	}
	if stoppedByUser(round) {
		// The transport can't be asked for its target while it is connecting.
		s.publishOffline(connecting)
		told = true
		s.await(done)
	}
	<-done

	return told, err
}

// await waits for the end of a round. It can take seconds, so the status follows
// what the user asks for meanwhile.
func (s *Service) await(done <-chan struct{}) {
	for {
		s.followUser()
		select {
		case <-done:
			return
		case <-s.wake:
		}
	}
}

// finish is await for a function which may block.
func (s *Service) finish(end func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		end()
	}()
	s.await(done)
}

// followUser publishes what Disconnect and Connect have changed while the
// connection which they are about is still being ended.
func (s *Service) followUser() {
	switch {
	case s.stopped.Load():
		s.publishOffline(s.published)
	case s.published.Paused == busmsg.ConnectionPauseManual:
		status := s.published
		status.State, status.Paused, status.Timestamp = busmsg.ConnectionStateConnecting, "", time.Now()
		s.publishStatus(status)
		s.announced = true
	}
}

// runLink serves an established transport connection.
func (s *Service) runLink(ctx, round context.Context, state *retryState) bool {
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
	linkCtx, cancelLink := context.WithCancel(round)
	defer cancelLink()
	s.startLink(ctx, round)
	// Closing is what interrupts a transport which ignores its context.
	closed := make(chan struct{})
	closeTransport := func() {
		defer close(closed)
		_ = s.transport.Close()
	}
	stopClose := context.AfterFunc(round, closeTransport)
	s.requestConfig(linkCtx)

	var tasks sync.WaitGroup
	tasks.Go(func() { s.runKeepAlive(linkCtx) })
	tasks.Go(func() { s.runRefresh(linkCtx) })
	err := s.runReader(linkCtx)
	cancelLink()
	// Before the transport is closed and before any wait, so that whoever comes
	// next finds the node and the channels unknown.
	s.node.drop()
	s.proxyGate.shut(0)
	s.newEpoch()
	s.nodeNumbers.forget()
	if stopClose() {
		go closeTransport()
	}
	// A lost connection is closed before it is reported, but Disconnect is
	// reported at once: closing Bluetooth takes seconds, and a write may hang.
	select {
	case <-closed:
	case <-round.Done():
	}
	if stoppedByUser(round) {
		s.publishOffline(s.published)
	}
	// Until the transport is closed, the link takes nothing more.
	s.finish(func() { <-closed })
	// At shutdown there is no next connection, and what is just being sent may
	// still get out.
	if ctx.Err() == nil {
		s.endLink()
	}
	stopped := stoppedByUser(round)
	state.carried = busmsg.ConnectionStatus{}
	if !stopped {
		dropped := s.connStatus(busmsg.ConnectionStateReconnecting, err)
		if errors.Is(err, errNodeNotResponding) {
			state.carried = dropped
		}
		s.publishStatus(dropped)
	}
	// After the status, so that the UI doesn't take the download which now
	// has to be made for one which is under way.
	s.announceDownload()
	// So that nothing of this connection is left when the next one is made. Only
	// after the status, as a write may never return.
	s.finish(func() {
		s.awaitWrite(ctx)
		s.node.forget(ctx)
		tasks.Wait()
	})
	if stopped {
		return true
	}

	if backoff, ok := s.waitForRetry(round, state.backoff); ok {
		state.backoff = backoff
	}

	return s.endStopped(round)
}

// endStopped publishes the status of a round which Disconnect has ended while it
// was waiting. After followUser has announced the next attempt, the disconnect
// has been told about already.
func (s *Service) endStopped(round context.Context) bool {
	if !stoppedByUser(round) {
		return false
	}
	if !s.announced {
		s.publishOffline(s.connStatus(busmsg.ConnectionStateDisconnected, nil))
	}

	return true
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
		// A frame which arrives while the connection is being ended is dropped, or
		// it could report a connection which is gone.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		idle := errors.Is(err, transport.ErrIdle)
		if idle {
			idleReads++
			if idleReads >= dropAfterIdleReads {
				err = errNodeNotResponding
			}
		}
		if err != nil && !errors.Is(err, transport.ErrIdle) {
			s.logger.Warn("connection dropped", "error", err, "silence", time.Since(lastFrame), "frames", frames)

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
	// Before the completion below, which ends the download.
	if decoded.DownloadFrame && s.download.progressed(decoded.DownloadStart != nil) {
		s.activity.Signal(busmsg.ActivityNodeDownload)
	}
	if decoded.NodeData {
		s.activity.Signal(busmsg.ActivityNodeData)
	}
	// identifyNode notes a new number before the node is identified by it, so
	// that a request which still has the old one is never refused in between.
	if decoded.MyInfo != nil {
		decoded.LocalNode = s.identifyNode(*decoded.MyInfo)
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
	if setup := decoded.MQTTProxySetup; setup != nil {
		// Exact, as only this goroutine replaces the link.
		setup.Link = LinkID(s.linkNow().number)
	}
	if waypoint := decoded.Waypoint; waypoint != nil {
		if !domain.IsDMKey(waypoint.ChatKey) {
			s.retrySync(ctx)
		}
		waypoint.ChatRevision = s.channels.revision.Load()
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
	// After the node's data, which can put a new node on the map.
	if decoded.Heard != nil {
		s.bus.Publish(bus.TopicPacketHeard, *decoded.Heard)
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
	if decoded.Waypoint != nil {
		s.bus.Publish(bus.TopicWaypoint, *decoded.Waypoint)
	}
	if decoded.NodeLinks != nil {
		s.bus.Publish(bus.TopicNodeLinks, *decoded.NodeLinks)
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
			err = s.writeFrame(writeCtx, s.ticket(), payload, housekeepingFrame)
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
	// Before the node and the channels, which are unknown for want of a
	// connection. A message of a lost one is left to their checks.
	if req.link.refused || req.link.stops != s.stops.Load() || s.linkNow().dialing {
		return SendResult{Err: ErrNotConnected}
	}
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
		if err := s.checkChannel(req.chatRevision); err != nil {
			return SendResult{Err: err}
		}
		revision = req.chatRevision
	}
	if req.localNodeID != "" {
		lockCtx, cancel := context.WithTimeout(ctx, sendTimeout)
		locked := s.node.lock.lock(lockCtx)
		cancel()
		if !locked {
			return SendResult{Err: cmp.Or(ctx.Err(), ErrNodeUnknown)}
		}
		// Held until the message is written.
		defer s.node.lock.unlock()
		if err := s.node.check(req.localNodeID); err != nil {
			return SendResult{Err: err}
		}
	}
	encoded, err := req.payload.encode()
	if err != nil {
		return SendResult{Err: fmt.Errorf("encode outgoing message: %w", err)}
	}
	// Before the write, as the node can answer before the write returns.
	if encoded.WantAck {
		s.markAckTracked(encoded.DeviceMessageID, encoded.TargetNodeNum)
	}
	writeCtx, cancel := context.WithTimeout(ctx, sendTimeout)
	err = s.writeFrame(writeCtx, req.link, encoded.Payload, dataFrame)
	cancel()
	if err != nil {
		s.clearAckTracked(encoded.DeviceMessageID)

		return SendResult{Err: fmt.Errorf("send outgoing frame: %w", err)}
	}

	return req.payload.publish(encoded, revision)
}

// textPayload is a text message or a reaction.
func (s *Service) textPayload(chatKey, text string, opts TextSendOptions) outboxPayload {
	return outboxPayload{
		encode: func() (EncodedText, error) {
			return s.codec.EncodeText(chatKey, text, opts)
		},
		publish: func(encoded EncodedText, revision uint64) SendResult {
			now := time.Now()
			replaces := strings.TrimSpace(opts.ReplacesDeviceMessageID)
			// Nothing more is expected of the attempt which this one takes over from.
			s.clearAckTracked(replaces)
			msg := domain.ChatMessage{
				DeviceMessageID:        encoded.DeviceMessageID,
				ReplyToDeviceMessageID: strings.TrimSpace(opts.ReplyToDeviceMessageID),
				Emoji:                  opts.Emoji,
				ChatKey:                chatKey,
				ChatRevision:           revision,
				Direction:              domain.MessageDirectionOut,
				Body:                   text,
				Status:                 domain.MessageStatusPending,
				At:                     now,
				MetaJSON:               outgoingMessageMetaJSON(s.LocalNodeID()),

				ReplacesDeviceMessageID: replaces,
			}

			s.publishFrameOut(encoded.Payload)
			s.bus.Publish(bus.TopicTextMessage, msg)

			return SendResult{Message: msg}
		},
	}
}

// waypointPayload is a new, changed or deleted waypoint.
func (s *Service) waypointPayload(waypoint domain.WaypointPacket, opts WaypointSendOptions) outboxPayload {
	var payload []byte

	return outboxPayload{
		encode: func() (EncodedText, error) {
			encoded, err := s.codec.EncodeWaypoint(waypoint.ChatKey, waypoint)
			payload = encoded.WaypointPayload

			return encoded.EncodedText, err
		},
		publish: func(encoded EncodedText, revision uint64) SendResult {
			sent := waypoint
			sent.Payload = payload
			sent.ChatRevision = revision
			sent.DeviceMessageID = encoded.DeviceMessageID
			sent.WantAck = encoded.WantAck
			sent.At = time.Now()
			sent.ReceivedAt = sent.At
			sent.MetaJSON = outgoingMessageMetaJSON(s.LocalNodeID())
			sent.Own, sent.Edit = true, opts.Edit

			s.publishFrameOut(encoded.Payload)
			s.bus.Publish(bus.TopicWaypoint, sent)

			return SendResult{Waypoint: sent}
		},
	}
}

func (s *Service) publishFrameOut(payload []byte) {
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(payload)), Len: len(payload)})
}

// requestConfig asks the node for its data and logs a failure.
func (s *Service) requestConfig(ctx context.Context) {
	// A failure which only tells that the connection is being ended is no news.
	if err := s.sendWantConfig(ctx); err != nil && ctx.Err() == nil {
		s.logger.Warn("want_config send failed", "error", err)
	}
}

// sendWantConfig is the only place which chooses between a full download and the
// config alone.
func (s *Service) sendWantConfig(ctx context.Context) error {
	ticket := s.ticket()
	if !s.requestLock.lock(ctx) {
		return ctx.Err()
	}
	defer s.requestLock.unlock()
	// Before the state of the download changes for a connection which is gone.
	if !s.liveLink(ticket) {
		return ErrNotConnected
	}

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
	if err := s.writeFrame(writeCtx, ticket, payload, housekeepingFrame); err != nil {
		return err
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(payload)), Len: len(payload)})

	return nil
}

// SendAdmin writes an admin message. Like the other requests below, it goes out
// only through the node with localNodeID, unless that is empty.
func (s *Service) SendAdmin(
	to uint32,
	channel uint32,
	wantResponse bool,
	payload *generated.AdminMessage,
	localNodeID string,
) (string, error) {
	if payload == nil {
		return "", fmt.Errorf("admin payload is required")
	}
	ticket := s.ticket()
	// The ticket ties the write to one connection, so the node can't be another
	// one by then. This comes before the channels are made unknown.
	if err := s.checkRequestNode(localNodeID); err != nil {
		return "", fmt.Errorf("send admin frame: %w", err)
	}
	encoded, err := s.codec.EncodeAdmin(to, channel, wantResponse, payload)
	if err != nil {
		return "", fmt.Errorf("encode admin payload: %w", err)
	}
	timeoutCtx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	// The waits for the locks end with the connection too.
	writeCtx, release := s.boundToLink(timeoutCtx)
	defer release()
	if payload.GetSetChannel() != nil {
		// No want_config may be written between here and set_channel, or its
		// answer would pass for a list from after the change.
		if !s.requestLock.lock(writeCtx) {
			return "", fmt.Errorf("send admin frame: %w", s.linkError(ticket, writeCtx.Err()))
		}
		defer s.requestLock.unlock()
		if err := s.invalidateChannels(writeCtx, ticket, encoded.DeviceMessageID); err != nil {
			return "", fmt.Errorf("send admin frame: %w", err)
		}
	}
	if err := s.writeFrame(writeCtx, ticket, encoded.Payload, dataFrame); err != nil {
		return "", fmt.Errorf("send admin frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

// invalidateChannels makes the slots unknown because they are about to change.
// It waits for a channel message which is going out, to keep it before the change.
func (s *Service) invalidateChannels(ctx context.Context, ticket linkTicket, writeID string) error {
	if !s.channels.lock.lock(ctx) {
		return fmt.Errorf("wait for the channel list: %w", s.linkError(ticket, ctx.Err()))
	}
	// Deferred first, to announce after the lock is free.
	defer s.announceDownload()
	defer s.channels.lock.unlock()
	// The channels of another connection are none of this write's business.
	if !s.liveLink(ticket) {
		return ErrNotConnected
	}
	s.newEpoch()
	// Should nobody ask for the new list, the request is repeated.
	s.download.requireFull()
	s.channels.rememberWrite(channelWrite{id: writeID, requests: s.download.requestCount()})

	return nil
}

func (s *Service) SendTraceroute(to uint32, channel uint32, localNodeID string) (string, error) {
	ticket := s.ticket()
	if err := s.checkRequestNode(localNodeID); err != nil {
		return "", fmt.Errorf("send traceroute frame: %w", err)
	}
	encoded, err := s.codec.EncodeTraceroute(to, channel)
	if err != nil {
		return "", fmt.Errorf("encode traceroute packet: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err = s.writeFrame(writeCtx, ticket, encoded.Payload, dataFrame)
	cancel()
	if err != nil {
		return "", fmt.Errorf("send traceroute frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

func (s *Service) SendNodeInfoRequest(to uint32, channel uint32, requester *generated.User, localNodeID string) (string, error) {
	ticket := s.ticket()
	if err := s.checkRequestNode(localNodeID); err != nil {
		return "", fmt.Errorf("send node info request frame: %w", err)
	}
	encoded, err := s.codec.EncodeNodeInfoRequest(to, channel, requester)
	if err != nil {
		return "", fmt.Errorf("encode node info request: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err = s.writeFrame(writeCtx, ticket, encoded.Payload, dataFrame)
	cancel()
	if err != nil {
		return "", fmt.Errorf("send node info request frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

func (s *Service) SendTelemetryRequest(to uint32, channel uint32, kind TelemetryRequestKind, localNodeID string) (string, error) {
	ticket := s.ticket()
	if err := s.checkRequestNode(localNodeID); err != nil {
		return "", fmt.Errorf("send telemetry request frame: %w", err)
	}
	encoded, err := s.codec.EncodeTelemetryRequest(to, channel, kind)
	if err != nil {
		return "", fmt.Errorf("encode telemetry request: %w", err)
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	err = s.writeFrame(writeCtx, ticket, encoded.Payload, dataFrame)
	cancel()
	if err != nil {
		return "", fmt.Errorf("send telemetry request frame: %w", err)
	}
	s.bus.Publish(bus.TopicRawFrameOut, busmsg.RawFrame{Hex: strings.ToUpper(hex.EncodeToString(encoded.Payload)), Len: len(encoded.Payload)})

	return encoded.DeviceMessageID, nil
}

func (s *Service) publishConnStatus(state busmsg.ConnectionState, err error) {
	s.publishStatus(s.connStatus(state, err))
}

// publishStatus is only for the connection loop.
func (s *Service) publishStatus(status busmsg.ConnectionStatus) {
	s.published, s.announced = status, false
	s.bus.Publish(bus.TopicConnStatus, status)
}

// publishOffline publishes that the user has ended the connection, unless the
// last status tells exactly that. Transport and target are taken from from.
func (s *Service) publishOffline(from busmsg.ConnectionStatus) {
	status := from
	status.State, status.Paused = busmsg.ConnectionStateDisconnected, busmsg.ConnectionPauseManual
	status.Err, status.OfferRetry, status.Timestamp = "", false, time.Now()
	if sameStatus(s.published, status) {
		return
	}
	if stops := s.stops.Load(); stops != s.loggedStops {
		s.loggedStops = stops
		s.logger.Info("disconnected at the user's request", "transport", status.TransportName, "target", status.Target)
	}
	s.publishStatus(status)
}

// sameStatus tells whether two statuses differ in more than their time.
func sameStatus(a, b busmsg.ConnectionStatus) bool {
	a.Timestamp, b.Timestamp = time.Time{}, time.Time{}

	return a == b
}

func (s *Service) publishPaused(err error) {
	status := s.connStatus(busmsg.ConnectionStateDisconnected, err)
	status.Paused = busmsg.ConnectionPauseFailed
	switch {
	case errors.Is(err, transport.ErrPairingCanceled):
		status.Paused = busmsg.ConnectionPauseCanceled
	case errors.Is(err, transport.ErrNotConfigured):
		status.Paused = busmsg.ConnectionPauseNotConfigured
	}
	s.publishStatus(status)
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
