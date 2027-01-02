package radio

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/transport"
)

func TestNormalizeMessageStatus_BroadcastAckBecomesSent(t *testing.T) {
	svc := &Service{ackTrack: make(map[string]ackTrackState)}
	svc.markAckTracked("101", broadcastNodeNum)

	got := svc.normalizeMessageStatus(domain.MessageStatusUpdate{
		DeviceMessageID: "101",
		Status:          domain.MessageStatusAcked,
		FromNodeNum:     0x0000beef,
	})

	if got.Status != domain.MessageStatusSent {
		t.Fatalf("expected sent status, got %v", got.Status)
	}
	if _, ok := svc.ackTrackStateFor("101"); !ok {
		t.Fatalf("expected broadcast message tracking to remain")
	}
}

// With MQTT in between, firmware keeps repeating a broadcast and confirms every
// echo from the broker.
func TestNormalizeMessageStatus_RepeatedBroadcastAckStaysSent(t *testing.T) {
	svc := &Service{ackTrack: map[string]ackTrackState{"123": {targetNodeNum: broadcastNodeNum}}}

	for i := range 3 {
		got := svc.normalizeMessageStatus(domain.MessageStatusUpdate{
			DeviceMessageID: "123",
			Status:          domain.MessageStatusAcked,
			FromNodeNum:     1,
		})
		if got.Status != domain.MessageStatusSent {
			t.Fatalf("confirmation %d: expected sent, got %v", i+1, got.Status)
		}
	}
}

// Firmware doesn't stop repeating a broadcast when an echo from the broker has
// confirmed it, and reports a failure in the end.
func TestNormalizeMessageStatus_FailureAfterBroadcastAckStaysSent(t *testing.T) {
	svc := &Service{ackTrack: make(map[string]ackTrackState)}
	svc.markAckTracked("123", broadcastNodeNum)
	failed := domain.MessageStatusUpdate{
		DeviceMessageID: "123",
		Status:          domain.MessageStatusFailed,
		Reason:          "MAX_RETRANSMIT",
		FromNodeNum:     1,
	}

	svc.normalizeMessageStatus(domain.MessageStatusUpdate{
		DeviceMessageID: "123",
		Status:          domain.MessageStatusAcked,
		FromNodeNum:     1,
	})
	if got := svc.normalizeMessageStatus(failed); got.Status != domain.MessageStatusSent || got.Reason != "" {
		t.Fatalf("expected sent without a reason, got %v %q", got.Status, got.Reason)
	}
	lateEcho := svc.normalizeMessageStatus(domain.MessageStatusUpdate{
		DeviceMessageID: "123",
		Status:          domain.MessageStatusAcked,
		FromNodeNum:     1,
	})
	if lateEcho.Status != domain.MessageStatusSent {
		t.Fatalf("a last echo after the failure: expected sent, got %v", lateEcho.Status)
	}

	svc.markAckTracked("124", broadcastNodeNum)
	failed.DeviceMessageID = "124"
	if got := svc.normalizeMessageStatus(failed); got.Status != domain.MessageStatusFailed || got.Reason != "MAX_RETRANSMIT" {
		t.Fatalf("without a confirmation: expected failed, got %v %q", got.Status, got.Reason)
	}
}

func TestNormalizeMessageStatus_DMRelayAckBecomesSentAndKeepsTracking(t *testing.T) {
	svc := &Service{ackTrack: make(map[string]ackTrackState)}
	svc.markAckTracked("202", 0x0000cafe)

	got := svc.normalizeMessageStatus(domain.MessageStatusUpdate{
		DeviceMessageID: "202",
		Status:          domain.MessageStatusAcked,
		FromNodeNum:     0x0000beef,
	})

	if got.Status != domain.MessageStatusSent {
		t.Fatalf("expected sent status, got %v", got.Status)
	}
	if _, ok := svc.ackTrackStateFor("202"); !ok {
		t.Fatalf("expected dm tracking to remain until destination ack")
	}
}

func TestNormalizeMessageStatus_DMDestinationAckStaysAckedAndClearsTracking(t *testing.T) {
	svc := &Service{ackTrack: make(map[string]ackTrackState)}
	svc.markAckTracked("303", 0x0000cafe)

	got := svc.normalizeMessageStatus(domain.MessageStatusUpdate{
		DeviceMessageID: "303",
		Status:          domain.MessageStatusAcked,
		FromNodeNum:     0x0000cafe,
	})

	if got.Status != domain.MessageStatusAcked {
		t.Fatalf("expected acked status, got %v", got.Status)
	}
	if _, ok := svc.ackTrackStateFor("303"); ok {
		t.Fatalf("expected dm tracking to be cleared on destination ack")
	}
}

