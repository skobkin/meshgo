package domain

import (
	"cmp"
	"math"
	"slices"
	"sync"
	"time"
)

// Values of the expire field of a waypoint packet. Any other one is the time it
// expires at in Unix seconds.
const (
	waypointExpireNever  uint32 = 0
	waypointExpireDelete uint32 = 1
	// The Android app writes this for "never".
	waypointExpireNeverAndroid uint32 = math.MaxInt32
)

// Waypoint is a place which a node has shared on the mesh. Other clients tell
// waypoints apart by their ID alone, so two senders can't use the same one.
type Waypoint struct {
	ID uint32
	// From is the node which has sent this version.
	From string
	// LockedTo is the only node which may change the waypoint. Empty means any.
	LockedTo    string
	Latitude    float64
	Longitude   float64
	Name        string
	Description string
	// Icon is a Unicode code point, or 0.
	Icon uint32
	// Expire is zero for a waypoint which stays.
	Expire time.Time
	// ChatKey is the chat of the channel which the waypoint came in.
	ChatKey string
	// ChatRevision is the ChatStore revision at which ChatKey was chosen. It is
	// not stored.
	ChatRevision uint64
	UpdatedAt    time.Time
	// Payload is the protobuf message as received. It is kept so that an edit
	// doesn't lose the fields which the app doesn't know.
	Payload []byte
}

// EditableBy tells whether a node may change or delete the waypoint for everyone.
func (w Waypoint) EditableBy(nodeID string) bool {
	return w.LockedTo == "" || w.LockedTo == NormalizeNodeID(nodeID)
}

func (w Waypoint) expired(now time.Time) bool {
	return !w.Expire.IsZero() && !w.Expire.After(now)
}

// WaypointPacket is a waypoint as one packet carries it.
type WaypointPacket struct {
	ID       uint32
	From     string
	LockedTo string
	// Latitude and Longitude are missing in some packets which delete.
	Latitude    *float64
	Longitude   *float64
	Name        string
	Description string
	Icon        uint32
	// Expire is the field as sent.
	Expire  uint32
	Payload []byte

	ChatKey      string
	ChatRevision uint64
	// DeviceMessageID is the ID of the packet, and At and MetaJSON are what the
	// chat line of a message would get from it.
	DeviceMessageID string
	// WantAck tells that the delivery of the packet is confirmed.
	WantAck  bool
	At       time.Time
	MetaJSON string
	// ReceivedAt is when the app has received or sent the packet, zero if unknown.
	ReceivedAt time.Time
	// Replayed tells that the node has sent the packet again from its cache.
	Replayed bool
	// Own tells that the connected node is the sender, and Edit that the app has
	// sent it to change a waypoint which it knows.
	Own  bool
	Edit bool
}

// WaypointAdded tells that somebody else has shared a waypoint which the app
// didn't know. Message is its line in the chat.
type WaypointAdded struct {
	Waypoint Waypoint
	Message  ChatMessage
}

// WaypointOutcome tells what a packet has done to a waypoint.
type WaypointOutcome int

const (
	// WaypointRejected covers packets which are refused or change nothing.
	WaypointRejected WaypointOutcome = iota
	WaypointCreated
	WaypointUpdated
	WaypointDeleted
)

// ValidWaypointCoordinates tells whether a place is on the earth.
func ValidWaypointCoordinates(latitude, longitude float64) bool {
	return latitude >= -90 && latitude <= 90 && longitude >= -180 && longitude <= 180
}

