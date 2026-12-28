package winble

import (
	"cmp"
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

const node = "AA:BB:CC:DD:EE:FF"

// heard is a scan which reports the advertisements and then runs until its context
// ends, or returns fail.
func heard(fail error, advertisements ...Advertisement) scanFunc {
	return func(ctx context.Context, callback func(Advertisement)) error {
		for _, value := range advertisements {
			callback(value)
		}
		if fail != nil {
			return fail
		}
		<-ctx.Done()

		return ctx.Err()
	}
}

func TestHear(t *testing.T) {
	other := Advertisement{Address: "00:00:00:00:00:01", Name: "other"}
	nameless := Advertisement{Address: node}
	named := Advertisement{Address: node, Name: "node"}
	tests := []struct {
		name     string
		scan     scanFunc
		deadline time.Duration
		// search is the limit for hearing the node, a minute if zero.
		search time.Duration
		wait   time.Duration
		want   string
		err    error
	}{
		{name: "named", scan: heard(nil, other, named), deadline: time.Minute, wait: time.Minute, want: "node"},
		{name: "name later", scan: heard(nil, nameless, named), deadline: time.Minute, wait: time.Minute, want: "node"},
		{name: "without a name", scan: heard(nil, nameless), deadline: time.Minute, wait: time.Millisecond},
		{
			name: "deadline before hearing", scan: heard(nil, other), deadline: time.Millisecond, wait: time.Minute,
			err: ErrDeviceNotFound,
		},
		{
			name: "search limit before hearing", scan: heard(nil, other), deadline: time.Minute,
			search: time.Millisecond, wait: time.Minute, err: ErrDeviceNotFound,
		},
		{
			name: "search limit after hearing", scan: heard(nil, nameless), deadline: time.Minute,
			search: time.Millisecond, wait: 10 * time.Millisecond,
		},
		{
			name: "radio off after hearing", scan: heard(watcherError(radioNotAvailable), nameless),
			deadline: time.Minute, wait: time.Minute, err: ErrAdapterOff,
		},
	}
	for _, test := range tests {
		ctx, cancel := context.WithTimeout(context.Background(), test.deadline)
		got, err := hear(ctx, test.scan, node, cmp.Or(test.search, time.Minute), test.wait)
		cancel()
		if got != test.want || !errors.Is(err, test.err) {
			t.Errorf("%s: got %q %v, want %q %v", test.name, got, err, test.want, test.err)
		}
	}
}

func TestDiscover(t *testing.T) {
	named := heard(nil, Advertisement{Address: node, Name: "node"})
	mustNotScan := func(context.Context, func(Advertisement)) error {
		t.Error("searched for a known device")

		return nil
	}
	states := func(results ...error) func(context.Context) (DeviceState, error) {
		return func(context.Context) (DeviceState, error) {
			// The last result stays.
			err := results[0]
			if len(results) > 1 {
				results = results[1:]
			}

			return DeviceState{}, err
		}
	}
	paired := func(context.Context) (DeviceState, error) { return DeviceState{Paired: true}, nil }
	failed := errors.New("failed")

	if name, err := discover(context.Background(), "", paired, mustNotScan, 0); name != "" || err != nil {
		t.Errorf("paired: %q %v", name, err)
	}
	if _, err := discover(context.Background(), node, states(failed), mustNotScan, 0); !errors.Is(err, failed) {
		t.Errorf("state failed: %v", err)
	}
	for _, first := range []error{nil, ErrDeviceNotFound} {
		name, err := discover(context.Background(), node, states(first, nil), named, time.Minute)
		if name != "node" || err != nil {
			t.Errorf("heard after %v: %q %v", first, name, err)
		}
	}
	_, err := discover(context.Background(), node, states(ErrDeviceNotFound, ErrDeviceNotFound), named, time.Minute)
	if !errors.Is(err, ErrDeviceNotFound) {
		t.Errorf("still unknown: %v", err)
	}
}

// A node heard at the very end of the search still has time to be named and to
// become known to Windows, and the user can give up meanwhile.
func TestDiscoverHeardLate(t *testing.T) {
	const late = searchLimit - time.Millisecond
	tests := []struct {
		name string
		// unknown is how many times Windows doesn't know the heard node.
		unknown int
		// cancelAfter cancels the context, 0 for never.
		cancelAfter time.Duration
		// lookup is how long Windows takes to tell the state of the heard node.
		lookup time.Duration
		want   error
		took   time.Duration
	}{
		{name: "slow lookup", lookup: 3 * time.Second, took: late + time.Second + 3*time.Second},
		{
			name: "lookup never answers", lookup: time.Hour,
			want: context.DeadlineExceeded, took: late + time.Second + knownLimit,
		},
		{name: "named and known later", unknown: 3, took: late + time.Second + 3*knownInterval},
		{
			name: "canceled while waiting for the name", unknown: 100, cancelAfter: searchLimit + time.Millisecond,
			want: context.Canceled, took: searchLimit + time.Millisecond,
		},
		{
			name: "canceled while Windows doesn't know it", unknown: 100,
			cancelAfter: late + time.Second + knownInterval/2,
			want:        context.Canceled, took: late + time.Second + knownInterval/2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), FindTimeout)
				defer cancel()
				if test.cancelAfter > 0 {
					time.AfterFunc(test.cancelAfter, cancel)
				}
				calls := 0
				state := func(ctx context.Context) (DeviceState, error) {
					calls++
					if calls > 1 && test.lookup > 0 {
						select {
						case <-ctx.Done():
							return DeviceState{}, contextError(ctx)
						case <-time.After(test.lookup):
						}
					}
					// The first call comes before the search.
					if calls <= test.unknown+1 {
						return DeviceState{}, ErrDeviceNotFound
					}

					return DeviceState{}, nil
				}
				scan := func(ctx context.Context, callback func(Advertisement)) error {
					time.Sleep(late)
					callback(Advertisement{Address: node})
					<-ctx.Done()

					return ctx.Err()
				}
				started := time.Now()

				_, err := discover(ctx, node, state, scan, time.Second)

				if !errors.Is(err, test.want) || time.Since(started) != test.took {
					t.Fatalf("got %v after %s, want %v after %s", err, time.Since(started), test.want, test.took)
				}
			})
		})
	}
}

