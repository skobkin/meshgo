//go:build linux || windows

package transport

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

var (
	errFakeDenied      = errors.New("fake: access denied")
	errFakeLost        = errors.New("fake: lost during setup")
	errFakeUnavailable = errors.New("fake: pairing unavailable")
	errFakeWrongPIN    = errors.New("fake: wrong PIN")
	errFakeTimeout     = errors.New("fake: pairing timed out")
	errFakeOther       = errors.New("fake: something else")
	errFakeEarly       = errors.New("fake: pairing failed early")
)

const fakePIN = 12345

// fakeBackend is a node and the Bluetooth stack in memory.
type fakeBackend struct {
	limit     int // of consecutive losses
	paired    bool
	connected bool
	pairErr   error // returned by pairing without asking for the PIN
	forgetErr error
	// disconnectErr fails every disconnect.
	disconnectErr error
	// onForget, if set, replaces the outcome of forgetting.
	onForget func() error
	// openErrs are the outcomes of the connections, one per attempt. Nil is success,
	// as are the attempts after the last one.
	openErrs []error
	// sessionErr, prepareErr, findErr and stateErr fail the step of the same name.
	sessionErr, prepareErr, findErr, stateErr error
	// onState, if set, replaces the outcome of reading the state if it fails.
	onState func(ctx context.Context) error

	mu     sync.Mutex
	events []string
	// pairLimit is the time left for the last pairing.
	pairLimit time.Duration
	// disconnectCtxErr is the first context error seen by disconnect.
	disconnectCtxErr error
}

func (b *fakeBackend) record(event string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, event)
}

func (b *fakeBackend) count(event string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, e := range b.events {
		if e == event {
			n++
		}
	}

	return n
}

func (b *fakeBackend) openSession(context.Context) (bluetoothSession, error) {
	if b.sessionErr != nil {
		return nil, b.sessionErr
	}
	b.record("session")

	return b, nil
}

func (b *fakeBackend) classify(err error) bluetoothErrorClass {
	switch {
	case errors.Is(err, errFakeEarly):
		return bluetoothErrorPairingFailedEarly
	case errors.Is(err, errFakeUnavailable):
		return bluetoothErrorPairingUnavailable
	case errors.Is(err, errFakeWrongPIN), errors.Is(err, errFakeTimeout):
		return bluetoothErrorPairingNeedsUser
	case errors.Is(err, errFakeDenied):
		return bluetoothErrorAccessDenied
	case errors.Is(err, errFakeLost):
		return bluetoothErrorLostDuringSetup
	default:
		return bluetoothErrorOther
	}
}

func (b *fakeBackend) lossLimit() int { return b.limit }

func (b *fakeBackend) keepsRetryingAfterLosses() bool { return false }

func (b *fakeBackend) needsFreshRequest() bool { return false }

func (b *fakeBackend) prepare(context.Context) error { return b.prepareErr }

func (b *fakeBackend) find(context.Context, string) (bluetoothDevice, error) {
	if b.findErr != nil {
		return nil, b.findErr
	}

	return b, nil
}

func (b *fakeBackend) close() { b.record("close") }

func (b *fakeBackend) state(ctx context.Context) (bluetoothDeviceState, error) {
	if b.onState != nil {
		if err := b.onState(ctx); err != nil {
			return bluetoothDeviceState{}, err
		}
	}

	return bluetoothDeviceState{Name: "node", Paired: b.paired, Connected: b.connected}, b.stateErr
}

func (b *fakeBackend) pair(ctx context.Context, ask func(context.Context) (uint32, error)) error {
	b.record("pair")
	if deadline, ok := ctx.Deadline(); ok {
		b.pairLimit = time.Until(deadline)
	}
	if b.pairErr != nil {
		return b.pairErr
	}
	passkey, err := ask(ctx)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errFakeTimeout
	case err != nil:
		return err
	case passkey != fakePIN:
		return errFakeWrongPIN
	}
	b.paired = true

	return nil
}

