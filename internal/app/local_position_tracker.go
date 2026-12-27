package app

import (
	"context"
	"sync"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// LocalPositionTracker remembers the exact place of the connected node, as
// reported on the current connection. The node store can't tell it: it keeps
// coordinates which the node no longer has, and ones rounded for a channel.
type LocalPositionTracker struct {
	mu      sync.Mutex
	nodeNum uint32
	// position is nil while the place isn't known. It is replaced, never changed.
	position *generated.Position
	// entryTime is that of the node's last entry of its own database, or 0.
	entryTime uint32
	// stale is set until the next download, as what arrives before it can be from
	// before a change.
	stale bool
}

func NewLocalPositionTracker() *LocalPositionTracker {
	return &LocalPositionTracker{}
}

// Position returns the exact place of the node with the given number. A nil
// tracker knows none.
func (t *LocalPositionTracker) Position(nodeNum uint32) (*generated.Position, bool) {
	if t == nil {
		return nil, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.position == nil || t.nodeNum != nodeNum {
		return nil, false
	}

	return cloneProtoMessage(t.position), true
}

// Forget drops the place. Call it before the node is told to change it, so that
// the old one can't be read afterwards.
func (t *LocalPositionTracker) Forget() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.position, t.stale = nil, true
}

// Start follows the frames on the bus. It has subscribed when it returns.
func (t *LocalPositionTracker) Start(ctx context.Context, messageBus bus.MessageBus) {
	// One topic, so that the data of a node can't overtake its MyInfo.
	sub := messageBus.Subscribe(bus.TopicRadioFrom)
	go func() {
		defer messageBus.Unsubscribe(sub, bus.TopicRadioFrom)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-sub:
				if !ok {
					return
				}
				if frame, ok := raw.(radio.DecodedFrame); ok {
					t.handleFrame(frame)
				}
			}
		}
	}()
}

func (t *LocalPositionTracker) handleFrame(frame radio.DecodedFrame) {
	if frame.MyInfo == nil && !frame.Rebooted && frame.OwnPosition == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	// A node starts every download with MyInfo, after a new connection and after a
	// reboot too, and it also announces a new number with it.
	if frame.MyInfo != nil {
		t.nodeNum, t.position, t.entryTime, t.stale = frame.MyInfo.NodeNum, nil, 0, false
	}
	if frame.Rebooted {
		t.position, t.stale = nil, true
	}
	if own := frame.OwnPosition; own != nil && !t.stale {
		t.takeOwn(own)
	}
}

// takeOwn applies what the node says about its place. The lock is held.
func (t *LocalPositionTracker) takeOwn(own *radio.OwnPosition) {
	ordered := own.Time != 0 && t.entryTime != 0
	switch {
	case own.FromNodeInfo:
		t.entryTime = own.Time
	// It has waited in the node since before the entry was made.
	case ordered && own.Time < t.entryTime:
		return
	}
	// Within a second, or without a time, either can be the later one.
	t.position = nextPosition(t.position, own, ordered && own.Time > t.entryTime)
}

// nextPosition returns what is known after own, given the known place. newer
// tells that a packet is known to be later than the node's entry.
func nextPosition(known *generated.Position, own *radio.OwnPosition, newer bool) *generated.Position {
	position := own.Position
	switch {
	case position == nil:
		return nil
	case own.FromNodeInfo:
		return exactPosition(position, position.Altitude)
	case position.GetPrecisionBits() == 32 && newer:
		altitude := position.Altitude
		// The node's position flags can leave the altitude out of a packet.
		if altitude == nil && samePlace(known, position) {
			altitude = known.Altitude
		}

		return exactPosition(position, altitude)
	// Rounded coordinates, and ones which may be old, never become the place. They
	// only tell whether it is still the same.
	case samePlace(known, position) && (position.Altitude == nil || position.GetAltitude() == known.GetAltitude()):
		return known
	default:
		return nil
	}
}

func exactPosition(position *generated.Position, altitude *int32) *generated.Position {
	latitude, longitude := position.GetLatitudeI(), position.GetLongitudeI()
	exact := &generated.Position{LatitudeI: &latitude, LongitudeI: &longitude}
	if altitude != nil {
		value := *altitude
		exact.Altitude = &value
	}

	return exact
}

// samePlace reports whether position is the known place, rounded as position is.
func samePlace(known, position *generated.Position) bool {
	bits := position.GetPrecisionBits()

	return known != nil &&
		roundCoordinate(known.GetLatitudeI(), bits) == position.GetLatitudeI() &&
		roundCoordinate(known.GetLongitudeI(), bits) == position.GetLongitudeI()
}

// roundCoordinate is firmware's applyPositionPrecision for one coordinate: the
// middle of the cell which the top bits name. Without bits, or with 32, the
// coordinate stays.
func roundCoordinate(coordinate int32, bits uint32) int32 {
	if bits == 0 || bits >= 32 {
		return coordinate
	}
	top := uint32(coordinate) & (^uint32(0) << (32 - bits)) //nolint:gosec // The bits of the number are what firmware rounds.

	return int32(top + 1<<(31-bits)) //nolint:gosec // As above.
}
