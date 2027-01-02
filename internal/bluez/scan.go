//go:build linux

package bluez

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	scanRestartDelay = 500 * time.Millisecond
	// scanAnswerLimit is how long an interrupted search waits for the answer to its
	// start. It may well be late: a running connection delays it, and the
	// interruption may be the end of another program's search.
	scanAnswerLimit = 5 * time.Second
	// maxBusyScans is how many times in a row BlueZ may refuse to start a discovery
	// because it is busy.
	maxBusyScans = 5
)

// errDiscoveryStuck ends a scan which can't start its discovery again: BlueZ would
// refuse another start on this connection while the first one is unanswered.
var errDiscoveryStuck = errors.New("the search for devices was interrupted and BlueZ didn't answer")

// Advertisement is what BlueZ knows about a device which was seen.
type Advertisement struct {
	Address string
	Name    string // empty if the device hasn't told it
	// RSSI is 0 if unknown, which is the case for a device that is connected.
	RSSI     int
	Services []string
}

// Scan reports the devices of the adapter until ctx ends, the same device many
// times: connected and just heard ones at once, others when they are seen in the
// air. onDevice runs on the goroutine of the caller. The error is that of ctx, or
// tells why the scan couldn't go on. Close the client afterwards: BlueZ may refuse
// to stop a discovery which it hasn't confirmed.
func (c *Client) Scan(ctx context.Context, adapter Adapter, onDevice func(Advertisement)) error {
	// Listening before the devices are listed can't miss a change.
	queue := &signalQueue{ready: make(chan struct{}, 1)}
	remove := c.handle(queue.add)
	defer remove()

	all, err := c.objects(ctx)
	if err != nil {
		return err
	}
	scan := &deviceScan{
		adapter:  adapter,
		onDevice: onDevice,
		devices:  make(map[dbus.ObjectPath]properties),
		reported: make(map[dbus.ObjectPath]bool),
	}
	// BlueZ keeps devices long after they are gone. Only a connection, or the signal
	// strength which a running discovery sets, shows that a known one is there.
	for path, interfaces := range all {
		if props, ok := interfaces[deviceInterface]; ok && scan.owns(path) {
			scan.devices[path] = props
			if _, heard := props["RSSI"]; heard || flagProperty(props, "Connected") {
				scan.report(ctx, path)
			}
		}
	}

	// The answer to a start may take long or never come: BlueZ remembers only one
	// client which waits for a discovery, and a pairing delays it. Signals are handled
	// meanwhile.
	startCtx, cancelStart := context.WithCancel(ctx)
	var starting sync.WaitGroup
	var started chan error // not nil while a start is unanswered
	defer func() {
		// The stop must not overtake the start.
		cancelStart()
		starting.Wait()
		// Even a failed or unanswered start may have reached BlueZ.
		c.stopDiscovery(ctx, adapter)
	}()

	busy := 0
	restart := time.After(0)     // not nil while the discovery has to be started
	var overdue <-chan time.Time // not nil while an unanswered start needs a restart
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.conn.Context().Done():
			return ErrNotRunning
		case <-queue.ready:
			seen, err := scan.apply(ctx, queue.take())
			switch {
			case err != nil:
				return err
			case started == nil:
				if seen.stopped && restart == nil {
					// BlueZ still counts our discovery, and would refuse another one.
					c.stopDiscovery(ctx, adapter)
					restart = time.After(scanRestartDelay)
				}
			case seen.running:
				overdue = nil
			case seen.stopped && overdue == nil:
				overdue = time.After(c.answerLimit)
			}
		case <-restart:
			// An end of the discovery reported until now says nothing about the next one.
			if _, err := scan.apply(ctx, queue.take()); err != nil {
				return err
			}
			restart = nil
			started = make(chan error, 1)
			result := started
			starting.Go(func() {
				_, err := c.startDiscovery(startCtx, adapter)
				result <- err
			})
		case err := <-started:
			started = nil
			interrupted := overdue != nil
			overdue = nil
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case err == nil:
				busy = 0
				if interrupted {
					c.stopDiscovery(ctx, adapter)
					restart = time.After(scanRestartDelay)
				}
			case isErrorName(err, errorInProgress) && busy < maxBusyScans-1:
				busy++
				c.stopDiscovery(ctx, adapter)
				restart = time.After(scanRestartDelay)
			case isErrorName(err, errorNoReply):
				// BlueZ has stopped.
				return ErrNotRunning
			default:
				return err
			}
		case <-overdue:
			// What arrived meanwhile may say that the search runs again.
			seen, err := scan.apply(ctx, queue.take())
			if err != nil {
				return err
			}
			if !seen.running {
				return errDiscoveryStuck
			}
			overdue = nil
		}
	}
}