func (b *fakeBackend) forget(context.Context) error {
	b.record("forget")
	if b.onForget != nil {
		return b.onForget()
	}
	if b.forgetErr == nil {
		b.paired = false
	}

	return b.forgetErr
}

func (b *fakeBackend) open(context.Context, dialerLimits) (bluetoothLink, error) {
	b.record("open")
	b.connected = true
	if len(b.openErrs) > 0 {
		err := b.openErrs[0]
		b.openErrs = b.openErrs[1:]
		if err != nil {
			return nil, err
		}
	}

	return fakeLink{}, nil
}

func (b *fakeBackend) disconnect(ctx context.Context) error {
	b.record("disconnect")
	if b.disconnectCtxErr == nil {
		b.disconnectCtxErr = ctx.Err()
	}
	b.connected = false

	return b.disconnectErr
}

type fakeLink struct{ bluetoothLink }

func newFakeDialer(backend *fakeBackend, prompter BluetoothPrompter) *pairingDialer {
	limits := dialerLimits{
		find: time.Second, pair: time.Minute, forget: time.Second,
		connect: time.Second, services: time.Second, access: time.Second, state: time.Second,
	}

	return newPairingDialer(bluetoothTestAddress, prompter, limits, slog.New(slog.DiscardHandler), backend)
}

// fakePrompter answers instead of the user and counts the questions.
type fakePrompter struct {
	passkey    uint32
	passkeyErr error
	forgetErr  error

	mu       sync.Mutex
	passkeys int
	forgets  int
	node     BluetoothNode
	// passkeyLimit is the time given for the last PIN.
	passkeyLimit time.Duration
}

func (p *fakePrompter) RequestPasskey(_ context.Context, node BluetoothNode, deadline time.Time) (uint32, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.passkeys++
	p.node = node
	p.passkeyLimit = time.Until(deadline)

	return p.passkey, p.passkeyErr
}

func (p *fakePrompter) ConfirmForget(_ context.Context, node BluetoothNode) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.forgets++
	p.node = node

	return p.forgetErr
}

// waitingPrompter never answers.
type waitingPrompter struct {
	BluetoothPrompter
	asked chan struct{}
}

func (p waitingPrompter) RequestPasskey(ctx context.Context, _ BluetoothNode, _ time.Time) (uint32, error) {
	close(p.asked)
	<-ctx.Done()

	return 0, ctx.Err()
}

