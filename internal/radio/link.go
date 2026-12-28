package radio

import (
	"context"
	"errors"
	"fmt"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// ErrNotConnected refuses a frame whose connection is gone or which there is no
// connection for, so that nothing gets from one connection to the next.
//
//nolint:staticcheck // ST1005: the user reads it in the send status.
var ErrNotConnected = errors.New("The node is not connected, send again once it is")

// ErrWriteInterrupted tells of a write which the end of the connection has cut
// off. The frame may have reached the node.
//
//nolint:staticcheck // ST1005: the user reads it in the send status.
var ErrWriteInterrupted = errors.New("The connection ended while it was being sent")

// ErrWriteFailed tells of a write which the transport has failed while the
// connection seemed to be there. The frame may have reached the node.
var ErrWriteFailed = errors.New("writing to the node failed")

// failedWrite marks an error as ErrWriteFailed without changing its text or what
// it unwraps to, which is what the chats show.
type failedWrite struct{ err error }

func (e failedWrite) Error() string { return e.err.Error() }

func (e failedWrite) Unwrap() error { return e.err }

func (e failedWrite) Is(target error) bool { return target == ErrWriteFailed }

// errManualStop is the cause of a round which the user has ended.
var errManualStop = errors.New("disconnected by the user")

// frameKind tells what a frame written to the node is for.
type frameKind uint8

const (
	dataFrame frameKind = iota
	// housekeepingFrame keeps the connection going: heartbeats and want_config.
	housekeepingFrame
)

// LinkID names a connection, so that something which has come from it can later
// be sent to it only. The zero value is no connection.
type LinkID uint64

// linkTicket ties a frame to the connection which was there when the caller was
// asked to send it, or to the time between two connections.
type linkTicket struct {
	// number is the one of linkState, and stops the count of Disconnect calls.
	number  uint64
	stops   uint64
	refused bool
}

// linkState is what writeFrame knows of the connection. A service which runs no
// connections has none, and everything may be written then. It is replaced as a
// whole, and only by the connection loop.
type linkState struct {
	// number counts the starts and ends of connections.
	number uint64
	// dialing refuses writes: some transports hold them back until they are
	// connected, and would then send them on the new connection.
	dialing bool
	// writes ends with the connection, and is nil between two of them. It outlives
	// the service's context: nothing follows a shutdown.
	writes context.Context
	end    context.CancelFunc
}

// linkNow returns the current state, which is empty for a service without
// connections.
func (s *Service) linkNow() linkState {
	if state := s.link.Load(); state != nil {
		return *state
	}

	return linkState{}
}

// ticket binds a frame to the current connection.
func (s *Service) ticket() linkTicket {
	// The count first: Disconnect tells that it has stopped before it counts.
	stops := s.stops.Load()

	return linkTicket{number: s.linkNow().number, stops: stops, refused: s.stopped.Load()}
}

// ticketFor binds a frame to the given connection, which may be gone by now.
func (s *Service) ticketFor(link LinkID) linkTicket {
	ticket := s.ticket()
	ticket.number = uint64(link)
	ticket.refused = ticket.refused || link == 0

	return ticket
}

// liveLink reports whether the ticket is still good.
func (s *Service) liveLink(ticket linkTicket) bool {
	if ticket.refused || s.stopped.Load() || ticket.stops != s.stops.Load() {
		return false
	}
	state := s.linkNow()

	return ticket.number == state.number && !state.dialing && (state.writes == nil || state.writes.Err() == nil)
}

// boundToLink returns a context which also ends with the current connection.
func (s *Service) boundToLink(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	state := s.link.Load()
	if state == nil || state.writes == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(state.writes, cancel)

	return ctx, func() {
		stop()
		cancel()
	}
}

// linkError adds ErrNotConnected to an error which came before the write and
// which the end of the connection may have caused.
func (s *Service) linkError(ticket linkTicket, err error) error {
	if s.liveLink(ticket) {
		return err
	}

	return fmt.Errorf("%w: %w", ErrNotConnected, err)
}

// writeFrame is the only way to the node. The check and the write happen under
// the gate, which every new connection takes too. So a frame can't be written to
// another connection than its ticket is for. The gate is the innermost lock.
func (s *Service) writeFrame(ctx context.Context, ticket linkTicket, payload []byte, kind frameKind) error {
	ctx, release := s.boundToLink(ctx)
	defer release()
	var sent bool
	// Deferred before the gate is taken, to run once it is free.
	defer func() {
		if sent && kind == dataFrame {
			s.activity.Signal(busmsg.ActivityNodeData)
		}
	}()
	if !s.writeGate.lock(ctx) {
		return s.linkError(ticket, ctx.Err())
	}
	defer s.writeGate.unlock()
	if !s.liveLink(ticket) {
		return ErrNotConnected
	}
	if err := s.transport.WriteFrame(ctx, payload); err != nil {
		s.logger.Debug("write to the node failed", "housekeeping", kind == housekeepingFrame, "error", err)

		if !s.liveLink(ticket) {
			return fmt.Errorf("%w: %w", ErrWriteInterrupted, err)
		}

		return failedWrite{err: err}
	}
	sent = true

	return nil
}

// awaitWrite returns once no write is running.
func (s *Service) awaitWrite(ctx context.Context) {
	if s.writeGate.lock(ctx) {
		s.writeGate.unlock()
	}
}

// replaceLink changes the state after a running write has returned. ctx is the
// service's: a write which never returns must not hold the loop for longer.
func (s *Service) replaceLink(ctx context.Context, change func(state *linkState)) {
	select {
	case s.writeGate <- struct{}{}:
	default:
		if !s.writeGate.lock(ctx) {
			return
		}
	}
	defer s.writeGate.unlock()
	state := s.linkNow()
	change(&state)
	s.link.Store(&state)
}

// setDialing refuses writes for the time of an attempt, or allows them again
// after one which has made no connection.
func (s *Service) setDialing(ctx context.Context, dialing bool) {
	s.replaceLink(ctx, func(state *linkState) { state.dialing = dialing })
}

// startLink lets frames be written to the connection which the round has made.
func (s *Service) startLink(ctx, round context.Context) {
	writes, end := context.WithCancel(context.Background())
	s.replaceLink(ctx, func(state *linkState) {
		*state = linkState{number: state.number + 1, writes: writes, end: end}
	})

	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	s.linked = true
	if stoppedByUser(round) {
		// Disconnect may have come before there was a link for it to end. A
		// Connect which followed it still waits for its own attempt.
		end()

		return
	}
	// A Connect which came since the attempt has what it wants.
	s.prepare = nil
}

// endLink ends the connection for writes. It doesn't wait for the gate, which a
// write may hold for ever: nothing gets to the next connection before the gate
// is free, as setDialing and startLink take it.
func (s *Service) endLink() {
	state := s.linkNow()
	if state.end != nil {
		state.end()
	}
	s.link.Store(&linkState{number: state.number + 1})

	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	s.linked = false
}

// Disconnect ends the connection and keeps the service offline until Connect.
// It doesn't wait for either: the connection status tells when it is done.
func (s *Service) Disconnect() {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	if s.stopped.Load() {
		return
	}
	// In this order, for ticket.
	s.stopped.Store(true)
	s.stops.Add(1)
	// At once, so that a Connect which follows can't let anything more get to
	// the connection which is being ended.
	if state := s.link.Load(); state != nil && state.end != nil {
		state.end()
	}
	if s.cancelRound != nil {
		s.cancelRound(errManualStop)
		s.cancelRound = nil
	}
	s.wakeLoop()
}

// wakeLoop tells a loop which is ending a round that the user wants something else.
func (s *Service) wakeLoop() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Connect connects at the user's request without waiting: after Disconnect, or
// instead of waiting for the next attempt or for the user. It does nothing while
// connected. During an attempt it starts no other one, see RetryNow.
//
// prepare, if not nil, is called right before the attempt which this call asks
// for, on the goroutine which makes it. During an attempt it is called at once, as
// that attempt can still make use of it. It must not block or call the service.
func (s *Service) Connect(prepare func()) {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	switch {
	case s.stopped.Load():
		s.stopped.Store(false)
		s.wakeLoop()
	case s.connecting:
		// An attempt which Disconnect has ended is followed by the one which an
		// earlier Connect has asked for.
		if s.cancelRound == nil {
			return
		}
		if prepare != nil {
			prepare()
		}
		s.retryAsked = true

		return
	case s.linked:
		return
	}
	s.prepare = prepare
	select {
	case s.retryNow <- struct{}{}:
	default:
	}
}

// RetryNow makes the service reconnect without waiting for the next attempt, for
// example because the connection settings have changed. After Disconnect it only
// makes the service publish its status again, if transport or target have changed.
//
// During an attempt it starts no other one. Otherwise there would be another one
// right after this one, even if the user has just canceled it. Only an attempt
// which fails with an offer to retry, or because a pairing is needed, is followed
// at once: the request may have come too late for it.
func (s *Service) RetryNow() {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	if s.connecting && !s.stopped.Load() {
		s.retryAsked = true

		return
	}
	select {
	case s.retryNow <- struct{}{}:
	default:
	}
}

// beginRound starts a round of the connection loop: one attempt, the connection
// which it makes and the wait which follows. It reports false after Disconnect.
func (s *Service) beginRound(ctx context.Context) (context.Context, context.CancelCauseFunc, bool) {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	if s.stopped.Load() {
		return nil, nil, false
	}
	round, cancel := context.WithCancelCause(ctx)
	s.cancelRound = cancel
	s.connecting, s.retryAsked = true, false
	// This attempt is what an earlier RetryNow has asked for.
	select {
	case <-s.retryNow:
	default:
	}

	return round, cancel, true
}

// takePrepare returns what Connect wants done before the attempt of this round.
// A round which was stopped leaves it for the next one.
func (s *Service) takePrepare(round context.Context) func() {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	if round.Err() != nil {
		return nil
	}
	prepare := s.prepare
	s.prepare = nil

	return prepare
}

func (s *Service) setConnecting(connecting bool) {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()
	s.connecting = connecting
}

func (s *Service) retryWasAsked() bool {
	s.connectingMu.Lock()
	defer s.connectingMu.Unlock()

	return s.retryAsked
}

// stoppedByUser tells whether Disconnect has ended the round.
func stoppedByUser(round context.Context) bool {
	return errors.Is(context.Cause(round), errManualStop)
}
