package winble

import (
	"context"
	"errors"
	"time"
)

// DeviceState is a snapshot of the device.
type DeviceState struct {
	Name      string
	Connected bool
	Paired    bool
}

// scanFunc is Scan, which a test replaces.
type scanFunc func(ctx context.Context, callback func(Advertisement)) error

const (
	// searchLimit is how long a device may take to be heard.
	searchLimit = 15 * time.Second
	// nameTimeout is how long the search waits for the name after a first packet
	// without one.
	nameTimeout = time.Second
	// knownLimit is how long Windows may take to know a device which was heard. It
	// doesn't come out of searchLimit, which a late device has almost used up. One
	// state lookup alone may take some seconds.
	knownLimit = 10 * time.Second
	// lookupSlack is for the state lookup before the search, which shares
	// FindTimeout with it.
	lookupSlack = 5 * time.Second

	// FindTimeout is the time limit which FindDevice needs.
	FindTimeout = searchLimit + nameTimeout + knownLimit + lookupSlack
)

// discover checks that the device can be used and returns its advertised name. A
// device which is neither paired nor connected must be heard advertising. The name
// is empty if it didn't need to be.
func discover(
	ctx context.Context,
	address string,
	state func(context.Context) (DeviceState, error),
	scan scanFunc,
	nameTimeout time.Duration,
) (string, error) {
	current, err := state(ctx)
	switch {
	case errors.Is(err, ErrDeviceNotFound):
	case err != nil:
		return "", err
	case current.Paired || current.Connected:
		return "", nil
	}

	name, err := hear(ctx, scan, address, searchLimit, nameTimeout)
	if err != nil {
		return "", err
	}
	knownCtx, cancel := context.WithTimeout(ctx, knownLimit)
	defer cancel()
	if err := waitUntilKnown(knownCtx, state); err != nil {
		return "", err
	}

	return name, nil
}

// Windows may need a moment to know a device which it has just heard.
const (
	knownAttempts = 5
	knownInterval = 250 * time.Millisecond
)

func waitUntilKnown(ctx context.Context, state func(context.Context) (DeviceState, error)) error {
	for attempt := 1; ; attempt++ {
		_, err := state(ctx)
		if !errors.Is(err, ErrDeviceNotFound) || attempt == knownAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return contextError(ctx)
		case <-time.After(knownInterval):
		}
	}
}

// hear waits for an advertisement of the device and returns its name. The device
// has to be heard within searchLimit. After a packet without a name it waits
// nameTimeout for one.
func hear(
	ctx context.Context, scan scanFunc, address string, searchLimit, nameTimeout time.Duration,
) (string, error) {
	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	search := time.AfterFunc(searchLimit, cancel)
	defer search.Stop()

	var (
		name  string
		heard bool
		timer *time.Timer
	)
	err := scan(scanCtx, func(value Advertisement) {
		if value.Address != address {
			return
		}
		if !heard {
			search.Stop()
			logger().Debug("node heard", "rssi", value.RSSI)
		}
		heard = true
		if value.Name != "" {
			name = value.Name
			cancel()
		} else if timer == nil {
			timer = time.AfterFunc(nameTimeout, cancel)
		}
	})
	if timer != nil {
		timer.Stop()
	}

	switch {
	case err != nil && !isContextError(err):
		return "", err
	case heard && ctx.Err() == nil:
		return name, nil
	// Only searchLimit ends the scan of a device which wasn't heard, if ctx didn't.
	case !heard && (errors.Is(ctx.Err(), context.DeadlineExceeded) || ctx.Err() == nil && scanCtx.Err() != nil):
		return "", ErrDeviceNotFound
	case ctx.Err() != nil:
		return "", contextError(ctx)
	default:
		return "", err
	}
}

// explainConnectError tells why a connection timed out without the link ever
// coming up, by listening for the node for at most limit. The device of a paired
// node is opened without a radio or a node, and connecting it just never ends.
func explainConnectError(
	ctx context.Context, err error, linkUp bool, scan scanFunc, address string, limit time.Duration,
) error {
	if linkUp || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return err
	}
	listenCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	defer cancel()
	heard := false
	scanErr := scan(listenCtx, func(value Advertisement) {
		if value.Address == address {
			heard = true
			cancel()
		}
	})

	log := logger().With("address", address)
	switch {
	case errors.Is(scanErr, ErrAdapterOff):
		log.Debug("connection timed out: Bluetooth is off")

		return ErrAdapterOff
	case heard:
		log.Debug("connection timed out: the node is advertising")

		return &timeoutError{
			text:   "the node is nearby but doesn't connect",
			causes: []error{ErrUnreachable, context.DeadlineExceeded},
		}
	case isContextError(scanErr):
		log.Debug("connection timed out: the node isn't advertising")

		return ErrDeviceNotFound
	default:
		log.Debug("connection timed out: can't listen for the node", "error", scanErr)

		return err
	}
}