func TestPairingDialer(t *testing.T) {
	tests := []struct {
		name     string
		backend  *fakeBackend
		prompter fakePrompter
		// background is an attempt that the user didn't start.
		background bool
		attempts   int // 1 if zero; the outcome is that of the last one
		want       error
		wantPause  bool
		passkeys   int
		forgets    int
		events     string
	}{
		{
			name: "new pairing", backend: &fakeBackend{}, prompter: fakePrompter{passkey: fakePIN},
			passkeys: 1, events: "session pair open",
		},
		{
			name: "disconnected before pairing", backend: &fakeBackend{connected: true},
			prompter: fakePrompter{passkey: fakePIN}, passkeys: 1, events: "session disconnect pair open",
		},
		{
			name: "failed pairing doesn't connect", backend: &fakeBackend{pairErr: errFakeEarly},
			want: errFakeEarly, events: "session pair disconnect close",
		},
		{name: "existing pairing", backend: &fakeBackend{paired: true}, background: true, events: "session open"},
		{
			name: "no PIN", backend: &fakeBackend{pairErr: errFakeUnavailable}, background: true,
			events: "session pair disconnect open",
		},
		{
			name: "no PIN but access denied", backend: &fakeBackend{pairErr: errFakeUnavailable, openErrs: []error{errFakeDenied}},
			want: ErrAccessRefused, wantPause: true, events: "session pair disconnect open disconnect close",
		},
		{
			name: "wrong PIN is asked for once", backend: &fakeBackend{}, prompter: fakePrompter{passkey: 1}, attempts: 3,
			want: ErrPairingNeeded, wantPause: true, passkeys: 1,
			events: "session pair disconnect close session pair disconnect close session pair disconnect close",
		},
		{
			name: "wrong PIN", backend: &fakeBackend{}, prompter: fakePrompter{passkey: 1},
			want: errFakeWrongPIN, wantPause: true, passkeys: 1, events: "session pair disconnect close",
		},
		{
			name: "canceled", backend: &fakeBackend{}, prompter: fakePrompter{passkeyErr: ErrPairingCanceled},
			want: ErrPairingCanceled, wantPause: true, passkeys: 1, events: "session pair disconnect close",
		},
		{
			name: "PIN not given in time", backend: &fakeBackend{}, prompter: fakePrompter{passkeyErr: context.DeadlineExceeded},
			want: errFakeTimeout, wantPause: true, passkeys: 1, events: "session pair disconnect close",
		},
		{
			name: "background attempt asks nothing", backend: &fakeBackend{}, prompter: fakePrompter{passkey: fakePIN},
			background: true, want: ErrPairingNeeded, wantPause: true, events: "session pair disconnect close",
		},
		{
			name: "plain pairing failure is retried", backend: &fakeBackend{pairErr: errFakeOther},
			want: errFakeOther, events: "session pair disconnect close",
		},
		{
			name: "broken pairing is replaced", backend: &fakeBackend{paired: true, openErrs: []error{errFakeDenied}},
			prompter: fakePrompter{passkey: fakePIN}, passkeys: 1, forgets: 1,
			events: "session open disconnect forget pair open",
		},
		{
			name:     "replaced pairing is refused too",
			backend:  &fakeBackend{paired: true, openErrs: []error{errFakeDenied, errFakeDenied}},
			prompter: fakePrompter{passkey: fakePIN}, want: ErrAccessRefused, wantPause: true, passkeys: 1, forgets: 1,
			events: "session open disconnect forget pair open disconnect close",
		},
		{
			name: "forget declined", backend: &fakeBackend{paired: true, openErrs: []error{errFakeDenied}},
			prompter: fakePrompter{forgetErr: ErrPairingCanceled}, want: ErrPairingCanceled, wantPause: true, forgets: 1,
			events: "session open disconnect close",
		},
		{
			name: "forget fails", backend: &fakeBackend{paired: true, openErrs: []error{errFakeDenied}, forgetErr: errFakeOther},
			want: errFakeOther, wantPause: true, forgets: 1, events: "session open disconnect forget close",
		},
		{
			name:     "forget question fails",
			backend:  &fakeBackend{paired: true, openErrs: []error{errFakeDenied}},
			prompter: fakePrompter{forgetErr: errFakeOther}, want: errFakeOther, forgets: 1,
			events: "session open disconnect close",
		},
		{
			name: "disconnect before pairing fails", backend: &fakeBackend{connected: true, disconnectErr: errFakeOther},
			want: errFakeOther, events: "session disconnect disconnect close",
		},
		{
			name:    "disconnect after unavailable pairing fails",
			backend: &fakeBackend{pairErr: errFakeUnavailable, disconnectErr: errFakeOther},
			want:    errFakeOther, events: "session pair disconnect disconnect close",
		},
		{
			name: "broken pairing in the background", backend: &fakeBackend{paired: true, openErrs: []error{errFakeDenied}},
			background: true, want: ErrPairingBroken, wantPause: true, events: "session open disconnect close",
		},
		{
			name: "adapter fails", backend: &fakeBackend{prepareErr: errFakeOther},
			want: errFakeOther, events: "session close",
		},
		{name: "node not found", backend: &fakeBackend{findErr: errFakeOther}, want: errFakeOther, events: "session close"},
		{
			name: "state fails", backend: &fakeBackend{stateErr: errFakeOther},
			want: errFakeOther, events: "session disconnect close",
		},
		{name: "no session", backend: &fakeBackend{sessionErr: errFakeOther}, want: errFakeOther},
	}
	for i := range tests {
		tc := &tests[i]
		t.Run(tc.name, func(t *testing.T) {
			dialer := newFakeDialer(tc.backend, &tc.prompter)
			if !tc.background {
				dialer.allowPairing()
			}

			var (
				link bluetoothLink
				err  error
			)
			for range max(tc.attempts, 1) {
				link, err = dialer.Dial(t.Context())
			}

			success := tc.want == nil && !tc.wantPause
			if (err == nil) != success || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
			if (link != nil) != success {
				t.Fatalf("got link %v", link)
			}
			userAction := new(UserActionError)
			if got := errors.As(err, &userAction); got != tc.wantPause {
				t.Fatalf("pause is %t, want %t: %v", got, tc.wantPause, err)
			}
			if tc.prompter.passkeys != tc.passkeys || tc.prompter.forgets != tc.forgets {
				t.Fatalf("asked for the PIN %d times and to forget %d times, want %d and %d",
					tc.prompter.passkeys, tc.prompter.forgets, tc.passkeys, tc.forgets)
			}
			want := BluetoothNode{Name: "node", Address: bluetoothTestAddress}
			if tc.passkeys+tc.forgets > 0 && tc.prompter.node != want {
				t.Fatalf("asked about %+v", tc.prompter.node)
			}
			if got := strings.Join(tc.backend.events, " "); got != tc.events {
				t.Fatalf("got events %q, want %q", got, tc.events)
			}
		})
	}
}