func TestExplainConnectError(t *testing.T) {
	expired, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-expired.Done()
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()

	other := Advertisement{Address: "00:00:00:00:00:01"}
	noScan := func(context.Context, func(Advertisement)) error {
		t.Error("listened for the node")

		return nil
	}
	broken := errors.New("broken")
	original := errors.New("original")
	tests := []struct {
		name string
		ctx  context.Context //nolint:containedctx // The case.
		up   bool
		scan scanFunc
		want []error
	}{
		{name: "radio off", ctx: expired, scan: heard(watcherError(radioNotAvailable)), want: []error{ErrAdapterOff}},
		{name: "silent", ctx: expired, scan: heard(nil, other), want: []error{ErrDeviceNotFound}},
		{
			name: "heard", ctx: expired, scan: heard(nil, other, Advertisement{Address: node}),
			want: []error{ErrUnreachable, context.DeadlineExceeded},
		},
		{name: "scan failed", ctx: expired, scan: heard(broken), want: []error{original}},
		{name: "link was up", ctx: expired, up: true, scan: noScan, want: []error{original}},
		{name: "canceled", ctx: canceled, scan: noScan, want: []error{original}},
		{name: "not ended", ctx: context.Background(), scan: noScan, want: []error{original}},
	}
	for _, test := range tests {
		// Long enough to show that hearing the node ends the listening.
		limit := time.Millisecond
		if test.name == "heard" {
			limit = time.Hour
		}
		err := explainConnectError(test.ctx, original, test.up, test.scan, node, limit)
		for _, want := range test.want {
			if !errors.Is(err, want) {
				t.Errorf("%s: got %v, want %v", test.name, err, want)
			}
		}
		checkReadable(t, err)
		// These two are returned as they are.
		if (test.name == "radio off" || test.name == "silent") && err != test.want[0] { //nolint:errorlint // Unwrapped.
			t.Errorf("%s: got a wrapped %v", test.name, err)
		}
	}
}

func TestWaitUntilKnown(t *testing.T) {
	failed := errors.New("failed")
	tests := []struct {
		name string
		// unknown is how many times the device is not known, then result is.
		unknown int
		result  error
		// cancelAfter cancels the context, 0 for never.
		cancelAfter time.Duration
		want        error
		took        time.Duration
	}{
		{name: "known at once"},
		{name: "known a little later", unknown: 3, took: 3 * knownInterval},
		{name: "never known", unknown: 100, want: ErrDeviceNotFound, took: (knownAttempts - 1) * knownInterval},
		{name: "another error", result: failed, want: failed},
		{name: "canceled", unknown: 100, cancelAfter: knownInterval / 2, want: context.Canceled, took: knownInterval / 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if test.cancelAfter > 0 {
					time.AfterFunc(test.cancelAfter, cancel)
				}
				calls := 0
				started := time.Now()

				err := waitUntilKnown(ctx, func(context.Context) (DeviceState, error) {
					calls++
					if calls <= test.unknown {
						return DeviceState{}, ErrDeviceNotFound
					}

					return DeviceState{}, test.result
				})

				if !errors.Is(err, test.want) || time.Since(started) != test.took {
					t.Fatalf("got %v after %s, want %v after %s", err, time.Since(started), test.want, test.took)
				}
			})
		})
	}
}
