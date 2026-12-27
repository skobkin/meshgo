//go:build linux || windows

package transport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/winble"
)

// cancelGrace is how long winble waits for a canceled operation.
const cancelGrace = 2 * time.Second

// errUnreachableRetried is what winble returns after retrying until the limit.
var errUnreachableRetried = fmt.Errorf("%w (%w)", winble.ErrUnreachable, context.DeadlineExceeded)

// fakeWinbleSetup is the outcome of one connection. Nil errors are success.
type fakeWinbleSetup struct {
	connectErr, servicesErr, readErr, notifyErr error
	// drop loses the link shortly after the failed read.
	drop bool
}

// fakeWinbleNode is a node and winble in memory.
type fakeWinbleNode struct {
	paired bool
	// needsPIN makes pairing ask for it, pairErr fails pairing instead.
	needsPIN bool
	pairErr  error
	// stateErr fails reading the state.
	stateErr error
	// onPair, if set, runs in Pair and replaces its outcome if it returns an error.
	onPair func() error
	// connected is what State reports.
	connected atomic.Bool
	// onStep, if set, runs in connect, services, read and notify, and replaces
	// their outcome if it returns an error.
	onStep func(step string) error
	// limits are the time left for each of these steps.
	limits map[string]time.Duration
	// setups are those of the connections, one per attempt. The last one stays.
	setups []fakeWinbleSetup

	setup         fakeWinbleSetup
	events        []string
	characterized []string
	closes        int
	connections   int
	lost          context.Context
	lose          context.CancelCauseFunc
	notify        func()
}

func (n *fakeWinbleNode) step(ctx context.Context, step string) error {
	if deadline, ok := ctx.Deadline(); ok {
		if n.limits == nil {
			n.limits = map[string]time.Duration{}
		}
		n.limits[step] = time.Until(deadline)
	}
	if n.onStep != nil {
		return n.onStep(step)
	}

	return nil
}

func (n *fakeWinbleNode) State(context.Context) (bluetoothDeviceState, error) {
	return bluetoothDeviceState{Name: "node", Paired: n.paired, Connected: n.connected.Load()}, n.stateErr
}

func (n *fakeWinbleNode) Pair(ctx context.Context, ask winble.PasskeyFunc) error {
	n.events = append(n.events, "pair")
	if n.onPair != nil {
		if err := n.onPair(); err != nil {
			return err
		}
	}
	if n.pairErr != nil {
		return n.pairErr
	}
	if n.needsPIN {
		passkey, err := ask(ctx)
		if err != nil {
			return err
		}
		if passkey != fakePIN {
			return winble.ErrPairingRejected
		}
	}
	n.paired = true

	return nil
}

func (n *fakeWinbleNode) Forget(context.Context) error {
	n.events = append(n.events, "forget")
	n.paired = false

	return nil
}

func (n *fakeWinbleNode) Connect(ctx context.Context) (winbleConnection, error) {
	n.events = append(n.events, "connect")
	n.setup = fakeWinbleSetup{}
	if len(n.setups) > 0 {
		n.setup = n.setups[0]
		if len(n.setups) > 1 {
			n.setups = n.setups[1:]
		}
	}
	if err := n.step(ctx, "connect"); err != nil {
		return nil, err
	}
	if n.setup.connectErr != nil {
		return nil, n.setup.connectErr
	}
	n.connections++
	n.lost, n.lose = context.WithCancelCause(context.Background())

	return n, nil
}

func (n *fakeWinbleNode) Characteristics(
	ctx context.Context, service string, uuids ...string,
) ([]winbleCharacteristic, error) {
	n.events = append(n.events, "services")
	n.characterized = append([]string{service}, uuids...)
	if err := n.step(ctx, "services"); err != nil {
		return nil, err
	}
	if n.setup.servicesErr != nil {
		return nil, n.setup.servicesErr
	}
	chars := make([]winbleCharacteristic, len(uuids))
	for i := range uuids {
		chars[i] = &fakeWinbleChar{node: n, name: []string{"toRadio", "fromRadio", "fromNum"}[i]}
	}

	return chars, nil
}

func (n *fakeWinbleNode) Lost() context.Context { return n.lost }

func (n *fakeWinbleNode) Close() error {
	n.closes++
	n.lose(winble.ErrDisconnected)

	return nil
}

type fakeWinbleChar struct {
	node *fakeWinbleNode
	name string
}

func (c *fakeWinbleChar) Read(ctx context.Context) ([]byte, error) {
	c.node.events = append(c.node.events, "read "+c.name)
	if err := c.node.step(ctx, "read"); err != nil {
		return nil, err
	}
	if c.node.setup.drop {
		lose := c.node.lose
		time.AfterFunc(10*time.Millisecond, func() { lose(winble.ErrDisconnected) })
	}

	return []byte(c.name), c.node.setup.readErr
}

func (c *fakeWinbleChar) Write(context.Context, []byte) error {
	c.node.events = append(c.node.events, "write "+c.name)

	return c.node.setup.readErr
}

func (c *fakeWinbleChar) Notify(ctx context.Context, callback func()) error {
	c.node.events = append(c.node.events, "notify "+c.name)
	if err := c.node.step(ctx, "notify"); err != nil {
		return err
	}
	c.node.notify = callback

	return c.node.setup.notifyErr
}

func newWinbleTestDialer(node *fakeWinbleNode, prompter BluetoothPrompter) *pairingDialer {
	return newWinbleFinderDialer(prompter, func(context.Context, string) (winbleNode, error) { return node, nil })
}

func newWinbleFinderDialer(prompter BluetoothPrompter, find winbleFinder) *pairingDialer {
	dialer := newWinbleDialer(bluetoothTestAddress, "", prompter, find)
	dialer.logger = slog.New(slog.DiscardHandler)

	return dialer
}

func TestWinbleClassify(t *testing.T) {
	lost := func(err error) error { return &setupError{err: err} }
	userAction := func(err error) error { return &UserActionError{Err: err} }
	cause := errors.New("cause")
	tests := []struct {
		err error
		// want is the class of err as it is, inSetup after the link came up.
		want, inSetup bluetoothErrorClass
	}{
		{err: nil, want: bluetoothErrorOther, inSetup: bluetoothErrorOther},
		{err: cause},
		{err: winble.ErrAdapterOff},
		{err: winble.ErrDeviceNotFound},
		{err: context.Canceled},
		{err: context.DeadlineExceeded},
		{err: winble.ErrDisconnected, inSetup: bluetoothErrorLostDuringSetup},
		{err: winble.ErrUnreachable, inSetup: bluetoothErrorLostDuringSetup},
		{err: errUnreachableRetried, inSetup: bluetoothErrorLostDuringSetup},
		{err: fmt.Errorf("%w (%w)", winble.ErrUnreachable, context.Canceled)},
		{err: fmt.Errorf("%w (%w)", winble.ErrDisconnected, winble.ErrAdapterOff)},
		// Access denied counts only for the access check.
		{err: winble.ErrAccessDenied},
		{err: winble.ErrRequestNotSupported},
		{err: &accessCheckError{err: winble.ErrRequestNotSupported}},
		{
			err:  &accessCheckError{err: winble.ErrAccessDenied},
			want: bluetoothErrorAccessDenied, inSetup: bluetoothErrorAccessDenied,
		},
		{err: winble.ErrWindowsAccessDenied},
		{err: &accessCheckError{err: winble.ErrWindowsAccessDenied}},
		{err: ErrPairingBroken},
		{err: winble.ErrServiceAccessDenied},
		{err: &pairingFailedError{reason: "Windows reports Failed"}},
		{
			err:  &winble.PairingUnavailableError{Err: winble.ErrAccessDenied},
			want: bluetoothErrorPairingUnavailable, inSetup: bluetoothErrorPairingUnavailable,
		},
		{
			err:  fmt.Errorf("%w (%w)", winble.ErrPairingRejected, winble.ErrAccessDenied),
			want: bluetoothErrorPairingNeedsUser, inSetup: bluetoothErrorPairingNeedsUser,
		},
		{err: winble.ErrPairingTimeout, want: bluetoothErrorPairingNeedsUser, inSetup: bluetoothErrorPairingNeedsUser},
		{err: winble.ErrPairingNotAllowed, want: bluetoothErrorPairingNeedsUser, inSetup: bluetoothErrorPairingNeedsUser},
	}
	backend := &winbleBackend{}
	for _, tc := range tests {
		check := func(err error, want bluetoothErrorClass) {
			t.Helper()
			if got := backend.classify(err); got != want {
				t.Errorf("classify(%v) = %d, want %d", err, got, want)
			}
		}
		check(tc.err, tc.want)
		if tc.err == nil {
			continue
		}
		check(userAction(tc.err), tc.want)
		check(lost(tc.err), tc.inSetup)
		check(userAction(lost(tc.err)), tc.inSetup)
	}
}