func TestPairingDialerLossLimit(t *testing.T) {
	tests := []struct {
		name string
		// outcomes are those of the connections, one per attempt.
		outcomes []error
		// unpaired makes the first attempt pair.
		unpaired bool
		// offeredAt is the attempt that offers to forget the pairing, 0 for none.
		offeredAt int
	}{
		{name: "up to the limit", outcomes: []error{errFakeLost, errFakeLost, errFakeLost}, offeredAt: 3},
		{name: "another outcome resets", outcomes: []error{errFakeLost, errFakeLost, errFakeOther, errFakeLost, errFakeLost}},
		{name: "an unpaired node doesn't count", unpaired: true, outcomes: []error{errFakeLost, errFakeLost, errFakeLost}},
		{name: "success resets", outcomes: []error{errFakeLost, errFakeLost, nil, errFakeLost, errFakeLost}},
		{
			name:      "counts again after a reset",
			outcomes:  []error{errFakeLost, errFakeOther, errFakeLost, errFakeLost, errFakeLost},
			offeredAt: 5,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeBackend{limit: 3, paired: !tc.unpaired, openErrs: slices.Clone(tc.outcomes)}
			prompter := &fakePrompter{passkey: fakePIN, forgetErr: ErrPairingCanceled}
			dialer := newFakeDialer(backend, prompter)

			for i, outcome := range tc.outcomes {
				dialer.allowPairing()
				_, err := dialer.Dial(t.Context())

				offered := i+1 == tc.offeredAt
				want := outcome
				if offered {
					want = ErrPairingCanceled
				}
				if !errors.Is(err, want) {
					t.Fatalf("attempt %d: got error %v, want %v", i+1, err, want)
				}
				userAction := new(UserActionError)
				if errors.As(err, &userAction) != offered || (prompter.forgets > 0) != offered {
					t.Fatalf("attempt %d: asked to forget %d times: %v", i+1, prompter.forgets, err)
				}
			}
			if backend.count("close") != backend.count("session")-countNil(tc.outcomes) {
				t.Fatalf("sessions not closed once per failure: %v", backend.events)
			}
		})
	}
}

func countNil(errs []error) int {
	n := 0
	for _, err := range errs {
		if err == nil {
			n++
		}
	}

	return n
}

