package transport

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bluez"
	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

func newBluezNode() *bluezfake.Node {
	return &bluezfake.Node{
		Address: bluetoothTestAddress,
		Name:    "Meshtastic_eeff",
		OnWrite: func(payload []byte) [][]byte { return [][]byte{append([]byte("re:"), payload...)} },
	}
}

func newBluezTransport(limits dialerLimits) *BluetoothTransport {
	tr := NewBluetoothTransport(bluetoothTestAddress, "", nil)
	dialer, _ := tr.dialer.(*pairingDialer)
	dialer.limits = limits

	return tr
}

func TestBluezTransportExchangesData(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.Hidden = true
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatalf("connect: %v", err)
	}

	if err := tr.WriteFrame(t.Context(), []byte("want_config")); err != nil {
		t.Fatalf("write: %v", err)
	}
	expectFrames(t, tr, [][]byte{[]byte("re:want_config")})
	service.Queue(node, []byte("message"))
	expectFrames(t, tr, [][]byte{[]byte("message")})

	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if service.Flag(node, "Connected") {
		t.Fatal("the node is still connected after close")
	}
}

func TestBluezTransportReconnectsAfterDisconnect(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)

	for range 3 {
		if err := tr.Connect(t.Context()); err != nil {
			t.Fatalf("connect: %v", err)
		}
		service.Drop(node)
		if _, err := readBluetoothFrame(t, tr); !errors.Is(err, bluez.ErrDisconnected) {
			t.Fatalf("unexpected read error: %v", err)
		}
		_ = tr.Close()
	}
}

// A drop fails a running read before BlueZ reports the reason. The reason is what
// helps to understand the problem.
func TestBluezTransportReportsWhyLinkWasLostWhileReading(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.LostWhileReading = true
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatalf("connect: %v", err)
	}

	_, err := readBluetoothFrame(t, tr)
	reason := new(bluez.DisconnectError)
	if !errors.As(err, reason) || reason.Reason != "Timeout" {
		t.Fatalf("unexpected read error: %v", err)
	}
	_ = tr.Close()
}

// openBluezOperation starts a read or a write which the node leaves unanswered,
// and returns once BlueZ has it.
func openBluezOperation(
	t *testing.T, service *bluezfake.Service, node *bluezfake.Node, name string, start func() error,
) <-chan error {
	t.Helper()
	method := map[string]string{"read": "ReadValue char0002", "write": "WriteValue"}[name]
	calls := service.Calls(method)
	service.StopAnswering(node)
	result := make(chan error, 1)
	go func() { result <- start() }()
	waitUntil(t, "the open "+name, func() bool { return service.Calls(method) > calls })

	return result
}

func waitForResult(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(bluetoothTestTimeout):
		t.Fatal("the operation didn't end")

		return nil
	}
}