func TestWinbleOpen(t *testing.T) {
	const connect, services, read, notify = "connect", "connect services", "connect services read fromNum",
		"connect services read fromNum notify fromNum"
	other := errors.New("something else")
	tests := []struct {
		name   string
		setup  fakeWinbleSetup
		events string
		class  bluetoothErrorClass
		want   error
		text   string
	}{
		{name: "success", events: notify},
		{
			name: "connect fails", setup: fakeWinbleSetup{connectErr: other}, events: connect, want: other,
		},
		{
			name: "connect times out", setup: fakeWinbleSetup{connectErr: context.DeadlineExceeded}, events: connect,
			text: "the node doesn't respond to the connection: check that it is on and in range",
		},
		{
			name: "heard but silent", setup: fakeWinbleSetup{connectErr: errHeardButSilent}, events: connect,
			want: winble.ErrUnreachable, class: bluetoothErrorLostDuringSetup,
			text: "the node is nearby but doesn't connect",
		},
		{
			name: "not heard", setup: fakeWinbleSetup{connectErr: winble.ErrDeviceNotFound}, events: connect,
			want: winble.ErrDeviceNotFound,
		},
		{
			name: "dropped while connecting", setup: fakeWinbleSetup{connectErr: winble.ErrDisconnected},
			events: connect, want: winble.ErrDisconnected, class: bluetoothErrorLostDuringSetup,
		},
		{
			name: "services fail", setup: fakeWinbleSetup{servicesErr: other}, events: services, want: other,
		},
		{
			name: "services time out", setup: fakeWinbleSetup{servicesErr: context.DeadlineExceeded}, events: services,
			text: "the node didn't list its services in time: check that it is on and in range",
		},
		{
			name: "unreachable until the limit", setup: fakeWinbleSetup{servicesErr: errUnreachableRetried},
			events: services, want: winble.ErrUnreachable, class: bluetoothErrorLostDuringSetup,
			text: "the node didn't list its services in time",
		},
		{
			name: "read refused", setup: fakeWinbleSetup{readErr: winble.ErrAccessDenied}, events: read,
			want: winble.ErrAccessDenied, class: bluetoothErrorAccessDenied,
		},
		{
			name: "services refused", setup: fakeWinbleSetup{servicesErr: winble.ErrAccessDenied}, events: services,
			want: winble.ErrAccessDenied,
		},
		{
			name: "subscribing refused", setup: fakeWinbleSetup{notifyErr: winble.ErrAccessDenied}, events: notify,
			want: winble.ErrAccessDenied, class: bluetoothErrorAccessDenied,
		},
		{
			name: "read times out", setup: fakeWinbleSetup{readErr: context.DeadlineExceeded}, events: read,
			text: "the node didn't answer in time: check that it is on and in range",
		},
		{
			name: "loss reported late", setup: fakeWinbleSetup{readErr: other, drop: true}, events: read,
			want: winble.ErrDisconnected, class: bluetoothErrorLostDuringSetup,
		},
		{
			name: "subscribing fails", setup: fakeWinbleSetup{notifyErr: winble.ErrUnreachable}, events: notify,
			want: winble.ErrUnreachable, class: bluetoothErrorLostDuringSetup,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := &fakeWinbleNode{setups: []fakeWinbleSetup{tc.setup}}
			device := &winbleDevice{node: node, logger: slog.New(slog.DiscardHandler)}

			link, err := device.open(t.Context(), defaultWinbleLimits)

			success := tc.want == nil && tc.text == ""
			if (err == nil) != success || (link != nil) != success {
				t.Fatalf("got link %v and error %v", link, err)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
			if tc.text != "" && !strings.Contains(err.Error(), tc.text) {
				t.Fatalf("got error %q, want %q in it", err, tc.text)
			}
			if got := (&winbleBackend{}).classify(err); got != tc.class {
				t.Fatalf("got class %d, want %d: %v", got, tc.class, err)
			}
			if got := strings.Join(node.events, " "); got != tc.events {
				t.Fatalf("got events %q, want %q", got, tc.events)
			}
			wantCloses := 0
			if !success {
				wantCloses = node.connections
			}
			if node.closes != wantCloses {
				t.Fatalf("closed %d times, want %d", node.closes, wantCloses)
			}
		})
	}
}

func TestWinbleOpenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	node := &fakeWinbleNode{setups: []fakeWinbleSetup{{servicesErr: winble.ErrDisconnected}}}
	device := &winbleDevice{node: node, logger: slog.New(slog.DiscardHandler)}

	_, err := device.open(ctx, defaultWinbleLimits)

	if got := (&winbleBackend{}).classify(err); got != bluetoothErrorOther {
		t.Fatalf("got class %d: %v", got, err)
	}
}