func TestPairingDialerCloseWhilePairing(t *testing.T) {
	backend := &fakeBackend{}
	asked := make(chan struct{})
	tr := NewBluetoothTransport(bluetoothTestAddress, "", nil)
	tr.dialer = newFakeDialer(backend, waitingPrompter{asked: asked})
	tr.AllowPairing()
	result := make(chan error, 1)
	go func() { result <- tr.Connect(context.Background()) }()
	<-asked
	_ = tr.Close()
	if err := <-result; !errors.Is(err, errBluetoothTransportClosed) {
		t.Fatalf("unexpected connect error: %v", err)
	}
	if backend.paired || backend.count("disconnect") != 1 || backend.count("close") != 1 {
		t.Fatalf("pairing was not aborted: %v", backend.events)
	}
	if backend.disconnectCtxErr != nil {
		t.Fatalf("disconnected with an ended context: %v", backend.disconnectCtxErr)
	}
}

func TestPairingDialerLossesAfterForget(t *testing.T) {
	backend := &fakeBackend{limit: 3, paired: true, openErrs: []error{
		errFakeLost, errFakeLost, errFakeLost, errFakeLost, errFakeLost,
	}}
	prompter := &fakePrompter{passkey: fakePIN}
	dialer := newFakeDialer(backend, prompter)

	// The third attempt replaces the pairing and loses the connection again.
	for range 4 {
		dialer.allowPairing()
		if _, err := dialer.Dial(t.Context()); !errors.Is(err, errFakeLost) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if prompter.forgets != 1 || backend.count("forget") != 1 {
		t.Fatalf("asked to forget %d times: %v", prompter.forgets, backend.events)
	}
}

func TestPairingDialerStopsAskingAfterSuccess(t *testing.T) {
	backend := &fakeBackend{}
	prompter := &fakePrompter{passkey: fakePIN}
	dialer := newFakeDialer(backend, prompter)
	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); err != nil {
		t.Fatalf("dial: %v", err)
	}

	backend.paired = false
	if _, err := dialer.Dial(t.Context()); !errors.Is(err, ErrPairingNeeded) {
		t.Fatalf("unexpected error: %v", err)
	}
	if prompter.passkeys != 1 {
		t.Fatalf("asked for the PIN %d times", prompter.passkeys)
	}
}

// An attempt that was canceled has not used up the permission to ask.
func TestPairingDialerKeepsAskingAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	backend := &fakeBackend{paired: true, openErrs: []error{errFakeDenied, errFakeDenied}}
	backend.onForget = func() error {
		cancel()

		return context.Canceled
	}
	prompter := &fakePrompter{}
	dialer := newFakeDialer(backend, prompter)
	dialer.allowPairing()

	for _, ctx := range []context.Context{ctx, t.Context()} {
		if _, err := dialer.Dial(ctx); err == nil {
			t.Fatal("connected")
		}
	}
	if prompter.forgets != 2 {
		t.Fatalf("asked to forget %d times, want 2", prompter.forgets)
	}
}

func TestPairingDialerTimeLimits(t *testing.T) {
	backend := &fakeBackend{}
	prompter := &fakePrompter{passkey: fakePIN}
	dialer := newFakeDialer(backend, prompter)
	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); err != nil {
		t.Fatalf("dial: %v", err)
	}

	const slack = 10 * time.Second
	if got := backend.pairLimit; got <= dialer.limits.pair-slack || got > dialer.limits.pair {
		t.Fatalf("pairing got %s, want %s", got, dialer.limits.pair)
	}
	if got := prompter.passkeyLimit; got <= passkeyTimeout-slack || got > passkeyTimeout {
		t.Fatalf("the PIN got %s, want %s", got, passkeyTimeout)
	}
}

