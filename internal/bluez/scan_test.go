//go:build linux

package bluez

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

// runningScan is a Scan in its own goroutine.
type runningScan struct {
	t      *testing.T
	found  chan Advertisement
	result chan error
	cancel context.CancelFunc
}

func startScan(t *testing.T, adapterID string) *runningScan {
	t.Helper()

	return startScanOf(t, openClient(t), adapterID)
}

func startScanOf(t *testing.T, client *Client, adapterID string) *runningScan {
	t.Helper()
	ctx, cancel := context.WithCancel(testContext(t, 2*testTimeout))
	t.Cleanup(cancel)
	adapter, err := client.Adapter(ctx, adapterID)
	if err != nil {
		t.Fatalf("adapter: %v", err)
	}
	scan := &runningScan{t: t, found: make(chan Advertisement, 100), result: make(chan error, 1), cancel: cancel}
	go func() {
		scan.result <- client.Scan(ctx, adapter, func(device Advertisement) { scan.found <- device })
	}()

	return scan
}

func (s *runningScan) next() Advertisement {
	s.t.Helper()
	select {
	case device := <-s.found:
		return device
	case err := <-s.result:
		s.t.Fatalf("the scan ended: %v", err)
	case <-time.After(testTimeout):
		s.t.Fatal("nothing was found")
	}

	return Advertisement{}
}