func TestWinbleLink(t *testing.T) {
	node := &fakeWinbleNode{}
	device := &winbleDevice{node: node, logger: slog.New(slog.DiscardHandler)}
	link, err := device.open(t.Context(), defaultWinbleLimits)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	want := []string{
		bluetoothutil.MeshtasticServiceUUID().String(),
		bluetoothutil.MeshtasticToRadioUUID().String(),
		bluetoothutil.MeshtasticFromRadioUUID().String(),
		bluetoothutil.MeshtasticFromNumUUID().String(),
	}
	if !slices.Equal(node.characterized, want) {
		t.Fatalf("looked for %v", node.characterized)
	}

	node.notify()
	node.notify()
	select {
	case <-link.Notifications():
	default:
		t.Fatal("no notification")
	}
	if err := link.Write(t.Context(), []byte("x")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got, err := link.Read(t.Context()); err != nil || string(got) != "fromRadio" {
		t.Fatalf("read %q: %v", got, err)
	}
	if got := node.events[len(node.events)-2:]; !slices.Equal(got, []string{"write toRadio", "read fromRadio"}) {
		t.Fatalf("used %v", got)
	}
	select {
	case <-link.Done():
		t.Fatalf("lost: %v", link.Err())
	default:
	}

	// An error of a live link is kept. A lost link replaces it with the loss.
	other := errors.New("something else")
	node.setup.readErr = other
	if _, err := link.Read(t.Context()); !errors.Is(err, other) {
		t.Fatalf("unexpected read error: %v", err)
	}
	node.setup.drop = true
	if _, err := link.Read(t.Context()); !errors.Is(err, winble.ErrDisconnected) {
		t.Fatalf("unexpected read error: %v", err)
	}
	if err := link.Write(t.Context(), []byte("x")); !errors.Is(err, winble.ErrDisconnected) {
		t.Fatalf("unexpected write error: %v", err)
	}
	<-link.Done()
	if !errors.Is(link.Err(), winble.ErrDisconnected) {
		t.Fatalf("unexpected reason: %v", link.Err())
	}

	for range 2 {
		if err := link.Close(t.Context()); err != nil {
			t.Fatalf("close: %v", err)
		}
	}
}

func TestWinbleResetHint(t *testing.T) {
	tests := []struct {
		name  string
		setup fakeWinbleSetup
		hint  bool
	}{
		{name: "never connects", setup: fakeWinbleSetup{connectErr: context.DeadlineExceeded}, hint: true},
		{name: "heard but silent", setup: fakeWinbleSetup{connectErr: errUnreachableRetried}, hint: true},
		{name: "not heard", setup: fakeWinbleSetup{connectErr: winble.ErrDeviceNotFound}},
		{name: "read times out", setup: fakeWinbleSetup{readErr: context.DeadlineExceeded}, hint: true},
		{name: "subscribing times out", setup: fakeWinbleSetup{notifyErr: context.DeadlineExceeded}, hint: true},
		{name: "services time out", setup: fakeWinbleSetup{servicesErr: context.DeadlineExceeded}},
		{name: "read fails", setup: fakeWinbleSetup{readErr: winble.ErrUnreachable}},
	}
	for _, tc := range tests {
		for _, paired := range []bool{true, false} {
			node := &fakeWinbleNode{paired: paired, setups: []fakeWinbleSetup{tc.setup}}

			_, err := newWinbleTestDialer(node, nil).Dial(t.Context())

			want := tc.hint && paired
			if err == nil || strings.Contains(err.Error(), winbleResetHint) != want {
				t.Errorf("%s, paired %t: unexpected error %v", tc.name, paired, err)
			}
		}
	}
}

// Listing services needs no pairing, so a refusal there is not about it.
func TestWinbleServicesRefused(t *testing.T) {
	for _, refusal := range []error{winble.ErrAccessDenied, winble.ErrWindowsAccessDenied} {
		for _, paired := range []bool{true, false} {
			node := &fakeWinbleNode{paired: paired, setups: []fakeWinbleSetup{{servicesErr: refusal}}}
			prompter := &fakePrompter{}
			dialer := newWinbleTestDialer(node, prompter)
			dialer.allowPairing()

			_, err := dialer.Dial(t.Context())

			userAction := new(UserActionError)
			if !errors.Is(err, refusal) || errors.Is(err, ErrAccessRefused) || errors.As(err, &userAction) {
				t.Errorf("%v, paired %t: unexpected error %v", refusal, paired, err)
			}
			if prompter.passkeys != 0 || prompter.forgets != 0 {
				t.Errorf("%v, paired %t: asked the user", refusal, paired)
			}
		}
	}
}

func TestWinbleDialerPairs(t *testing.T) {
	denied := fakeWinbleSetup{readErr: winble.ErrAccessDenied}
	const open = " connect services read fromNum notify fromNum"
	tests := []struct {
		name     string
		node     *fakeWinbleNode
		passkeys int
		forgets  int
		events   string
	}{
		{name: "with a PIN", node: &fakeWinbleNode{needsPIN: true}, passkeys: 1, events: "pair" + open},
		{
			name:   "pairing unavailable",
			node:   &fakeWinbleNode{pairErr: &winble.PairingUnavailableError{Err: errors.New("failed")}},
			events: "pair" + open,
		},
		{
			name:     "broken pairing is replaced",
			node:     &fakeWinbleNode{paired: true, needsPIN: true, setups: []fakeWinbleSetup{denied, {}}},
			passkeys: 1, forgets: 1, events: "connect services read fromNum forget pair" + open,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prompter := &fakePrompter{passkey: fakePIN}
			dialer := newWinbleTestDialer(tc.node, prompter)
			dialer.allowPairing()

			if _, err := dialer.Dial(t.Context()); err != nil {
				t.Fatalf("dial: %v", err)
			}

			if prompter.passkeys != tc.passkeys || prompter.forgets != tc.forgets {
				t.Fatalf("asked for the PIN %d times and to forget %d times", prompter.passkeys, prompter.forgets)
			}
			if got := strings.Join(tc.node.events, " "); got != tc.events {
				t.Fatalf("got events %q, want %q", got, tc.events)
			}
		})
	}
}

func TestWinbleDialerFindsTheAddress(t *testing.T) {
	var got string
	dialer := newWinbleDialer(bluetoothTestAddress, "", nil, func(_ context.Context, address string) (winbleNode, error) {
		got = address

		return nil, winble.ErrDeviceNotFound
	})

	_, err := dialer.Dial(t.Context())

	if !errors.Is(err, winble.ErrDeviceNotFound) || got != bluetoothTestAddress {
		t.Fatalf("looked for %q: %v", got, err)
	}
}

func TestWinbleTimeLimits(t *testing.T) {
	node := &fakeWinbleNode{}
	device := &winbleDevice{node: node, logger: slog.New(slog.DiscardHandler)}
	limits := dialerLimits{connect: 100 * time.Second, services: 200 * time.Second, access: 300 * time.Second}

	if _, err := device.open(t.Context(), limits); err != nil {
		t.Fatalf("open: %v", err)
	}

	const slack = 10 * time.Second
	for step, want := range map[string]time.Duration{
		"connect": limits.connect, "services": limits.services, "read": limits.access, "notify": limits.access,
	} {
		if got := node.limits[step]; got <= want-slack || got > want {
			t.Errorf("%s got %s, want %s", step, got, want)
		}
	}
}

func TestWinbleOpenCanceledDuring(t *testing.T) {
	for _, step := range []string{"connect", "services", "read", "notify"} {
		t.Run(step, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// The worst case: the link drops together with the cancellation.
			node := &fakeWinbleNode{onStep: func(current string) error {
				if current != step {
					return nil
				}
				cancel()

				return winble.ErrDisconnected
			}}
			device := &winbleDevice{node: node, logger: slog.New(slog.DiscardHandler)}

			link, err := device.open(ctx, defaultWinbleLimits)

			if link != nil || err == nil {
				t.Fatalf("got link %v and error %v", link, err)
			}
			if got := (&winbleBackend{}).classify(err); got != bluetoothErrorOther {
				t.Fatalf("got class %d: %v", got, err)
			}
			if node.closes != node.connections {
				t.Fatalf("closed %d of %d", node.closes, node.connections)
			}
		})
	}
}

func TestWinbleDisconnectWaits(t *testing.T) {
	tests := []struct {
		name string
		// dropsAfter is when the node stops being connected, 0 for never.
		dropsAfter time.Duration
		cancel     time.Duration
		stateErr   error
		want       time.Duration
	}{
		{name: "at once", dropsAfter: time.Nanosecond, want: 0},
		{name: "a little later", dropsAfter: 700 * time.Millisecond, want: 2 * winbleDisconnectPoll},
		{name: "never", want: winbleDisconnectWait},
		{name: "canceled", cancel: 200 * time.Millisecond, want: 200 * time.Millisecond},
		{name: "device gone", stateErr: winble.ErrDeviceNotFound},
		{name: "state fails", stateErr: errors.New("failed"), want: winbleDisconnectWait},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := &fakeWinbleNode{stateErr: tc.stateErr}
				node.connected.Store(tc.dropsAfter != time.Nanosecond)
				device := &winbleDevice{node: node, logger: slog.New(slog.DiscardHandler)}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.cancel > 0 {
					time.AfterFunc(tc.cancel, cancel)
				}
				if tc.dropsAfter > time.Nanosecond {
					time.AfterFunc(tc.dropsAfter, func() { node.connected.Store(false) })
				}
				started := time.Now()

				if err := device.disconnect(ctx); err != nil {
					t.Fatalf("disconnect: %v", err)
				}

				if got := time.Since(started); got != tc.want {
					t.Fatalf("waited %s, want %s", got, tc.want)
				}
			})
		})
	}
}

// Connecting over the dying link of the previous connection would fail, also for
// an unpaired node which isn't paired this time.
func TestWinbleDialerWaitsForThePreviousLink(t *testing.T) {
	tests := []struct {
		name      string
		connected bool
		unpaired  bool
		want      time.Duration
	}{
		{name: "still connected", connected: true, want: 2 * winbleDisconnectPoll},
		{name: "disconnected", want: 0},
		{name: "unpaired, still connected", connected: true, unpaired: true, want: 2 * winbleDisconnectPoll},
		{name: "unpaired, disconnected", unpaired: true, want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := &fakeWinbleNode{paired: !tc.unpaired}
				node.connected.Store(tc.connected)
				time.AfterFunc(700*time.Millisecond, func() { node.connected.Store(false) })
				started := time.Now()
				var waited time.Duration
				node.onStep = func(step string) error {
					if step == "connect" {
						waited = time.Since(started)
					}

					return nil
				}

				if _, err := newWinbleTestDialer(node, nil).Dial(t.Context()); err != nil {
					t.Fatalf("dial: %v", err)
				}
				if waited != tc.want {
					t.Fatalf("connected after %s, want %s", waited, tc.want)
				}
			})
		})
	}
}