// By default, reaching the loss limit in the background pauses reconnecting.
func TestPairingDialerBackgroundLossesPause(t *testing.T) {
	backend := &fakeBackend{limit: 2, paired: true, openErrs: []error{errFakeLost, errFakeLost}}
	dialer := newFakeDialer(backend, &fakePrompter{})

	if _, err := dialer.Dial(t.Context()); !errors.Is(err, errFakeLost) {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err := dialer.Dial(t.Context())
	userAction := new(UserActionError)
	if !errors.Is(err, ErrPairingBroken) || !errors.As(err, &userAction) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Losses which have paused reconnecting still count, so one more after the user
// connects again is enough to be asked about the pairing.
func TestPairingDialerLossesAfterPause(t *testing.T) {
	tests := []struct {
		name string
		// between are the outcomes of the connections after the pause and before the
		// loss.
		between []error
		asked   bool
	}{
		{name: "one more loss", asked: true},
		{name: "success in between", between: []error{nil}},
		{name: "another failure in between", between: []error{errFakeOther}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outcomes := slices.Concat([]error{errFakeLost, errFakeLost}, tc.between, []error{errFakeLost})
			backend := &fakeBackend{limit: 2, paired: true, openErrs: outcomes}
			prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
			dialer := newFakeDialer(backend, prompter)
			_, _ = dialer.Dial(t.Context())
			if _, err := dialer.Dial(t.Context()); !errors.Is(err, ErrPairingBroken) {
				t.Fatalf("not paused: %v", err)
			}

			dialer.allowPairing()
			var err error
			for range len(tc.between) + 1 {
				_, err = dialer.Dial(t.Context())
			}

			if asked := prompter.forgets == 1; asked != tc.asked || errors.Is(err, ErrPairingCanceled) != tc.asked {
				t.Fatalf("asked to forget %d times: %v", prompter.forgets, err)
			}
		})
	}
}

// A system which doesn't tell the state must not hang the attempt, and says
// nothing about the pairing.
func TestPairingDialerStateTimeLimit(t *testing.T) {
	tests := []struct {
		name string
		// blocks is the call of state which hangs.
		blocks int
		// cancel ends the attempt before the limit does.
		cancel bool
		events string
	}{
		{name: "before pairing", blocks: 1, events: "session disconnect close"},
		{name: "before forgetting", blocks: 2, events: "session open disconnect close"},
		{name: "canceled", blocks: 1, cancel: true, events: "session disconnect close"},
		{name: "canceled before forgetting", blocks: 2, cancel: true, events: "session open disconnect close"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				backend := &fakeBackend{paired: true, openErrs: []error{errFakeDenied}}
				backend.onState = func(ctx context.Context) error {
					if calls++; calls != tc.blocks {
						return nil
					}
					<-ctx.Done()

					return ctx.Err()
				}
				prompter := &fakePrompter{}
				dialer := newFakeDialer(backend, prompter)
				dialer.allowPairing()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				want := dialer.limits.state
				if tc.cancel {
					want /= 2
					time.AfterFunc(want, cancel)
				}
				started := time.Now()

				_, err := dialer.Dial(ctx)

				if got := time.Since(started); got != want {
					t.Fatalf("ended after %s, want %s", got, want)
				}
				userAction := new(UserActionError)
				if err == nil || errors.As(err, &userAction) || errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("unexpected error %v", err)
				}
				if errors.Is(err, context.Canceled) != tc.cancel {
					t.Fatalf("unexpected error %v", err)
				}
				const text = "the Bluetooth service of the system doesn't respond"
				if !tc.cancel && err.Error() != text {
					t.Fatalf("unexpected text %q", err)
				}
				if prompter.forgets != 0 || dialer.losses != 0 {
					t.Fatalf("counted %d losses, asked %d times", dialer.losses, prompter.forgets)
				}
				if got := strings.Join(backend.events, " "); got != tc.events {
					t.Fatalf("got events %q, want %q", got, tc.events)
				}
			})
		})
	}
}