// BlueZ never answers what was open when it removed the device. The link is used
// without a transport, which would end it by closing.
func TestBluezLinkEndsOpenOperationOnRemoval(t *testing.T) {
	for _, name := range []string{"read", "write"} {
		t.Run(name, func(t *testing.T) {
			service := bluezfake.Start(t)
			node := newBluezNode()
			service.AddNode(node)
			link, err := newBluetoothDialer(bluetoothTestAddress, "", nil).Dial(t.Context())
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			t.Cleanup(func() { _ = closeBluetoothLink(link) })
			result := openBluezOperation(t, service, node, name, func() error {
				if name == "write" {
					return link.Write(context.Background(), []byte("x"))
				}
				_, err := link.Read(context.Background())

				return err
			})

			service.Remove(node)

			if err := waitForResult(t, result); !errors.Is(err, bluez.ErrDisconnected) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// BlueZ may fail an open operation right after it reported the loss. The reason
// of the loss is what helps, whichever arrives first.
func TestBluezTransportReportsReasonOfLossWithFailedOperation(t *testing.T) {
	for _, name := range []string{"read", "write"} {
		for i := range 40 {
			t.Run(fmt.Sprintf("%s %d", name, i), func(t *testing.T) {
				service := bluezfake.Start(t)
				node := newBluezNode()
				service.AddNode(node)
				tr := newBluezTransport(defaultBluezLimits)
				if err := tr.Connect(t.Context()); err != nil {
					t.Fatalf("connect: %v", err)
				}
				t.Cleanup(func() { _ = tr.Close() })
				waitUntil(t, "the initial drain", func() bool { return service.Calls("ReadValue char0002") > 0 })
				var result <-chan error
				if name == "write" {
					result = openBluezOperation(t, service, node, name, func() error {
						return tr.WriteFrame(context.Background(), []byte("x"))
					})
				} else {
					calls := service.Calls("ReadValue char0002")
					service.StopAnswering(node)
					service.Queue(node, []byte("message"))
					waitUntil(t, "the open read", func() bool { return service.Calls("ReadValue char0002") > calls })
				}

				service.DropFor(node, bluezfake.ReasonTimeout)
				service.FailUnanswered(node)

				expectTimeout := func(err error) {
					if reason := new(bluez.DisconnectError); !errors.As(err, reason) || reason.Reason != "Timeout" {
						t.Fatalf("unexpected error: %v", err)
					}
				}
				_, err := readBluetoothFrame(t, tr)
				expectTimeout(err)
				if result != nil {
					expectTimeout(waitForResult(t, result))
				}
			})
		}
	}
}

func TestBluezTransportReportsWhyLinkWasLostWhileConnecting(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.PairedWithoutPIN = true
	node.LostBeforeServices = true
	service.AddNode(node)

	err := newBluezTransport(defaultBluezLimits).Connect(t.Context())
	reason := new(bluez.DisconnectError)
	if !errors.As(err, reason) || reason.Reason != "Timeout" {
		t.Fatalf("unexpected connect error: %v", err)
	}
}

// An error of the node itself must not be delayed or replaced for long.
func TestBluezLinkKeepsErrorOfLiveConnection(t *testing.T) {
	want := errors.New("read failed")
	link := &bluezLink{connection: t.Context()}
	if err := link.explain(t.Context(), want); !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}

	started := time.Now()
	denied := bluez.ErrAccessDenied
	if err := link.explain(t.Context(), denied); !errors.Is(err, denied) || time.Since(started) >= lossReasonTimeout {
		t.Fatalf("got %v after %s", err, time.Since(started))
	}
}

func TestBluezTransportConnectFailures(t *testing.T) {
	short := defaultBluezLimits
	short.find, short.connect = 200*time.Millisecond, 200*time.Millisecond
	tests := []struct {
		name  string
		setup func(service *bluezfake.Service, node *bluezfake.Node)
		want  error
	}{
		{name: "not nearby", want: bluez.ErrDeviceNotFound, setup: func(_ *bluezfake.Service, n *bluezfake.Node) { n.Unreachable = true }},
		{name: "doesn't respond", setup: func(_ *bluezfake.Service, n *bluezfake.Node) { n.ConnectHangs = true }},
		{name: "access refused", want: ErrAccessRefused, setup: func(_ *bluezfake.Service, n *bluezfake.Node) { n.Refuse = true }},
		{name: "turned off", want: bluez.ErrAdapterOff, setup: func(s *bluezfake.Service, _ *bluezfake.Node) { s.SetPowered(false) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service := bluezfake.Start(t)
			node := newBluezNode()
			tc.setup(service, node)
			service.AddNode(node)

			err := newBluezTransport(short).Connect(t.Context())
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
			if service.Flag(node, "Connected") {
				t.Fatal("the node was left connected")
			}
		})
	}
}

func TestBluezTransportCloseWhileConnecting(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.ConnectHangs = true
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)

	result := make(chan error, 1)
	go func() { result <- tr.Connect(context.Background()) }()
	waitUntil(t, "the connection attempt", func() bool { return service.Calls("Connect") > 0 })
	started := time.Now()
	_ = tr.Close()
	if err := <-result; !errors.Is(err, errBluetoothTransportClosed) {
		t.Fatalf("unexpected connect error: %v", err)
	}
	if elapsed := time.Since(started); elapsed > bluetoothCloseTimeout {
		t.Fatalf("close took %s", elapsed)
	}
}

func TestBluezTransportPairing(t *testing.T) {
	const pin, passkey = "012345", 12345
	tests := []struct {
		name     string
		pairing  bluezfake.NodePairing
		prompter fakePrompter
		// background is an attempt that the user didn't start.
		background bool
		attempts   int // 1 if zero; the outcome is that of the last one
		want       error
		wantPause  bool
		passkeys   int
		forgets    int
	}{
		{name: "new pairing", pairing: bluezfake.NodePairing{PIN: pin}, prompter: fakePrompter{passkey: passkey}, passkeys: 1},
		{name: "existing pairing", pairing: bluezfake.NodePairing{PIN: pin, PairedWithPIN: true}, background: true},
		{name: "no PIN", background: true},
		{
			name: "refused pairing", pairing: bluezfake.NodePairing{RejectsPairing: true},
			background: true, want: bluez.ErrPairingFailed,
		},
		{
			name: "background attempt asks nothing", pairing: bluezfake.NodePairing{PIN: pin},
			prompter: fakePrompter{passkey: passkey}, background: true, want: ErrPairingNeeded, wantPause: true,
		},
		{
			name: "wrong PIN is asked for once", pairing: bluezfake.NodePairing{PIN: pin},
			prompter: fakePrompter{passkey: 1}, attempts: 3, want: ErrPairingNeeded, wantPause: true, passkeys: 1,
		},
		{
			name: "canceled", pairing: bluezfake.NodePairing{PIN: pin},
			prompter: fakePrompter{passkeyErr: ErrPairingCanceled}, want: ErrPairingCanceled, wantPause: true, passkeys: 1,
		},
		{
			name: "pairing without the PIN is replaced", pairing: bluezfake.NodePairing{PIN: pin, PairedWithoutPIN: true},
			prompter: fakePrompter{passkey: passkey}, passkeys: 1, forgets: 1,
		},
		{
			name: "pairing without the PIN is kept", pairing: bluezfake.NodePairing{PIN: pin, PairedWithoutPIN: true},
			prompter: fakePrompter{forgetErr: ErrPairingCanceled}, want: ErrPairingCanceled, wantPause: true, forgets: 1,
		},
		{
			name: "pairing without the PIN in the background", pairing: bluezfake.NodePairing{PIN: pin, PairedWithoutPIN: true},
			background: true, want: ErrPairingBroken, wantPause: true,
		},
		{
			name: "pairing can't be removed", pairing: bluezfake.NodePairing{PIN: pin, PairedWithoutPIN: true, CannotBeForgotten: true},
			prompter: fakePrompter{passkey: passkey}, wantPause: true, forgets: 1,
		},
		{
			name: "pairing forgotten by the node is replaced", pairing: bluezfake.NodePairing{PIN: pin, PairedWithPIN: true, ForgotPairing: true},
			prompter: fakePrompter{passkey: passkey}, passkeys: 1, forgets: 1,
		},
		{
			name: "one lost connection is not blamed on the pairing", pairing: bluezfake.NodePairing{PIN: pin, PairedWithPIN: true, DropsOnRead: true},
			want: nil, forgets: 0,
		},
		{
			name: "repeated lost connections are", pairing: bluezfake.NodePairing{PIN: pin, PairedWithPIN: true, DropsOnRead: true},
			prompter: fakePrompter{forgetErr: ErrPairingCanceled}, attempts: 2, want: ErrPairingCanceled, wantPause: true, forgets: 1,
		},
	}
	limits := defaultBluezLimits
	limits.forget = 300 * time.Millisecond
	for i := range tests {
		tc := &tests[i]
		t.Run(tc.name, func(t *testing.T) {
			service := bluezfake.Start(t)
			node := newBluezNode()
			node.NodePairing = tc.pairing
			service.AddNode(node)
			tr := NewBluetoothTransport(bluetoothTestAddress, "", &tc.prompter)
			dialer, _ := tr.dialer.(*pairingDialer)
			dialer.limits = limits
			if !tc.background {
				tr.AllowPairing()
			}

			var err error
			for range max(tc.attempts, 1) {
				err = tr.Connect(t.Context())
			}

			success := tc.want == nil && !tc.wantPause && !tc.pairing.DropsOnRead
			if (err == nil) != success || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
			userAction := new(UserActionError)
			if got := errors.As(err, &userAction); got != tc.wantPause {
				t.Fatalf("pause is %t, want %t: %v", got, tc.wantPause, err)
			}
			if tc.prompter.passkeys != tc.passkeys || tc.prompter.forgets != tc.forgets {
				t.Fatalf("asked for the PIN %d times and to forget %d times, want %d and %d",
					tc.prompter.passkeys, tc.prompter.forgets, tc.passkeys, tc.forgets)
			}
			if asked := tc.passkeys + tc.forgets; asked > 0 && tc.prompter.node != (BluetoothNode{Name: node.Name, Address: node.Address}) {
				t.Fatalf("asked about %+v", tc.prompter.node)
			}
			if service.Calls("Pair while connected") != 0 {
				t.Fatal("pairing was started over an open connection")
			}
			if service.Calls("Connect while closing") != 0 {
				t.Fatal("reused a connection that BlueZ is going to close")
			}
			if service.Flag(node, "Connected") != success {
				t.Fatalf("node connected: %t, want %t", !success, success)
			}
			if success {
				if err := tr.WriteFrame(t.Context(), []byte("hi")); err != nil {
					t.Fatalf("write: %v", err)
				}
				expectFrames(t, tr, [][]byte{[]byte("re:hi")})
				_ = tr.Close()
			}
		})
	}
}

func TestBluezTransportCloseWaitsForSlowDisconnect(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.DisconnectDelay = 2500 * time.Millisecond
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if service.Flag(node, "Connected") {
		t.Fatal("the node is still connected after close")
	}
}

// BlueZ still delivers a write which is open when we disconnect.
func TestBluezTransportCloseLetsOpenWriteFinish(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.WriteDelay = 200 * time.Millisecond
	node.DisconnectDelay = time.Second
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	result := make(chan error, 1)
	go func() { result <- tr.WriteFrame(context.Background(), []byte("x")) }()
	waitUntil(t, "the open write", func() bool { return service.Calls("WriteValue") > 0 })

	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := waitForResult(t, result); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestBluezTransportDoesNotSkipPairingAfterLostConnection(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.PIN, node.PairLosesConnection = "123456", true
	service.AddNode(node)

	err := newBluezTransport(defaultBluezLimits).Connect(t.Context())
	if userAction := new(UserActionError); err == nil || errors.As(err, &userAction) {
		t.Fatalf("got error %v, want one that allows another attempt", err)
	}
	if service.Calls("Connect") != 0 {
		t.Fatal("connected without pairing")
	}
}

// BlueZ may keep a read which an unpaired node didn't answer, and crash on the
// next one.
func TestBluezTransportDoesNotConnectAfterFailedPairing(t *testing.T) {
	for name, pairing := range map[string]bluezfake.NodePairing{
		"refused":  {RejectsPairing: true},
		"canceled": {CancelsPairing: true},
	} {
		t.Run(name, func(t *testing.T) {
			service := bluezfake.Start(t)
			node := newBluezNode()
			node.NodePairing = pairing
			service.AddNode(node)
			tr := newBluezTransport(defaultBluezLimits)

			userAction := new(UserActionError)
			if err := tr.Connect(t.Context()); !errors.Is(err, bluez.ErrPairingFailed) || errors.As(err, &userAction) {
				t.Fatalf("unexpected first error: %v", err)
			}
			if err := tr.Connect(t.Context()); !errors.Is(err, ErrPairingKeepsFailing) || !errors.As(err, &userAction) {
				t.Fatalf("unexpected second error: %v", err)
			}
			if service.Calls("Connect") != 0 || service.Calls("ReadValue char0003") != 0 {
				t.Fatal("connected without pairing")
			}
			if service.Flag(node, "Connected") {
				t.Fatal("the node was left connected")
			}
		})
	}
}

func TestBluezTransportRefusedWithoutPairing(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.Refuse = true
	service.AddNode(node)
	prompter := &fakePrompter{}
	tr := NewBluetoothTransport(bluetoothTestAddress, "", prompter)
	tr.AllowPairing()

	userAction := new(UserActionError)
	if err := tr.Connect(t.Context()); !errors.Is(err, ErrAccessRefused) || !errors.As(err, &userAction) {
		t.Fatalf("unexpected error: %v", err)
	}
	if prompter.forgets != 0 {
		t.Fatal("offered to forget a pairing that has just been made")
	}
}

func TestBluezTransportCloseWhilePairing(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.PIN = "123456"
	service.AddNode(node)
	asked := make(chan struct{})
	tr := NewBluetoothTransport(bluetoothTestAddress, "", waitingPrompter{asked: asked})
	tr.AllowPairing()
	result := make(chan error, 1)
	go func() { result <- tr.Connect(context.Background()) }()
	<-asked
	_ = tr.Close()
	if err := <-result; !errors.Is(err, errBluetoothTransportClosed) {
		t.Fatalf("unexpected connect error: %v", err)
	}
	if service.Flag(node, "Connected") || service.Flag(node, "Bonded") {
		t.Fatal("pairing was not aborted")
	}
}

func TestBluezTransportCountsOnlyConsecutiveLosses(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.PIN, node.PairedWithPIN, node.DropsOnRead = "123456", true, true
	service.AddNode(node)
	prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
	tr := NewBluetoothTransport(bluetoothTestAddress, "", prompter)
	tr.AllowPairing()

	for range 3 {
		if err := tr.Connect(t.Context()); err == nil {
			t.Fatal("connected to a node that drops connections")
		}
		service.SetPowered(false)
		if err := tr.Connect(t.Context()); !errors.Is(err, bluez.ErrAdapterOff) {
			t.Fatalf("unexpected error: %v", err)
		}
		service.SetPowered(true)
	}
	if prompter.forgets != 0 {
		t.Fatal("blamed the pairing for separate connection losses")
	}
}

// ATT Request Not Supported says nothing about the pairing, however often it
// comes.
func TestBluezTransportRequestNotSupported(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.PIN, node.PairedWithPIN, node.ReadNotSupported = "123456", true, true
	service.AddNode(node)
	prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
	tr := NewBluetoothTransport(bluetoothTestAddress, "", prompter)

	for attempt := 1; attempt <= maxLostAccessChecks+2; attempt++ {
		tr.AllowPairing()
		err := tr.Connect(t.Context())
		userAction := new(UserActionError)
		if !errors.Is(err, bluez.ErrRequestNotSupported) || errors.As(err, &userAction) {
			t.Fatalf("attempt %d: unexpected error %v", attempt, err)
		}
	}
	if prompter.forgets != 0 {
		t.Fatalf("asked to forget %d times", prompter.forgets)
	}
}

// A busy BlueZ says nothing about the pairing either, also if the link ends right
// after its answer.
func TestBluezTransportBusyAccessCheck(t *testing.T) {
	tests := []struct {
		name   string
		drops  bool
		reason string
	}{
		{name: "link stays"},
		{name: "link drops", drops: true, reason: bluezfake.ReasonRemote},
		{name: "link drops without a reason", drops: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service := bluezfake.Start(t)
			node := newBluezNode()
			node.PIN, node.PairedWithPIN, node.ReadBusy = "123456", true, true
			node.DropsAfterBusy, node.DropReason = tc.drops, tc.reason
			service.AddNode(node)
			prompter := &fakePrompter{forgetErr: ErrPairingCanceled}
			tr := NewBluetoothTransport(bluetoothTestAddress, "", prompter)

			attempt := func(name string) {
				err := tr.Connect(t.Context())
				userAction := new(UserActionError)
				if !errors.Is(err, bluez.ErrBusy) || errors.As(err, &userAction) || errors.Is(err, ErrPairingMayBeBroken) {
					t.Fatalf("%s: unexpected error %v", name, err)
				}
				if tc.drops {
					// The drop must not reach the next attempt.
					time.Sleep(200 * time.Millisecond)
				}
			}
			for range maxLostAccessChecks + 1 {
				attempt("automatic")
			}
			for range maxLostAccessChecks + 1 {
				tr.AllowPairing()
				attempt("started by the user")
			}
			if prompter.forgets != 0 || service.Calls("RemoveDevice") != 0 {
				t.Fatalf("asked to forget %d times, removed %d times", prompter.forgets, service.Calls("RemoveDevice"))
			}
		})
	}
}

func TestIsLostDuringAccessCheck(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{err: nil},
		{err: bluez.ErrDisconnected},
		{err: &accessCheckError{err: bluez.ErrDisconnected}, want: true},
		{err: &accessCheckError{err: errors.New("org.bluez.Error.Failed")}, want: true},
		{err: &accessCheckError{err: bluez.DisconnectError{Reason: "Remote"}}, want: true},
		{err: &accessCheckError{err: bluez.DisconnectError{Reason: "Authentication"}}, want: true},
		{err: &accessCheckError{err: bluez.DisconnectError{Reason: "Timeout"}}},
		{err: &accessCheckError{err: bluez.DisconnectError{Reason: "Suspend"}}},
		{err: &accessCheckError{err: bluez.ErrAdapterOff}},
		{err: &accessCheckError{err: fmt.Errorf("read: %w", bluez.ErrRequestNotSupported)}},
		{err: &accessCheckError{err: bluez.ErrNotRunning}},
		{err: &accessCheckError{err: context.Canceled}},
		{err: describeTimeout(&accessCheckError{err: context.DeadlineExceeded}, "too slow")},
	}
	for _, tc := range tests {
		if got := isLostDuringAccessCheck(tc.err); got != tc.want {
			t.Errorf("isLostDuringAccessCheck(%v) = %t, want %t", tc.err, got, tc.want)
		}
	}
}

// The app is the pairing agent of BlueZ, so no dialog of the system can appear.
func TestBluezBackendPairsWithoutRequest(t *testing.T) {
	if (&bluezBackend{}).needsFreshRequest() {
		t.Fatal("background attempts don't pair")
	}
}

// BlueZ tells why a connection was lost, so its losses are good evidence.
func TestBluezBackendPausesAfterLosses(t *testing.T) {
	if (&bluezBackend{}).keepsRetryingAfterLosses() {
		t.Fatal("losses don't pause reconnecting")
	}
}