// A canceled attempt must end while Close still waits for it, also if the node
// stays connected.
func TestWinbleCloseWhileConnecting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := &fakeWinbleNode{paired: true}
		node.connected.Store(true)
		entered := make(chan struct{})
		release := make(chan struct{})
		node.onStep = func(string) error {
			close(entered)
			<-release

			return context.Canceled
		}
		tr := NewBluetoothTransport(bluetoothTestAddress, "", nil)
		tr.dialer = newWinbleTestDialer(node, nil)
		result := make(chan error, 1)
		go func() { result <- tr.Connect(context.Background()) }()
		<-entered
		started := time.Now()
		// winble gives a canceled operation 2 s to end.
		time.AfterFunc(cancelGrace, func() { close(release) })

		_ = tr.Close()

		// Close gives up after bluetoothCloseTimeout, so less means the attempt ended.
		if got := time.Since(started); got != cancelGrace+winbleDisconnectWait || got >= bluetoothCloseTimeout {
			t.Fatalf("close took %s", got)
		}
		if err := <-result; !errors.Is(err, errBluetoothTransportClosed) {
			t.Fatalf("unexpected connect error: %v", err)
		}
	})
}

func TestExplainLoss(t *testing.T) {
	other := errors.New("something else")
	denied := errors.New("denied")
	reason := errors.New("lost")
	tests := []struct {
		name string
		err  error
		// lostAfter is when the loss is reported, 0 for never.
		lostAfter time.Duration
		canceled  bool
		// cancelAfter cancels ctx while waiting, lost reports the loss before.
		cancelAfter time.Duration
		lost        bool
		want        error
		waited      time.Duration
	}{
		{name: "no error", lostAfter: time.Millisecond},
		{name: "deadline", err: context.DeadlineExceeded, lostAfter: time.Millisecond, want: context.DeadlineExceeded},
		{name: "canceled", err: other, lostAfter: time.Millisecond, canceled: true, want: other},
		{name: "canceled and lost", err: other, lost: true, canceled: true, want: other},
		{name: "canceled while waiting", err: other, cancelAfter: 100 * time.Millisecond, want: other, waited: 100 * time.Millisecond},
		{name: "denied", err: denied, lostAfter: time.Millisecond, want: denied},
		{name: "loss reported later", err: other, lostAfter: 100 * time.Millisecond, want: reason, waited: 100 * time.Millisecond},
		{name: "link stays up", err: other, want: other, waited: lossReasonTimeout},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				connection, lose := context.WithCancelCause(context.Background())
				defer lose(nil)
				if tc.lostAfter > 0 {
					time.AfterFunc(tc.lostAfter, func() { lose(reason) })
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.canceled {
					cancel()
				}
				if tc.cancelAfter > 0 {
					time.AfterFunc(tc.cancelAfter, cancel)
				}
				if tc.lost {
					lose(reason)
				}
				started := time.Now()

				got := explainLoss(ctx, connection, tc.err, denied)
				// A wrong choice between two ready channels is random, so try often.
				for i := 0; tc.lost && i < 50 && errors.Is(got, tc.want); i++ {
					got = explainLoss(ctx, connection, tc.err, denied)
				}

				if !errors.Is(got, tc.want) || time.Since(started) != tc.waited {
					t.Fatalf("got %v after %s, want %v after %s", got, time.Since(started), tc.want, tc.waited)
				}
				time.Sleep(time.Second)
			})
		})
	}
}

func TestWinbleLinkDoesntWaitWhenDenied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		link := &winbleLink{connection: &fakeWinbleNode{lost: context.Background()}}
		started := time.Now()

		err := link.explain(t.Context(), winble.ErrAccessDenied)

		if !errors.Is(err, winble.ErrAccessDenied) || time.Since(started) != 0 {
			t.Fatalf("got %v after %s", err, time.Since(started))
		}
	})
}

// heardButSilent is what winble returns for a node which is heard but doesn't
// connect.
var errHeardButSilent = fmt.Errorf("connect to the node: %w", nearbyError{})

type nearbyError struct{}

func (nearbyError) Error() string { return "the node is nearby but doesn't connect" }

func (nearbyError) Unwrap() []error { return []error{winble.ErrUnreachable, context.DeadlineExceeded} }

func TestWinbleDialerLosses(t *testing.T) {
	tests := []struct {
		name  string
		setup fakeWinbleSetup
	}{
		{name: "dropped", setup: fakeWinbleSetup{servicesErr: winble.ErrDisconnected}},
		{name: "unreachable while the link is up", setup: fakeWinbleSetup{readErr: winble.ErrUnreachable}},
		{name: "unreachable until the limit", setup: fakeWinbleSetup{servicesErr: errUnreachableRetried}},
		{name: "heard but doesn't connect", setup: fakeWinbleSetup{connectErr: errHeardButSilent}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{tc.setup}}
			prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
			dialer := newWinbleTestDialer(node, prompter)

			// Background attempts never pause, only say what may be wrong.
			for attempt := 1; attempt <= 10; attempt++ {
				_, err := dialer.Dial(t.Context())
				userAction := new(UserActionError)
				if err == nil || errors.As(err, &userAction) {
					t.Fatalf("attempt %d: unexpected error %v", attempt, err)
				}
				noted := errors.Is(err, ErrPairingMayBeBroken)
				if noted != (attempt >= 3) {
					t.Fatalf("attempt %d: unexpected error %v", attempt, err)
				}
				if noted && strings.Contains(err.Error(), winbleResetHint) {
					t.Fatalf("two pieces of advice: %v", err)
				}
				if strings.Contains(err.Error(), "(") {
					t.Fatalf("details in the text: %v", err)
				}
			}

			dialer.allowPairing()
			_, err := dialer.Dial(t.Context())
			if !errors.Is(err, ErrPairingCanceled) || prompter.forgets != 1 {
				t.Fatalf("asked to forget %d times: %v", prompter.forgets, err)
			}
			// A decline starts over.
			dialer.allowPairing()
			if _, err := dialer.Dial(t.Context()); errors.Is(err, ErrPairingCanceled) || prompter.forgets != 1 {
				t.Fatalf("asked to forget %d times: %v", prompter.forgets, err)
			}
		})
	}
}

func TestWinbleDialerAsksOnTheThirdLoss(t *testing.T) {
	node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{{servicesErr: winble.ErrDisconnected}}}
	prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
	dialer := newWinbleTestDialer(node, prompter)

	for attempt := 1; attempt <= 3; attempt++ {
		dialer.allowPairing()
		_, _ = dialer.Dial(t.Context())
		if (prompter.forgets > 0) != (attempt == 3) {
			t.Fatalf("attempt %d: asked to forget %d times", attempt, prompter.forgets)
		}
	}
}

// An old request of the user doesn't let a later background attempt stop
// reconnecting with a question, however long the node was away.
func TestWinbleDialerOldRequestDoesNotAskAboutLosses(t *testing.T) {
	lost := fakeWinbleSetup{servicesErr: winble.ErrDisconnected}
	node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{{connectErr: winble.ErrDeviceNotFound}, lost}}
	prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
	dialer := newWinbleTestDialer(node, prompter)

	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); !errors.Is(err, winble.ErrDeviceNotFound) {
		t.Fatalf("unexpected error %v", err)
	}
	for attempt := 1; attempt <= 5; attempt++ {
		_, err := dialer.Dial(t.Context())
		if prompter.forgets != 0 || errors.Is(err, ErrPairingMayBeBroken) != (attempt >= 3) {
			t.Fatalf("attempt %d: asked to forget %d times: %v", attempt, prompter.forgets, err)
		}
	}

	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); !errors.Is(err, ErrPairingCanceled) || prompter.forgets != 1 {
		t.Fatalf("asked to forget %d times: %v", prompter.forgets, err)
	}
}

// Losses are forgotten after a success and after a new pairing.
func TestWinbleDialerForgetsLosses(t *testing.T) {
	drop := fakeWinbleSetup{servicesErr: winble.ErrDisconnected}
	tests := []struct {
		name  string
		reset func(node *fakeWinbleNode)
	}{
		{name: "success", reset: func(node *fakeWinbleNode) { node.setups = []fakeWinbleSetup{{}} }},
		{name: "new pairing", reset: func(node *fakeWinbleNode) { node.paired = false }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{drop}}
			prompter := &fakePrompter{passkey: fakePIN, forgetErr: ErrPairingCanceled}
			dialer := newWinbleTestDialer(node, prompter)
			dial := func() {
				dialer.allowPairing()
				_, _ = dialer.Dial(t.Context())
			}
			dial()
			dial()
			tc.reset(node)
			dial()
			node.setups = []fakeWinbleSetup{drop}

			dial()
			dial()

			if prompter.forgets != 0 {
				t.Fatalf("asked to forget %d times", prompter.forgets)
			}
		})
	}
}