func TestPairingDialerEarlyPairingFailures(t *testing.T) {
	type attempt struct {
		// setup changes the node before the attempt.
		setup func(b *fakeBackend)
		// stuck expects the request to the user.
		stuck bool
	}
	early := func(b *fakeBackend) { b.pairErr = errFakeEarly }
	fail := attempt{setup: early}
	stuck := attempt{setup: early, stuck: true}
	tests := []struct {
		name     string
		attempts []attempt
	}{
		{name: "the second in a row", attempts: []attempt{fail, stuck}},
		{name: "counts again afterwards", attempts: []attempt{fail, stuck, fail, stuck}},
		{
			name:     "a node not found neither counts nor resets",
			attempts: []attempt{fail, {setup: func(b *fakeBackend) { b.findErr = errFakeOther }}, stuck},
		},
		{
			name:     "a node not responding neither counts nor resets",
			attempts: []attempt{fail, {setup: func(b *fakeBackend) { b.pairErr = errFakeOther }}, stuck},
		},
		{
			name:     "a requested PIN resets",
			attempts: []attempt{fail, {setup: func(b *fakeBackend) { b.pairErr = nil }}, fail, stuck},
		},
		{
			name: "a paired node resets",
			attempts: []attempt{
				fail,
				{setup: func(b *fakeBackend) { b.paired, b.openErrs = true, []error{errFakeOther} }},
				{setup: func(b *fakeBackend) { b.paired, b.pairErr = false, errFakeEarly }},
				stuck,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			backend := &fakeBackend{}
			// The PIN is wrong, so that a requested PIN leaves the node unpaired.
			dialer := newFakeDialer(backend, &fakePrompter{passkey: 1})
			for i, attempt := range tc.attempts {
				backend.pairErr, backend.findErr = nil, nil
				attempt.setup(backend)
				dialer.allowPairing()

				_, err := dialer.Dial(t.Context())

				if err == nil {
					t.Fatalf("attempt %d connected", i+1)
				}
				if errors.Is(err, ErrPairingKeepsFailing) != attempt.stuck {
					t.Fatalf("attempt %d: unexpected error %v", i+1, err)
				}
				if userAction := new(UserActionError); attempt.stuck && !errors.As(err, &userAction) {
					t.Fatalf("attempt %d doesn't pause: %v", i+1, err)
				}
			}
			if backend.count("open") > 1 {
				t.Fatalf("connected without pairing: %v", backend.events)
			}
		})
	}
}

// The pairing which replaces a broken one may fail before the PIN, too.
func TestPairingDialerEarlyFailureAfterForget(t *testing.T) {
	backend := &fakeBackend{paired: true, openErrs: []error{errFakeDenied}, pairErr: errFakeEarly}
	prompter := &fakePrompter{}
	dialer := newFakeDialer(backend, prompter)
	dialer.allowPairing()

	_, err := dialer.Dial(t.Context())
	userAction := new(UserActionError)
	if !errors.Is(err, errFakeEarly) || errors.As(err, &userAction) {
		t.Fatalf("unexpected first error: %v", err)
	}
	if prompter.forgets != 1 || backend.count("forget") != 1 || !dialer.canAsk() {
		t.Fatalf("asked to forget %d times, may ask: %t", prompter.forgets, dialer.canAsk())
	}
	if _, err := dialer.Dial(t.Context()); !errors.Is(err, ErrPairingKeepsFailing) || !errors.As(err, &userAction) {
		t.Fatalf("unexpected second error: %v", err)
	}
}

// A canceled attempt says nothing about the system.
func TestPairingDialerCanceledAttemptDoesNotCount(t *testing.T) {
	backend := &fakeBackend{pairErr: errFakeEarly}
	dialer := newFakeDialer(backend, &fakePrompter{})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	for _, ctx := range []context.Context{t.Context(), canceled} {
		if _, err := dialer.Dial(ctx); errors.Is(err, ErrPairingKeepsFailing) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if _, err := dialer.Dial(t.Context()); !errors.Is(err, ErrPairingKeepsFailing) {
		t.Fatalf("unexpected error: %v", err)
	}
}