// signalQueue takes signals over from the D-Bus connection, which must not wait
// for the callback of a scan.
type signalQueue struct {
	ready chan struct{}

	mu      sync.Mutex
	signals []*dbus.Signal
}

func (q *signalQueue) add(signal *dbus.Signal) {
	q.mu.Lock()
	q.signals = append(q.signals, signal)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *signalQueue) take() []*dbus.Signal {
	q.mu.Lock()
	defer q.mu.Unlock()
	signals := q.signals
	q.signals = nil

	return signals
}

// deviceScan is the state of one Scan.
type deviceScan struct {
	adapter  Adapter
	onDevice func(Advertisement)
	devices  map[dbus.ObjectPath]properties
	reported map[dbus.ObjectPath]bool
}

func (s *deviceScan) owns(path dbus.ObjectPath) bool {
	return strings.HasPrefix(string(path), string(s.adapter.path)+"/")
}

func (s *deviceScan) report(ctx context.Context, path dbus.ObjectPath) {
	props := s.devices[path]
	address := textProperty(props, "Address")
	if ctx.Err() != nil || address == "" {
		return
	}
	s.reported[path] = true
	rssi, _ := props["RSSI"].Value().(int16)
	services, _ := props["UUIDs"].Value().([]string)
	s.onDevice(Advertisement{
		Address: address,
		// Alias falls back to the address, which isn't a name.
		Name:     textProperty(props, "Name"),
		RSSI:     int(rssi),
		Services: services,
	})
}

// discoveryChange is what signals say about the search of the adapter.
type discoveryChange struct {
	stopped bool // it has ended at least once
	running bool // it has started again and not ended since
}

// apply updates the devices and reports the ones which were seen.
func (s *deviceScan) apply(ctx context.Context, signals []*dbus.Signal) (discovery discoveryChange, err error) {
	for _, signal := range signals {
		switch signal.Name {
		case signalNameOwnerChanged:
			return discovery, ErrNotRunning
		case signalInterfacesAdded:
			var path dbus.ObjectPath
			var interfaces map[string]properties
			if dbus.Store(signal.Body, &path, &interfaces) != nil || !s.owns(path) {
				continue
			}
			if props, ok := interfaces[deviceInterface]; ok {
				s.devices[path] = props
				s.report(ctx, path)
			}
		case signalInterfacesRemoved:
			path, interfaces, ok := removedInterfaces(signal)
			if !ok {
				continue
			}
			if path == s.adapter.path && slices.Contains(interfaces, adapterInterface) {
				return discovery, ErrNoAdapter
			}
			if slices.Contains(interfaces, deviceInterface) {
				delete(s.devices, path)
				delete(s.reported, path)
			}
		case signalPropertiesChanged:
			name, changed, ok := changedProperties(signal)
			if !ok {
				continue
			}
			if signal.Path == s.adapter.path && name == adapterInterface {
				if turnedOff(changed, "Powered") {
					return discovery, ErrAdapterOff
				}
				if on, ok := changed["Discovering"].Value().(bool); ok {
					discovery.stopped = discovery.stopped || !on
					discovery.running = on
				}
			}
			props, known := s.devices[signal.Path]
			if name != deviceInterface || !known {
				continue
			}
			maps.Copy(props, changed)
			if len(signal.Body) > 2 {
				invalidated, _ := signal.Body[2].([]string)
				for _, property := range invalidated {
					delete(props, property)
				}
			}
			if len(changed) > 0 && (s.reported[signal.Path] || isSeen(changed)) {
				s.report(ctx, signal.Path)
			}
		}
	}

	return discovery, nil
}

// isSeen tells whether a change of properties shows that the device is nearby.
func isSeen(changed properties) bool {
	for _, name := range []string{"RSSI", "TxPower", "ManufacturerData", "ServiceData"} {
		if _, ok := changed[name]; ok {
			return true
		}
	}

	return flagProperty(changed, "Connected")
}