// A node which isn't heard at all says nothing about the pairing.
func TestWinbleDialerNodeNotHeard(t *testing.T) {
	notHeard := fmt.Errorf("connect to the node: %w", winble.ErrDeviceNotFound)
	node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{{connectErr: notHeard}}}
	prompter := &fakePrompter{}
	dialer := newWinbleTestDialer(node, prompter)

	for range 5 {
		dialer.allowPairing()
		_, err := dialer.Dial(t.Context())
		if err == nil || err.Error() != notHeard.Error() || !errors.Is(err, winble.ErrDeviceNotFound) {
			t.Fatalf("unexpected error %v", err)
		}
	}
	if prompter.forgets != 0 || dialer.losses != 0 {
		t.Fatalf("counted %d losses, asked %d times", dialer.losses, prompter.forgets)
	}
}

func TestWinbleDialerAccessDeniedPausesInBackground(t *testing.T) {
	node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{{readErr: winble.ErrAccessDenied}}}

	_, err := newWinbleTestDialer(node, &fakePrompter{}).Dial(t.Context())

	userAction := new(UserActionError)
	if !errors.Is(err, ErrPairingBroken) || !errors.As(err, &userAction) {
		t.Fatalf("unexpected error %v", err)
	}
}

func TestWinbleDialerNeedsThePairingWhichFailed(t *testing.T) {
	unavailable := &winble.PairingUnavailableError{Err: errors.New("Windows reports Failed")}
	const want = "pairing failed (Windows reports Failed): connect again to retry"
	tests := []struct {
		name  string
		setup fakeWinbleSetup
		want  bool
	}{
		{name: "read refused", setup: fakeWinbleSetup{readErr: winble.ErrAccessDenied}, want: true},
		{name: "subscribing refused", setup: fakeWinbleSetup{notifyErr: winble.ErrAccessDenied}, want: true},
		// Maybe just a weak link, so the app has to keep trying.
		{name: "read times out", setup: fakeWinbleSetup{readErr: context.DeadlineExceeded}},
		{name: "subscribing times out", setup: fakeWinbleSetup{notifyErr: context.DeadlineExceeded}},
		{name: "read dropped", setup: fakeWinbleSetup{readErr: winble.ErrDisconnected}},
		{name: "services time out", setup: fakeWinbleSetup{servicesErr: context.DeadlineExceeded}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := &fakeWinbleNode{pairErr: unavailable, setups: []fakeWinbleSetup{tc.setup}}
			dialer := newWinbleTestDialer(node, &fakePrompter{})
			dialer.allowPairing()

			_, err := dialer.Dial(t.Context())

			userAction := new(UserActionError)
			if err == nil || errors.As(err, &userAction) != tc.want || (err.Error() == want) != tc.want {
				t.Fatalf("unexpected error %v", err)
			}
			if errors.Is(err, ErrAccessRefused) || tc.want && dialer.backend.classify(err) != bluetoothErrorOther {
				t.Fatalf("classified as its cause: %v", err)
			}
		})
	}
}

func TestWinbleSetupErrorTexts(t *testing.T) {
	detail := errors.New("Windows error 0x80070005")
	for _, sentinel := range []error{
		winble.ErrAdapterOff, winble.ErrUnreachable, winble.ErrDisconnected, winble.ErrServiceAccessDenied,
	} {
		err := describeSetupError(fmt.Errorf("list the services: %w (%w)", sentinel, detail), "it didn't")
		if strings.Contains(err.Error(), "(") || !errors.Is(err, sentinel) || !errors.Is(err, detail) {
			t.Errorf("unexpected error %v", err)
		}
	}
}

// What the user sees: background attempts offer to connect again, and that asks.
func TestWinbleTransportOffersToReplaceThePairing(t *testing.T) {
	node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{{servicesErr: winble.ErrDisconnected}}}
	prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
	tr := NewBluetoothTransport(bluetoothTestAddress, "", nil)
	tr.dialer = newWinbleTestDialer(node, prompter)

	for attempt := 1; attempt <= 4; attempt++ {
		err := tr.Connect(t.Context())
		if err == nil || errors.Is(err, ErrPairingMayBeBroken) != (attempt >= 3) {
			t.Fatalf("attempt %d: unexpected error %v", attempt, err)
		}
	}
	tr.AllowPairing()
	if err := tr.Connect(t.Context()); !errors.Is(err, ErrPairingCanceled) || prompter.forgets != 1 {
		t.Fatalf("asked to forget %d times: %v", prompter.forgets, err)
	}
}

// A request made while a background attempt runs counts for that attempt.
func TestWinbleRequestDuringAnAttemptAsksAtOnce(t *testing.T) {
	node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{{servicesErr: winble.ErrDisconnected}}}
	prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
	tr := NewBluetoothTransport(bluetoothTestAddress, "", nil)
	tr.dialer = newWinbleTestDialer(node, prompter)
	for range 3 {
		_ = tr.Connect(t.Context())
	}
	node.onStep = func(step string) error {
		if step == "services" {
			tr.AllowPairing()
		}

		return nil
	}

	if err := tr.Connect(t.Context()); !errors.Is(err, ErrPairingCanceled) || prompter.forgets != 1 {
		t.Fatalf("asked to forget %d times: %v", prompter.forgets, err)
	}
}

// Windows may show a dialog of its own for every pairing attempt.
func TestWinbleDialerPairsOncePerRequest(t *testing.T) {
	node := &fakeWinbleNode{pairErr: &winble.PairingUnavailableError{Err: errors.New("failed")}}
	dialer := newWinbleTestDialer(node, &fakePrompter{})
	pairs := func() int {
		n := 0
		for _, event := range node.events {
			if event == "pair" {
				n++
			}
		}

		return n
	}

	for range 5 {
		if _, err := dialer.Dial(t.Context()); err != nil {
			t.Fatalf("dial: %v", err)
		}
	}
	if got := pairs(); got != 0 {
		t.Fatalf("paired %d times in the background", got)
	}

	node.setups = []fakeWinbleSetup{{connectErr: errors.New("failed")}}
	dialer.allowPairing()
	for range 5 {
		if _, err := dialer.Dial(t.Context()); err == nil {
			t.Fatal("connected")
		}
	}
	if got := pairs(); got != 1 {
		t.Fatalf("paired %d times for one request", got)
	}

	dialer.allowPairing()
	_, _ = dialer.Dial(t.Context())
	if got := pairs(); got != 2 {
		t.Fatalf("paired %d times for two requests", got)
	}
}

func TestWinbleDialerUnpairedNodeWithPINInBackground(t *testing.T) {
	node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{{readErr: winble.ErrAccessDenied}}}
	prompter := &fakePrompter{passkey: fakePIN}
	dialer := newWinbleTestDialer(node, prompter)

	_, err := dialer.Dial(t.Context())

	userAction := new(UserActionError)
	if !errors.Is(err, ErrPairingNeeded) || errors.Is(err, ErrAccessRefused) || !errors.As(err, &userAction) {
		t.Fatalf("unexpected error %v", err)
	}
	if slices.Contains(node.events, "pair") || prompter.passkeys != 0 {
		t.Fatalf("paired: %v", node.events)
	}

	node.setups = []fakeWinbleSetup{{}}
	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); err != nil || prompter.passkeys != 1 {
		t.Fatalf("asked for the PIN %d times: %v", prompter.passkeys, err)
	}
}

// The node may be turned on only after Save.
func TestWinbleDialerRequestOutlastsAbsentNode(t *testing.T) {
	node := &fakeWinbleNode{needsPIN: true}
	prompter := &fakePrompter{passkey: fakePIN}
	found := false
	dialer := newWinbleFinderDialer(prompter, func(context.Context, string) (winbleNode, error) {
		if !found {
			return nil, winble.ErrDeviceNotFound
		}

		return node, nil
	})
	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); !errors.Is(err, winble.ErrDeviceNotFound) {
		t.Fatalf("unexpected error %v", err)
	}

	found = true
	if _, err := dialer.Dial(t.Context()); err != nil || prompter.passkeys != 1 {
		t.Fatalf("asked for the PIN %d times: %v", prompter.passkeys, err)
	}
}

