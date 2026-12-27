package radio

import (
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/transport"
)

var errOffering = fmt.Errorf("dropped; %w", transport.ErrPairingMayBeBroken)

// offers lists the statuses with a mark on those which offer a retry.
func offers(run *serviceRun) []string {
	var got []string
	for _, status := range run.all() {
		text := string(status.State)
		if status.Err != "" {
			text += ": " + status.Err
		}
		if status.OfferRetry {
			text += " [retry]"
		}
		got = append(got, text)
	}

	return got
}

func TestServiceOffersRetryForPairingHints(t *testing.T) {
	for _, hint := range []error{transport.ErrPairingMayBeBroken, transport.ErrPairingMayBeNeeded} {
		synctest.Test(t, func(t *testing.T) {
			node := newFakeNode()
			node.connectErr = fmt.Errorf("dropped; %w", hint)
			run := runService(t, node)
			synctest.Wait()

			want := []string{"connecting", "reconnecting: " + node.connectErr.Error() + " [retry]"}
			if got := offers(run); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestServiceKeepsOfferingRetryUntilAnAttemptEndsWithoutIt(t *testing.T) {
	offered := []string{
		"connecting",
		"reconnecting: " + errOffering.Error() + " [retry]",
		"connecting: " + errOffering.Error() + " [retry]",
	}
	tests := []struct {
		name string
		// end is the outcome of the second attempt and of those after it.
		end    error
		change func(node *fakeNode)
		want   []string
	}{
		{
			name: "offered again", end: errOffering,
			want: []string{"reconnecting: " + errOffering.Error() + " [retry]", "connecting: " + errOffering.Error() + " [retry]"},
		},
		{name: "success", want: []string{"connecting", "connected"}},
		{name: "another error", end: errors.New("gone"), want: []string{"reconnecting: gone", "connecting"}},
		{
			name: "pause", end: &transport.UserActionError{Err: transport.ErrPairingCanceled},
			want: []string{"disconnected: pairing was canceled"},
		},
		{name: "replaced", end: transport.ErrReplaced, want: []string{"connecting"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				node.onWantConfig = answerEveryRequest
				release := make(chan struct{})
				node.onConnect = func(attempt int) error {
					switch attempt {
					case 1:
						return errOffering
					case 2:
						<-release

						return tc.end
					default:
						<-t.Context().Done()

						return t.Context().Err()
					}
				}
				run := runService(t, node)
				t.Cleanup(func() {
					select {
					case <-release:
					default:
						close(release)
					}
				})

				time.Sleep(initialRetryDelay)
				if got := offers(run); fmt.Sprint(got) != fmt.Sprint(offered) {
					t.Fatalf("during the attempt: %q", got)
				}
				close(release)
				time.Sleep(2 * initialRetryDelay)

				got := offers(run)[len(offered):]
				if len(got) > len(tc.want) {
					got = got[:len(tc.want)]
				}
				if fmt.Sprint(got) != fmt.Sprint(tc.want) {
					t.Fatalf("after the attempt: %q, want %q", got, tc.want)
				}
			})
		})
	}
}

func TestServiceDoesNotCarryTheOfferToAnotherTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.connectErr = errOffering
		run := runService(t, node)
		synctest.Wait()

		node.mu.Lock()
		node.target, node.connectErr = "other", errors.New("gone")
		node.mu.Unlock()
		run.svc.RetryNow()

		statuses := run.all()
		next := statuses[2]
		if next.State != busmsg.ConnectionStateConnecting || next.OfferRetry || next.Err != "" {
			t.Fatalf("unexpected status: %+v", next)
		}
	})
}

// A request during an attempt starts another one only if it came too late for
// the running one, which its offer to retry shows.
func TestServiceRetryDuringAnAttempt(t *testing.T) {
	tests := []struct {
		name string
		end  error
		// atOnce is how many attempts run before any time passes.
		atOnce int
	}{
		{name: "offers a retry", end: errOffering, atOnce: 3},
		{name: "another error", end: errors.New("gone"), atOnce: 2},
		{name: "pause", end: &transport.UserActionError{Err: transport.ErrPairingCanceled}, atOnce: 2},
		{name: "success", atOnce: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				release := make(chan struct{})
				node.onConnect = func(attempt int) error {
					switch attempt {
					case 1:
						return errOffering
					case 2:
						<-release

						return tc.end
					default:
						return errOffering
					}
				}
				run := runService(t, node)
				synctest.Wait()
				// Between attempts the request skips the wait.
				run.svc.RetryNow()
				synctest.Wait()
				if got := node.connectCount(); got != 2 {
					t.Fatalf("connected %d times, want 2", got)
				}

				run.svc.RetryNow()
				run.svc.RetryNow()
				close(release)
				synctest.Wait()

				// The third attempt had no request, so it waits.
				if got := node.connectCount(); got != tc.atOnce {
					t.Fatalf("connected %d times, want %d", got, tc.atOnce)
				}
			})
		})
	}
}

// A request which came too late for an attempt that needs a pairing isn't lost
// in a pause. After other questions to the user it is, as the user may just have
// canceled.
func TestServiceRetryDuringAnAttemptWhichNeedsPairing(t *testing.T) {
	tests := []struct {
		err      error
		attempts int
	}{
		{err: transport.ErrPairingNeeded, attempts: 2},
		{err: transport.ErrPairingCanceled, attempts: 1},
	}
	for _, tc := range tests {
		synctest.Test(t, func(t *testing.T) {
			node := newFakeNode()
			var run *serviceRun
			release := make(chan struct{})
			node.onConnect = func(int) error {
				<-release

				return &transport.UserActionError{Err: tc.err}
			}
			run = runService(t, node)
			synctest.Wait()

			run.svc.RetryNow()
			close(release)
			time.Sleep(time.Hour)

			// Without another request the next attempt pauses.
			if got := node.connectCount(); got != tc.attempts {
				t.Fatalf("%v: connected %d times, want %d", tc.err, got, tc.attempts)
			}
		})
	}
}