// The echo of a message which waited for the broker comes after the node has
// given up. Nobody but the broker has the message then.
func TestNormalizeMessageStatus_EchoAfterFailureIsNoDelivery(t *testing.T) {
	const local, target = 0x0000beef, 0x0000cafe
	for name, to := range map[string]uint32{"broadcast": broadcastNodeNum, "direct": target} {
		t.Run(name, func(t *testing.T) {
			svc := &Service{ackTrack: make(map[string]ackTrackState)}
			svc.markAckTracked("404", to)
			update := func(status domain.MessageStatus, from uint32, reason string) domain.MessageStatusUpdate {
				return svc.normalizeMessageStatus(domain.MessageStatusUpdate{
					DeviceMessageID: "404", Status: status, FromNodeNum: from, Reason: reason,
				})
			}

			if got := update(domain.MessageStatusFailed, local, "MAX_RETRANSMIT"); got.Status != domain.MessageStatusFailed || got.Reason != "MAX_RETRANSMIT" {
				t.Fatalf("expected failed, got %v %q", got.Status, got.Reason)
			}
			if got := update(domain.MessageStatusAcked, local, ""); got.Status != domain.MessageStatusSent {
				t.Fatalf("echo: expected sent, got %v", got.Status)
			}
			if to != target {
				return
			}
			if got := update(domain.MessageStatusAcked, target, ""); got.Status != domain.MessageStatusAcked {
				t.Fatalf("answer of the target: expected acked, got %v", got.Status)
			}
		})
	}
}

func TestWaitForRetryBacksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := NewService(nil, nil, nil, nil)
		delay := initialRetryDelay
		var waits []time.Duration
		for range 6 {
			started := time.Now()
			next, ok := svc.waitForRetry(t.Context(), delay)
			if !ok {
				t.Fatal("wait was interrupted")
			}
			waits = append(waits, time.Since(started))
			delay = next
		}
		want := []time.Duration{1, 2, 4, 8, 16, 16}
		for i := range want {
			if waits[i] != want[i]*time.Second {
				t.Fatalf("wait %d took %s, want %s", i, waits[i], want[i]*time.Second)
			}
		}
	})
}

func TestRetryNowSkipsTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := NewService(nil, nil, nil, nil)
		svc.RetryNow()
		svc.RetryNow()

		started := time.Now()
		next, ok := svc.waitForRetry(t.Context(), maxRetryDelay)
		if !ok || next != initialRetryDelay || time.Since(started) != 0 {
			t.Fatalf("got delay %s, ok %t after %s", next, ok, time.Since(started))
		}
		// Two requests are still one retry.
		_, _ = svc.waitForRetry(t.Context(), maxRetryDelay)
		if time.Since(started) != maxRetryDelay {
			t.Fatalf("second wait ended after %s", time.Since(started))
		}
	})
}

// scriptedTransport returns the given errors from Connect, one per call, and then
// blocks until ctx ends.
type scriptedTransport struct {
	transport.Transport
	results []error
	calls   atomic.Int64
}

func (s *scriptedTransport) Name() string { return "scripted" }

func (s *scriptedTransport) Connect(ctx context.Context) error {
	call := int(s.calls.Add(1))
	if call > len(s.results) {
		<-ctx.Done()

		return ctx.Err()
	}

	return s.results[call-1]
}

func TestServicePausesUntilTheUserActs(t *testing.T) {
	tests := []struct {
		err  error
		want busmsg.ConnectionPause
	}{
		{err: transport.ErrPairingNeeded, want: busmsg.ConnectionPauseFailed},
		{err: transport.ErrPairingCanceled, want: busmsg.ConnectionPauseCanceled},
	}
	for _, tc := range tests {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			messageBus := bus.New(slog.New(slog.DiscardHandler))
			defer messageBus.Close()
			statuses := messageBus.Subscribe(bus.TopicConnStatus)
			tr := &scriptedTransport{results: []error{
				errors.New("out of range"),
				&transport.UserActionError{Err: tc.err},
			}}
			svc := NewService(slog.New(slog.DiscardHandler), messageBus, tr, nil)
			go svc.runTransport(ctx)

			time.Sleep(time.Hour)
			if calls := tr.calls.Load(); calls != 2 {
				t.Fatalf("connected %d times, want one retry and then a pause", calls)
			}
			var last busmsg.ConnectionStatus
			for len(statuses) > 0 {
				last, _ = (<-statuses).(busmsg.ConnectionStatus)
			}
			if last.Paused != tc.want || last.State != busmsg.ConnectionStateDisconnected || last.Err != tc.err.Error() {
				t.Fatalf("unexpected status: %+v", last)
			}

			svc.RetryNow()
			synctest.Wait()
			if calls := tr.calls.Load(); calls != 3 {
				t.Fatalf("connected %d times after the user's request, want 3", calls)
			}
			cancel()
			synctest.Wait()
		})
	}
}

func TestServiceWaitsForAnAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		defer messageBus.Close()
		statuses := messageBus.Subscribe(bus.TopicConnStatus)
		unconfigured := &transport.UserActionError{Err: transport.ErrNotConfigured}
		tr := &scriptedTransport{results: []error{unconfigured}}
		svc := NewService(slog.New(slog.DiscardHandler), messageBus, tr, nil)
		go svc.runTransport(ctx)

		time.Sleep(time.Hour)
		if calls := tr.calls.Load(); calls != 1 {
			t.Fatalf("connected %d times, want one attempt", calls)
		}
		var last busmsg.ConnectionStatus
		for len(statuses) > 0 {
			last, _ = (<-statuses).(busmsg.ConnectionStatus)
		}
		if last.Paused != busmsg.ConnectionPauseNotConfigured || last.State != busmsg.ConnectionStateDisconnected {
			t.Fatalf("unexpected status: %+v", last)
		}

		svc.RetryNow()
		synctest.Wait()
		if calls := tr.calls.Load(); calls != 2 {
			t.Fatalf("connected %d times after an address was saved, want 2", calls)
		}
		cancel()
		synctest.Wait()
	})
}

// savedMeanwhileTransport has no address on the first attempt, during which one
// is saved.
type savedMeanwhileTransport struct {
	transport.Transport
	svc   *Service
	calls atomic.Int64
}

func (s *savedMeanwhileTransport) Name() string { return "ip" }

func (s *savedMeanwhileTransport) Connect(ctx context.Context) error {
	if s.calls.Add(1) > 1 {
		<-ctx.Done()

		return ctx.Err()
	}
	s.svc.RetryNow()

	return &transport.UserActionError{Err: transport.ErrNotConfigured}
}

func TestServiceConnectsAfterAnAddressSavedDuringTheAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		defer messageBus.Close()
		tr := &savedMeanwhileTransport{}
		tr.svc = NewService(slog.New(slog.DiscardHandler), messageBus, tr, nil)
		go tr.svc.runTransport(ctx)

		synctest.Wait()
		if calls := tr.calls.Load(); calls != 2 {
			t.Fatalf("connected %d times, want 2", calls)
		}
		cancel()
		synctest.Wait()
	})
}

func TestServiceConnectsAtOnceAfterTransportIsReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		defer messageBus.Close()
		tr := &scriptedTransport{results: []error{transport.ErrReplaced}}
		go NewService(slog.New(slog.DiscardHandler), messageBus, tr, nil).runTransport(ctx)
		// Time stands still here, so any delay would block the second attempt.
		synctest.Wait()
		if calls := tr.calls.Load(); calls != 2 {
			t.Fatalf("connected %d times, want 2", calls)
		}
		cancel()
		synctest.Wait()
	})
}

// canceledTransport fails like a pairing that the user has canceled, while a
// RetryNow for the same attempt arrives late.
type canceledTransport struct {
	transport.Transport
	svc   *Service
	calls atomic.Int64
}

func (c *canceledTransport) Name() string { return "canceled" }

func (c *canceledTransport) Connect(context.Context) error {
	c.calls.Add(1)
	c.svc.RetryNow()

	return &transport.UserActionError{Err: transport.ErrPairingCanceled}
}

func TestRetryNowDuringAnAttemptStartsNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		defer messageBus.Close()
		tr := &canceledTransport{}
		tr.svc = NewService(slog.New(slog.DiscardHandler), messageBus, tr, nil)
		tr.svc.RetryNow() // before the attempt, which is what it asks for
		go tr.svc.runTransport(ctx)
		time.Sleep(time.Hour)
		if calls := tr.calls.Load(); calls != 1 {
			t.Fatalf("connected %d times, want 1", calls)
		}
		cancel()
		synctest.Wait()
	})
}