// The user declined a dialog of Windows.
func TestWinbleDialerPairingCanceled(t *testing.T) {
	node := &fakeWinbleNode{pairErr: winble.ErrPairingCanceled}
	dialer := newWinbleTestDialer(node, &fakePrompter{})
	dialer.allowPairing()

	_, err := dialer.Dial(t.Context())

	userAction := new(UserActionError)
	if !errors.Is(err, ErrPairingCanceled) || !errors.As(err, &userAction) {
		t.Fatalf("unexpected error %v", err)
	}
	if slices.Contains(node.events, "connect") {
		t.Fatalf("connected: %v", node.events)
	}
}

func TestWinbleDialerCanceledPairingKeepsTheRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	node := &fakeWinbleNode{needsPIN: true}
	node.onPair = func() error {
		cancel()

		return ctx.Err()
	}
	prompter := &fakePrompter{passkey: fakePIN}
	dialer := newWinbleTestDialer(node, prompter)
	dialer.allowPairing()
	if _, err := dialer.Dial(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error %v", err)
	}

	node.onPair = nil
	if _, err := dialer.Dial(t.Context()); err != nil || prompter.passkeys != 1 {
		t.Fatalf("asked for the PIN %d times: %v", prompter.passkeys, err)
	}
}

// A request made during an attempt is used by its pairing, but it may still ask
// to replace that pairing, and then has to make the new one.
func TestWinbleDialerReplacesAPairingOfTheSameRequest(t *testing.T) {
	node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{
		{connectErr: errors.New("failed")}, {readErr: winble.ErrAccessDenied}, {},
	}}
	prompter := &fakePrompter{passkey: fakePIN}
	var dialer *pairingDialer
	during := true
	dialer = newWinbleFinderDialer(prompter, func(context.Context, string) (winbleNode, error) {
		if during {
			during = false
			dialer.allowPairing()
		}

		return node, nil
	})
	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); err == nil {
		t.Fatal("connected")
	}

	if _, err := dialer.Dial(t.Context()); err != nil || prompter.forgets != 1 || prompter.passkeys != 2 {
		t.Fatalf("asked to forget %d times and for the PIN %d times: %v", prompter.forgets, prompter.passkeys, err)
	}
}

// A request which is old by now doesn't stop reconnecting with a question.
func TestWinbleDialerOldRequestDoesNotAskAboutRefusal(t *testing.T) {
	node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{
		{connectErr: winble.ErrDeviceNotFound}, {readErr: winble.ErrAccessDenied},
	}}
	prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
	dialer := newWinbleTestDialer(node, prompter)
	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); !errors.Is(err, winble.ErrDeviceNotFound) {
		t.Fatalf("unexpected error %v", err)
	}

	_, err := dialer.Dial(t.Context())

	userAction := new(UserActionError)
	if !errors.Is(err, ErrPairingBroken) || !errors.As(err, &userAction) || prompter.forgets != 0 {
		t.Fatalf("asked to forget %d times: %v", prompter.forgets, err)
	}
	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); !errors.Is(err, ErrPairingCanceled) || prompter.forgets != 1 {
		t.Fatalf("asked to forget %d times: %v", prompter.forgets, err)
	}
}

// Retrying on an old Windows never helps.
func TestWinbleDialerUnsupportedWindowsPauses(t *testing.T) {
	dialer := newWinbleFinderDialer(nil, func(context.Context, string) (winbleNode, error) {
		return nil, fmt.Errorf("%w (this is build 15063)", winble.ErrUnsupportedWindows)
	})

	_, err := dialer.Dial(t.Context())

	userAction := new(UserActionError)
	if !errors.Is(err, winble.ErrUnsupportedWindows) || !errors.As(err, &userAction) {
		t.Fatalf("unexpected error %v", err)
	}
}

// A node whose pairing was removed may fail in other ways than by refusing
// access. A weak link does the same, so reconnecting goes on.
func TestWinbleDialerOffersToPairAfterFailures(t *testing.T) {
	tests := []struct {
		name  string
		setup fakeWinbleSetup
	}{
		{name: "dropped while connecting", setup: fakeWinbleSetup{connectErr: winble.ErrDisconnected}},
		{name: "loss", setup: fakeWinbleSetup{servicesErr: winble.ErrDisconnected}},
		{name: "unreachable", setup: fakeWinbleSetup{readErr: winble.ErrUnreachable}},
		{name: "time limit of the services", setup: fakeWinbleSetup{servicesErr: context.DeadlineExceeded}},
		{name: "time limit of the access check", setup: fakeWinbleSetup{readErr: context.DeadlineExceeded}},
		{name: "time limit of subscribing", setup: fakeWinbleSetup{notifyErr: context.DeadlineExceeded}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{tc.setup}}
				prompter := &fakePrompter{passkey: fakePIN}
				dialer := newWinbleTestDialer(node, prompter)

				for attempt := 1; attempt <= 6; attempt++ {
					_, err := dialer.Dial(t.Context())
					userAction := new(UserActionError)
					if err == nil || errors.As(err, &userAction) {
						t.Fatalf("attempt %d: unexpected error %v", attempt, err)
					}
					if errors.Is(err, ErrPairingMayBeNeeded) != (attempt >= 3) || errors.Is(err, ErrPairingMayBeBroken) {
						t.Fatalf("attempt %d: unexpected error %v", attempt, err)
					}
					if strings.Contains(err.Error(), winbleResetHint) || strings.Contains(err.Error(), "(") {
						t.Fatalf("attempt %d: unexpected text %v", attempt, err)
					}
				}
				if slices.Contains(node.events, "pair") {
					t.Fatalf("paired in the background: %v", node.events)
				}

				dialer.allowPairing()
				_, _ = dialer.Dial(t.Context())
				if !slices.Contains(node.events, "pair") || prompter.passkeys != 1 {
					t.Fatalf("asked for the PIN %d times: %v", prompter.passkeys, node.events)
				}
			})
		})
	}
}

// The offer to pair needs failures of unpaired attempts in a row.
func TestWinbleDialerOfferToPairStartsOver(t *testing.T) {
	lost := fakeWinbleSetup{servicesErr: winble.ErrDisconnected}
	tests := []struct {
		name  string
		setup fakeWinbleSetup
		// paired makes the node paired for this attempt.
		paired, request, canceled bool
		// findErr fails the search for the node.
		findErr error
	}{
		{name: "not found by the search", findErr: winble.ErrDeviceNotFound},
		{name: "not found", setup: fakeWinbleSetup{connectErr: winble.ErrDeviceNotFound}},
		{name: "doesn't connect", setup: fakeWinbleSetup{connectErr: errHeardButSilent}},
		{name: "connecting times out", setup: fakeWinbleSetup{connectErr: context.DeadlineExceeded}},
		{name: "adapter off", setup: fakeWinbleSetup{servicesErr: winble.ErrAdapterOff}},
		{name: "success"},
		{name: "paired", setup: lost, paired: true},
		{name: "pairing attempt", setup: lost, request: true},
		{name: "canceled", setup: lost, canceled: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := &fakeWinbleNode{setups: []fakeWinbleSetup{lost}}
				var findErr error
				dialer := newWinbleFinderDialer(&fakePrompter{}, func(context.Context, string) (winbleNode, error) {
					return node, findErr
				})
				dial := func(ctx context.Context) {
					t.Helper()
					if _, err := dialer.Dial(ctx); errors.Is(err, ErrPairingMayBeNeeded) {
						t.Fatalf("offered too early: %v", err)
					}
				}
				dial(t.Context())
				dial(t.Context())

				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				node.setups = []fakeWinbleSetup{tc.setup}
				node.paired = tc.paired
				if tc.request {
					// Pairing fails without asking, the loss comes after it.
					node.pairErr = &winble.PairingUnavailableError{Err: errors.New("failed")}
					dialer.allowPairing()
				}
				if tc.canceled {
					node.onStep = func(string) error {
						cancel()

						return nil
					}
				}
				findErr = tc.findErr
				dial(ctx)

				findErr = nil
				node.setups, node.paired, node.onStep = []fakeWinbleSetup{lost}, false, nil
				dial(t.Context())
				dial(t.Context())
			})
		})
	}
}