// ApplyWaypoint returns what the packet makes of the stored waypoint with its ID,
// nil if there is none, by the rules of the Android app. A deletion returns the
// waypoint which is to be removed.
func ApplyWaypoint(stored *Waypoint, in WaypointPacket, now time.Time) (Waypoint, WaypointOutcome) {
	from := NormalizeNodeID(in.From)
	switch {
	case in.ID == 0 || from == "":
		return Waypoint{}, WaypointRejected
	// A lock for another node would take the waypoint away from its sender.
	case in.LockedTo != "" && in.LockedTo != from:
		return Waypoint{}, WaypointRejected
	case stored != nil && !stored.EditableBy(from):
		return Waypoint{}, WaypointRejected
	}

	expires := in.Expire != waypointExpireNever && in.Expire != waypointExpireNeverAndroid
	if in.Expire == waypointExpireDelete || (expires && int64(in.Expire) <= now.Unix()) {
		if stored == nil {
			return Waypoint{}, WaypointRejected
		}

		return *stored, WaypointDeleted
	}
	if in.Latitude == nil || in.Longitude == nil || !ValidWaypointCoordinates(*in.Latitude, *in.Longitude) {
		return Waypoint{}, WaypointRejected
	}

	out := Waypoint{
		ID:           in.ID,
		From:         from,
		LockedTo:     in.LockedTo,
		Latitude:     *in.Latitude,
		Longitude:    *in.Longitude,
		Name:         in.Name,
		Description:  in.Description,
		Icon:         in.Icon,
		ChatKey:      in.ChatKey,
		ChatRevision: in.ChatRevision,
		UpdatedAt:    now,
		Payload:      slices.Clone(in.Payload),
	}
	if expires {
		out.Expire = time.Unix(int64(in.Expire), 0)
	}
	if stored == nil {
		return out, WaypointCreated
	}

	return out, WaypointUpdated
}

// WaypointStore keeps the waypoints in memory for UI reads.
type WaypointStore struct {
	mu      sync.RWMutex
	items   map[uint32]Waypoint
	changes chan struct{}
}

func NewWaypointStore() *WaypointStore {
	return &WaypointStore{
		items:   make(map[uint32]Waypoint),
		changes: make(chan struct{}, 1),
	}
}

func (s *WaypointStore) Load(items []Waypoint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range items {
		s.items[item.ID] = item
	}
	s.notify()
}

// Apply changes the store as ApplyWaypoint says, in one step.
func (s *WaypointStore) Apply(in WaypointPacket, now time.Time) (Waypoint, WaypointOutcome) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var stored *Waypoint
	// One which has expired is gone, also before the timer has removed it.
	if item, ok := s.items[in.ID]; ok && !item.expired(now) {
		stored = &item
	}
	waypoint, outcome := ApplyWaypoint(stored, in, now)
	switch outcome {
	case WaypointCreated, WaypointUpdated:
		s.items[waypoint.ID] = waypoint
		s.notify()
	case WaypointDeleted:
		delete(s.items, waypoint.ID)
		s.notify()
	case WaypointRejected:
	}

	return waypoint, outcome
}

func (s *WaypointStore) Get(id uint32) (Waypoint, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.items[id]

	return item, ok
}

// Snapshot returns all waypoints, the one changed longest ago first.
func (s *WaypointStore) Snapshot() []Waypoint {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Waypoint, 0, len(s.items))
	for _, item := range s.items {
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b Waypoint) int {
		return cmp.Or(a.UpdatedAt.Compare(b.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})

	return out
}

func (s *WaypointStore) Remove(id uint32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return false
	}
	delete(s.items, id)
	s.notify()

	return true
}

// Expire removes the waypoints which have expired by now and returns their IDs.
func (s *WaypointStore) Expire(now time.Time) []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []uint32
	for id, item := range s.items {
		if item.expired(now) {
			delete(s.items, id)
			out = append(out, id)
		}
	}
	if len(out) > 0 {
		s.notify()
	}

	return out
}

// NextExpiry is the earliest time at which a waypoint expires.
func (s *WaypointStore) NextExpiry() (time.Time, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var next time.Time
	for _, item := range s.items {
		if !item.Expire.IsZero() && (next.IsZero() || item.Expire.Before(next)) {
			next = item.Expire
		}
	}

	return next, !next.IsZero()
}

func (s *WaypointStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = make(map[uint32]Waypoint)
	s.notify()
}

// Changes has a value after the store has changed. Changes which come before it
// is read are merged.
func (s *WaypointStore) Changes() <-chan struct{} {
	return s.changes
}

func (s *WaypointStore) notify() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}