func (s *runningScan) expectSilence() {
	s.t.Helper()
	select {
	case device := <-s.found:
		s.t.Fatalf("unexpected device: %+v", device)
	case err := <-s.result:
		s.t.Fatalf("the scan ended: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
}

func (s *runningScan) end() error {
	s.t.Helper()
	select {
	case err := <-s.result:
		return err
	case <-time.After(testTimeout):
		s.t.Fatal("the scan did not end")
	}

	return nil
}

func waitForStarts(t *testing.T, service *bluezfake.Service, count int) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for service.Calls("StartDiscovery") < count {
		if time.Now().After(deadline) {
			t.Fatalf("discovery started %d times, want %d", service.Calls("StartDiscovery"), count)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestScanReportsWhatIsSeen(t *testing.T) {
	service := bluezfake.Start(t)
	cached := newNode()
	service.AddNode(cached)
	connected := &bluezfake.Node{Address: "AA:00:00:00:00:01", Name: "connected"}
	service.AddNode(connected)
	service.Change(connected, "Connected", true)
	scan := startScan(t, "")

	want := Advertisement{Address: connected.Address, Name: "connected", Services: []string{bluezfake.UUIDs.Service}}
	if got := scan.next(); got.Address != want.Address || got.Name != want.Name || got.RSSI != 0 ||
		!slices.Equal(got.Services, want.Services) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// A cached device may be long gone.
	waitForStarts(t, service, 1)
	scan.expectSilence()
	service.Change(cached, "Alias", "renamed by the user")
	scan.expectSilence()

	service.Change(cached, "RSSI", int16(-70))
	if got := scan.next(); got.Address != cached.Address || got.Name != cached.Name || got.RSSI != -70 {
		t.Fatalf("unexpected device: %+v", got)
	}
	// Properties which BlueZ takes back are forgotten, which is no sign of life.
	service.Invalidate(cached, "RSSI", "Name")
	scan.expectSilence()
	service.Change(cached, "UUIDs", []string{"0000180f-0000-1000-8000-00805f9b34fb"})
	if got := scan.next(); got.Name != "" || got.RSSI != 0 ||
		!slices.Equal(got.Services, []string{"0000180f-0000-1000-8000-00805f9b34fb"}) {
		t.Fatalf("unexpected device: %+v", got)
	}

	service.AddNode(&bluezfake.Node{Address: "AA:00:00:00:00:02", NoName: true, RSSI: -55, Hidden: true, UUIDs: []string{}})
	if got := scan.next(); got.Address != "AA:00:00:00:00:02" || got.Name != "" || got.RSSI != -55 || len(got.Services) != 0 {
		t.Fatalf("unexpected device: %+v", got)
	}

	scan.cancel()
	if err := scan.end(); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}
	if service.Discovering() != 0 {
		t.Fatal("the discovery is still running")
	}
}

// Only a running discovery gives a device a signal strength, for example one of
// another program.
func TestScanReportsWhatIsHeardAlready(t *testing.T) {
	service := bluezfake.Start(t)
	node := newNode()
	node.RSSI = -40
	service.AddNode(node)

	if got := startScan(t, "").next(); got.Address != node.Address || got.RSSI != -40 {
		t.Fatalf("unexpected device: %+v", got)
	}
}

func TestScanWhileStartIsUnanswered(t *testing.T) {
	// A hidden node is announced by the start, which shows that it has arrived.
	start := func(t *testing.T, answerLimit time.Duration) (*bluezfake.Service, *runningScan) {
		t.Helper()
		service := bluezfake.Start(t)
		service.LeaveDiscoveryUnanswered()
		service.AddNode(&bluezfake.Node{Address: "AA:00:00:00:00:01", Name: "late", Hidden: true})
		client := openClient(t)
		client.answerLimit = answerLimit
		scan := startScanOf(t, client, "")
		if got := scan.next(); got.Name != "late" {
			t.Fatalf("unexpected device: %+v", got)
		}

		return service, scan
	}
	t.Run("adapter turned off", func(t *testing.T) {
		service, scan := start(t, scanAnswerLimit)
		service.SetPowered(false)
		if err := scan.end(); !errors.Is(err, ErrAdapterOff) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		service, scan := start(t, scanAnswerLimit)
		canceled := time.Now()
		scan.cancel()
		if err := scan.end(); !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected error: %v", err)
		}
		if took := time.Since(canceled); took > time.Second {
			t.Fatalf("returning took %s", took)
		}
		if service.Calls("StopDiscovery") != 1 {
			t.Fatal("the discovery was not stopped")
		}
	})
	t.Run("interrupted", func(t *testing.T) {
		service, scan := start(t, 200*time.Millisecond)
		service.InterruptDiscovery()
		if err := scan.end(); !errors.Is(err, errDiscoveryStuck) {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := service.Calls("StartDiscovery"); got != 1 {
			t.Fatalf("discovery started %d times", got)
		}
	})
	t.Run("interrupted for a moment", func(t *testing.T) {
		service, scan := start(t, 200*time.Millisecond)
		service.InterruptDiscovery()
		service.ResumeDiscovery()
		time.Sleep(400 * time.Millisecond)
		scan.expectSilence()
	})
	t.Run("interrupted and answered", func(t *testing.T) {
		service, scan := start(t, scanAnswerLimit)
		service.InterruptDiscovery()
		time.Sleep(100 * time.Millisecond)
		service.AnswerDiscovery()
		waitForStarts(t, service, 2)
		scan.expectSilence()
	})
	t.Run("BlueZ exits", func(t *testing.T) {
		service, scan := start(t, scanAnswerLimit)
		service.AbandonDiscovery()
		if err := scan.end(); !errors.Is(err, ErrNotRunning) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestScanUsesItsAdapterOnly(t *testing.T) {
	service := bluezfake.Start(t)
	service.AddAdapter("hci1")
	other := &bluezfake.Node{Address: "AA:00:00:00:00:01", Name: "other"}
	service.AddNode(other)
	service.Change(other, "Connected", true)
	own := &bluezfake.Node{Address: "AA:00:00:00:00:02", Name: "own", Adapter: "hci1", Hidden: true}
	service.AddNode(own)
	scan := startScan(t, "hci1")

	if got := scan.next(); got.Name != "own" {
		t.Fatalf("unexpected device: %+v", got)
	}
	service.Change(other, "RSSI", int16(-70))
	scan.expectSilence()
}

func TestScanStopsDiscoveryAtDeadline(t *testing.T) {
	service := bluezfake.Start(t)
	client := openClient(t)
	adapter, err := client.Adapter(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	err = client.Scan(testContext(t, 300*time.Millisecond), adapter, func(Advertisement) {})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: %v", err)
	}
	if service.Calls("StartDiscovery") != 1 || service.Discovering() != 0 {
		t.Fatalf("started %d times, %d still running", service.Calls("StartDiscovery"), service.Discovering())
	}
}

func TestScanRestartsInterruptedDiscovery(t *testing.T) {
	service := bluezfake.Start(t)
	scan := startScan(t, "")
	waitForStarts(t, service, 1)

	for restart := 2; restart <= 3; restart++ {
		interrupted := time.Now()
		service.InterruptDiscovery()
		waitForStarts(t, service, restart)
		if waited := time.Since(interrupted); waited < scanRestartDelay {
			t.Fatalf("restarted after %s", waited)
		}
	}
	// The end of our own discovery, which the restart causes, is no interruption.
	time.Sleep(2 * scanRestartDelay)
	if got := service.Calls("StartDiscovery"); got != 3 {
		t.Fatalf("discovery started %d times", got)
	}
	service.AddNode(&bluezfake.Node{Address: "AA:00:00:00:00:01", Name: "late", Hidden: true})
	if got := scan.next(); got.Name != "late" {
		t.Fatalf("unexpected device: %+v", got)
	}
}

func TestScanWhileBlueZIsBusy(t *testing.T) {
	t.Run("for a while", func(t *testing.T) {
		service := bluezfake.Start(t)
		service.RefuseDiscovery(maxBusyScans - 1)
		service.AddNode(&bluezfake.Node{Address: "AA:00:00:00:00:01", Name: "late", Hidden: true})
		scan := startScan(t, "")
		if got := scan.next(); got.Name != "late" {
			t.Fatalf("unexpected device: %+v", got)
		}
		if got := service.Calls("StartDiscovery"); got != maxBusyScans {
			t.Fatalf("discovery started %d times", got)
		}
	})
	t.Run("for too long", func(t *testing.T) {
		service := bluezfake.Start(t)
		service.RefuseDiscovery(maxBusyScans)
		scan := startScan(t, "")
		if err := scan.end(); !isErrorName(err, errorInProgress) {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := service.Calls("StartDiscovery"); got != maxBusyScans {
			t.Fatalf("discovery started %d times", got)
		}
	})
}

func TestScanEndsWithoutBluetooth(t *testing.T) {
	tests := []struct {
		name string
		end  func(*bluezfake.Service)
		want error
	}{
		{name: "adapter turned off", end: func(s *bluezfake.Service) { s.SetPowered(false) }, want: ErrAdapterOff},
		{name: "adapter removed", end: (*bluezfake.Service).RemoveAdapter, want: ErrNoAdapter},
		{name: "BlueZ stopped", end: (*bluezfake.Service).Stop, want: ErrNotRunning},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service := bluezfake.Start(t)
			scan := startScan(t, "")
			waitForStarts(t, service, 1)
			tc.end(service)
			if err := scan.end(); !errors.Is(err, tc.want) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
		})
	}
	t.Run("turned off before the scan", func(t *testing.T) {
		service := bluezfake.Start(t)
		client := openClient(t)
		adapter, err := client.Adapter(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		service.SetPowered(false)
		err = client.Scan(testContext(t, testTimeout), adapter, func(Advertisement) {})
		if !errors.Is(err, ErrAdapterOff) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

// What is already known counts when the time for the answer is over.
func TestScanTakesLateResumption(t *testing.T) {
	const limit = 200 * time.Millisecond
	service := bluezfake.Start(t)
	service.LeaveDiscoveryUnanswered()
	node := &bluezfake.Node{Address: "AA:00:00:00:00:01", Name: "late", Hidden: true}
	service.AddNode(node)
	client := openClient(t)
	client.answerLimit = limit
	ctx, cancel := context.WithCancel(testContext(t, testTimeout))
	defer cancel()
	adapter, err := client.Adapter(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	reports := 0
	err = client.Scan(ctx, adapter, func(Advertisement) {
		reports++
		switch reports {
		case 1:
			go func() {
				service.InterruptDiscovery()
				time.Sleep(limit / 4)
				service.Change(node, "RSSI", int16(-50))
			}()
		case 2:
			// The time runs out while the resumption waits to be handled.
			service.ResumeDiscovery()
			time.Sleep(2 * limit)
			time.AfterFunc(limit, cancel)
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// A slow callback must neither lose signals nor stall the connection.
func TestScanWithSlowCallback(t *testing.T) {
	service := bluezfake.Start(t)
	node := newNode()
	node.Hidden = true
	service.AddNode(node)
	client := openClient(t)
	ctx, cancel := context.WithCancel(testContext(t, testTimeout))
	defer cancel()
	adapter, err := client.Adapter(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	const changes = 100
	var last int
	err = client.Scan(ctx, adapter, func(device Advertisement) {
		if last == 0 {
			for i := 1; i <= changes; i++ {
				service.Change(node, "RSSI", int16(-i))
			}
			// The connection still answers while the callback runs.
			if _, err := client.Adapters(ctx); err != nil {
				t.Errorf("adapters: %v", err)
			}
			last = -1

			return
		}
		if device.RSSI != last && device.RSSI != last-1 {
			t.Errorf("RSSI went from %d to %d", last, device.RSSI)
		}
		last = device.RSSI
		if last == -changes {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || last != -changes {
		t.Fatalf("ended at %d with %v", last, err)
	}
}