func TestWinbleDialerPairedNodeGetsNoOfferToPair(t *testing.T) {
	node := &fakeWinbleNode{paired: true, setups: []fakeWinbleSetup{{readErr: context.DeadlineExceeded}}}
	dialer := newWinbleTestDialer(node, &fakePrompter{})

	for attempt := 1; attempt <= 6; attempt++ {
		_, err := dialer.Dial(t.Context())
		userAction := new(UserActionError)
		if err == nil || errors.As(err, &userAction) ||
			errors.Is(err, ErrPairingMayBeNeeded) || errors.Is(err, ErrPairingMayBeBroken) {
			t.Fatalf("attempt %d: unexpected error %v", attempt, err)
		}
	}
}

// ATT Request Not Supported says nothing about the pairing, however often it
// comes.
func TestWinbleTransportRequestNotSupported(t *testing.T) {
	setups := map[string]fakeWinbleSetup{
		"read":   {readErr: winble.ErrRequestNotSupported},
		"notify": {notifyErr: winble.ErrRequestNotSupported},
	}
	for name, setup := range setups {
		for _, paired := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, paired %t", name, paired), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					node := &fakeWinbleNode{paired: paired, setups: []fakeWinbleSetup{setup}}
					prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
					tr := NewBluetoothTransport(bluetoothTestAddress, "", nil)
					tr.dialer = newWinbleTestDialer(node, prompter)

					for attempt := 1; attempt <= maxWinbleLostSetups+2; attempt++ {
						// A paired node would be asked about only on request.
						if paired {
							tr.AllowPairing()
						}
						err := tr.Connect(t.Context())
						userAction := new(UserActionError)
						if !errors.Is(err, winble.ErrRequestNotSupported) || errors.As(err, &userAction) ||
							errors.Is(err, ErrPairingMayBeNeeded) || errors.Is(err, ErrPairingMayBeBroken) {
							t.Fatalf("attempt %d: unexpected error %v", attempt, err)
						}
					}
					if prompter.forgets != 0 || prompter.passkeys != 0 {
						t.Fatal("asked the user")
					}
				})
			})
		}
	}
}

// A loss right after the answer is still a loss.
func TestWinbleDialerRequestNotSupportedThenLost(t *testing.T) {
	setup := fakeWinbleSetup{readErr: winble.ErrRequestNotSupported, drop: true}
	for paired, want := range map[bool]error{true: ErrPairingMayBeBroken, false: ErrPairingMayBeNeeded} {
		synctest.Test(t, func(t *testing.T) {
			node := &fakeWinbleNode{paired: paired, setups: []fakeWinbleSetup{setup}}
			dialer := newWinbleTestDialer(node, &fakePrompter{})

			for attempt := 1; attempt <= maxWinbleLostSetups; attempt++ {
				_, err := dialer.Dial(t.Context())
				if !errors.Is(err, winble.ErrDisconnected) ||
					errors.Is(err, want) != (attempt == maxWinbleLostSetups) {
					t.Fatalf("paired %t, attempt %d: unexpected error %v", paired, attempt, err)
				}
			}
		})
	}
}

// refusedForLong is a node with a PIN whose link stays up after it has refused
// access, longer than disconnect waits for.
func refusedForLong(onRefusal func()) *fakeWinbleNode {
	node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{{readErr: winble.ErrAccessDenied}, {}}}
	node.onStep = func(step string) error {
		if step == "read" && node.connections == 1 {
			node.connected.Store(true)
			onRefusal()
			time.AfterFunc(2*winbleDisconnectWait+time.Second, func() { node.connected.Store(false) })
		}

		return nil
	}

	return node
}

func TestWinbleDialerWaitsOnceForTheRefusedLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dialer := newWinbleTestDialer(refusedForLong(func() {}), &fakePrompter{})
		started := time.Now()

		_, err := dialer.Dial(t.Context())

		if got := time.Since(started); !errors.Is(err, ErrPairingNeeded) || got != winbleDisconnectWait {
			t.Fatalf("ended after %s: %v", got, err)
		}
	})
}

// A request made while the link of a refused attempt drops leads to a question,
// in this attempt or in the next one.
func TestWinbleDialerLateRequestForTheRefusedLink(t *testing.T) {
	for _, after := range []time.Duration{winbleDisconnectWait - time.Millisecond, winbleDisconnectWait + time.Second} {
		synctest.Test(t, func(t *testing.T) {
			prompter := &fakePrompter{passkey: fakePIN}
			var dialer *pairingDialer
			node := refusedForLong(func() { time.AfterFunc(after, func() { dialer.allowPairing() }) })
			dialer = newWinbleTestDialer(node, prompter)

			_, err := dialer.Dial(t.Context())
			if err != nil {
				time.Sleep(time.Minute)
				_, err = dialer.Dial(t.Context())
			}

			if err != nil || prompter.passkeys != 1 {
				t.Fatalf("request after %s: asked for the PIN %d times: %v", after, prompter.passkeys, err)
			}
		})
	}
}

// lateRequestBackend runs onClose when an attempt is over, which is after it has
// decided what to report.
type lateRequestBackend struct {
	bluetoothBackend
	fresh   bool
	onClose func()
}

func (b *lateRequestBackend) needsFreshRequest() bool { return b.fresh }

func (b *lateRequestBackend) openSession(ctx context.Context) (bluetoothSession, error) {
	session, err := b.bluetoothBackend.openSession(ctx)

	return &lateRequestSession{bluetoothSession: session, onClose: b.onClose}, err
}

type lateRequestSession struct {
	bluetoothSession
	onClose func()
}

func (s *lateRequestSession) close() {
	s.onClose()
	s.bluetoothSession.close()
}

func TestPairingDialerRequestAtTheEndOfAnAttempt(t *testing.T) {
	// Without needing a fresh request the pairing starts, and finds no permission
	// to ask.
	for _, fresh := range []bool{true, false} {
		for _, requested := range []bool{true, false} {
			synctest.Test(t, func(t *testing.T) {
				node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{{readErr: winble.ErrAccessDenied}, {}}}
				if !fresh {
					node.setups = []fakeWinbleSetup{{}}
				}
				prompter := &fakePrompter{passkey: fakePIN}
				dialer := newWinbleTestDialer(node, prompter)
				request := requested
				dialer.backend = &lateRequestBackend{bluetoothBackend: dialer.backend, fresh: fresh, onClose: func() {
					if request {
						request = false
						dialer.allowPairing()
					}
				}}

				if _, err := dialer.Dial(t.Context()); !errors.Is(err, ErrPairingNeeded) {
					t.Fatalf("fresh %t: unexpected error %v", fresh, err)
				}
				if got := dialer.canAsk(); got != requested {
					t.Fatalf("fresh %t, requested %t: may ask %t", fresh, requested, got)
				}
				if requested {
					if _, err := dialer.Dial(t.Context()); err != nil || prompter.passkeys != 1 {
						t.Fatalf("fresh %t: asked for the PIN %d times: %v", fresh, prompter.passkeys, err)
					}
				}
			})
		}
	}
}

// After a new pairing fails to connect, one bounded wait for the link follows,
// also if the attempt is canceled.
func TestWinbleDialerReopenFailsWhileLinkStays(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{
				{readErr: winble.ErrAccessDenied}, {readErr: winble.ErrUnreachable},
			}}
			dialer := newWinbleTestDialer(node, &fakePrompter{passkey: fakePIN})
			var ended time.Time
			node.onStep = func(step string) error {
				if step != "read" {
					return nil
				}
				if node.connections == 1 {
					dialer.allowPairing()

					return nil
				}
				node.connected.Store(true)
				ended = time.Now()
				if canceled {
					cancel()
				}

				return nil
			}

			_, err := dialer.Dial(ctx)

			want := winbleDisconnectWait
			if !canceled {
				// The failure of a live link is kept after waiting for a loss.
				want += lossReasonTimeout
			}
			if got := time.Since(ended); err == nil || node.connections != 2 || got != want {
				t.Fatalf("canceled %t: ended %s after the failure: %v", canceled, got, err)
			}
		})
	}
}

// A request which comes after pairing was skipped must not be lost.
func TestWinbleDialerRequestAfterSkippedPairing(t *testing.T) {
	synctest.Test(t, testWinbleRequestAfterSkippedPairing)
}

func testWinbleRequestAfterSkippedPairing(t *testing.T) {
	const check = "connect services read fromNum"
	node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{{readErr: winble.ErrAccessDenied}, {}}}
	prompter := &fakePrompter{passkey: fakePIN}
	dialer := newWinbleTestDialer(node, prompter)
	node.onStep = func(step string) error {
		if step == "services" && node.connections == 1 {
			dialer.allowPairing()
			// The link of the refused attempt stays up for a while.
			node.connected.Store(true)
			time.AfterFunc(700*time.Millisecond, func() { node.connected.Store(false) })
		}

		return nil
	}
	node.onPair = func() error {
		if node.connected.Load() {
			t.Error("paired over the previous link")
		}

		return nil
	}

	if _, err := dialer.Dial(t.Context()); err != nil || prompter.passkeys != 1 {
		t.Fatalf("asked for the PIN %d times: %v", prompter.passkeys, err)
	}
	if got, want := strings.Join(node.events, " "), check+" pair "+check+" notify fromNum"; got != want {
		t.Fatalf("got events %q, want %q", got, want)
	}
}

// The link of a refused attempt may take seconds to drop. A request made meanwhile
// must not be lost either.
func TestWinbleDialerRequestWhileTheRefusedLinkDrops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{{readErr: winble.ErrAccessDenied}, {}}}
		prompter := &fakePrompter{passkey: fakePIN}
		dialer := newWinbleTestDialer(node, prompter)
		node.onStep = func(step string) error {
			if step == "read" && node.connections == 1 {
				node.connected.Store(true)
				time.AfterFunc(300*time.Millisecond, dialer.allowPairing)
				time.AfterFunc(700*time.Millisecond, func() { node.connected.Store(false) })
			}

			return nil
		}

		if _, err := dialer.Dial(t.Context()); err != nil || prompter.passkeys != 1 {
			t.Fatalf("asked for the PIN %d times: %v", prompter.passkeys, err)
		}
	})
}

// Close waits a limited time for a canceled attempt, so only the last wait for the
// link may go on after that.
func TestWinbleDialerCanceledWhileTheRefusedLinkDrops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		node := &fakeWinbleNode{needsPIN: true, setups: []fakeWinbleSetup{{readErr: winble.ErrAccessDenied}}}
		dialer := newWinbleTestDialer(node, &fakePrompter{})
		var canceled time.Time
		node.onStep = func(step string) error {
			if step == "read" {
				node.connected.Store(true)
				time.AfterFunc(100*time.Millisecond, func() {
					canceled = time.Now()
					cancel()
				})
			}

			return nil
		}

		_, err := dialer.Dial(ctx)

		if got := time.Since(canceled); err == nil || got != winbleDisconnectWait {
			t.Fatalf("ended %s after the cancellation: %v", got, err)
		}
	})
}

// Requests which keep coming don't make an attempt pair again and again.
func TestWinbleDialerPairsOncePerAttempt(t *testing.T) {
	node := &fakeWinbleNode{
		pairErr: &winble.PairingUnavailableError{Err: errors.New("failed")},
		setups:  []fakeWinbleSetup{{readErr: winble.ErrAccessDenied}},
	}
	dialer := newWinbleTestDialer(node, &fakePrompter{})
	node.onStep = func(string) error {
		dialer.allowPairing()

		return nil
	}

	_, err := dialer.Dial(t.Context())

	userAction := new(UserActionError)
	if !errors.As(err, &userAction) || node.connections != 2 {
		t.Fatalf("connected %d times: %v", node.connections, err)
	}
}

// Without a pairing operation there was no dialog, so the request is still good.
func TestWinbleDialerPairingNotStarted(t *testing.T) {
	for _, cause := range []error{winble.ErrAdapterOff, winble.ErrDeviceNotFound} {
		for _, started := range []bool{false, true} {
			node := &fakeWinbleNode{needsPIN: true, pairErr: cause}
			if !started {
				node.pairErr = &winble.PairingNotStartedError{Err: cause}
			}
			prompter := &fakePrompter{passkey: fakePIN}
			dialer := newWinbleTestDialer(node, prompter)
			dialer.allowPairing()
			_, err := dialer.Dial(t.Context())
			userAction := new(UserActionError)
			if !errors.Is(err, cause) || errors.As(err, &userAction) || err.Error() != cause.Error() {
				t.Fatalf("%v, started %t: unexpected error %v", cause, started, err)
			}

			node.pairErr = nil
			_, _ = dialer.Dial(t.Context())

			want := 1
			if started {
				want = 0
			}
			if prompter.passkeys != want {
				t.Errorf("%v, started %t: asked for the PIN %d times", cause, started, prompter.passkeys)
			}
		}
	}
}

// A request is over after a success, although no pairing has used it up.
func TestWinbleDialerNoPairingAfterSuccess(t *testing.T) {
	node := &fakeWinbleNode{paired: true}
	dialer := newWinbleTestDialer(node, &fakePrompter{})
	dialer.allowPairing()
	if _, err := dialer.Dial(t.Context()); err != nil {
		t.Fatalf("dial: %v", err)
	}

	node.paired = false
	if _, err := dialer.Dial(t.Context()); err != nil {
		t.Fatalf("dial: %v", err)
	}
	if slices.Contains(node.events, "pair") {
		t.Fatalf("paired: %v", node.events)
	}
}

// A request made before the pairing of an attempt starts is used up by it.
func TestWinbleDialerPairingUsesUpALateRequest(t *testing.T) {
	node := &fakeWinbleNode{
		pairErr: &winble.PairingUnavailableError{Err: errors.New("failed")},
		setups:  []fakeWinbleSetup{{connectErr: errors.New("failed")}},
	}
	var dialer *pairingDialer
	during := true
	dialer = newWinbleFinderDialer(&fakePrompter{}, func(context.Context, string) (winbleNode, error) {
		if during {
			during = false
			dialer.allowPairing()
		}

		return node, nil
	})
	dialer.allowPairing()

	for range 3 {
		_, _ = dialer.Dial(t.Context())
	}

	if got := strings.Join(node.events, " "); got != "pair connect connect connect" {
		t.Fatalf("got events %q", got)
	}
}

// These failures are not about a pairing.
func TestWinbleDialerNoOfferToPairForTheService(t *testing.T) {
	for _, cause := range []error{
		winble.ErrServiceAccessDenied,
		&winble.MissingAttributeError{Text: "the node has no characteristic x"},
	} {
		synctest.Test(t, func(t *testing.T) {
			node := &fakeWinbleNode{setups: []fakeWinbleSetup{{servicesErr: cause}}}
			dialer := newWinbleTestDialer(node, &fakePrompter{})

			for attempt := 1; attempt <= 6; attempt++ {
				_, err := dialer.Dial(t.Context())
				if !errors.Is(err, cause) || errors.Is(err, ErrPairingMayBeNeeded) || err.Error() != cause.Error() {
					t.Fatalf("attempt %d: unexpected error %v", attempt, err)
				}
			}
		})
	}
}

// Neither offer counts failures across an attempt which says something else.
func TestWinbleDialerCountsStartOver(t *testing.T) {
	broken := errors.New("no state")
	tests := []struct {
		name string
		// paired is the pairing of the other attempts.
		paired bool
		// between is what the third attempt sees.
		between func(node *fakeWinbleNode)
	}{
		{name: "state not read", between: func(node *fakeWinbleNode) { node.stateErr = broken }},
		{name: "pairing gone", paired: true, between: func(node *fakeWinbleNode) { node.paired = false }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := &fakeWinbleNode{setups: []fakeWinbleSetup{{servicesErr: winble.ErrDisconnected}}}
				dialer := newWinbleTestDialer(node, &fakePrompter{})

				for attempt := 1; attempt <= 4; attempt++ {
					node.paired, node.stateErr = tc.paired, nil
					if attempt == 3 {
						tc.between(node)
					}
					_, err := dialer.Dial(t.Context())
					if errors.Is(err, ErrPairingMayBeNeeded) || errors.Is(err, ErrPairingMayBeBroken) {
						t.Fatalf("attempt %d: offered too early: %v", attempt, err)
					}
				}
			})
		})
	}
}
