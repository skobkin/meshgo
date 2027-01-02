package domain

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// NodeLinkMaxAge is how long a link is shown after it was last heard of.
const NodeLinkMaxAge = 72 * time.Hour

// NodeLinkSource tells how the app has learned of a link.
type NodeLinkSource string

const (
	NodeLinkDirect       NodeLinkSource = "direct"
	NodeLinkNeighborInfo NodeLinkSource = "neighbor_info"
	NodeLinkTraceroute   NodeLinkSource = "traceroute"
)

// NodeLink tells that the node To has heard the node From over the radio.
type NodeLink struct {
	From string
	To   string
	// SNR is the signal as To received it, nil if unknown.
	SNR *float64
	// SNRAt is when SNR was measured. It is older than HeardAt if a later
	// observation came without a signal.
	SNRAt time.Time
	// Source is where SNR comes from, or the last observation if there is none.
	Source  NodeLinkSource
	HeardAt time.Time
}

// NodeLinkReport is what one packet tells about links.
type NodeLinkReport struct {
	Links []NodeLink
	// ReceivedAt is when the app has received the packet.
	ReceivedAt time.Time
}

// NodeLinkPair is what is known about the link of two nodes in both directions.
// A is the smaller ID.
type NodeLinkPair struct {
	A, B string
	// AToB tells that B has heard A, and BToA the other way. At least one is set.
	AToB, BToA *NodeLink
}

// HeardAt is when the pair was last heard of in either direction.
func (p NodeLinkPair) HeardAt() time.Time {
	var out time.Time
	for _, link := range []*NodeLink{p.AToB, p.BToA} {
		if link != nil && link.HeardAt.After(out) {
			out = link.HeardAt
		}
	}

	return out
}

// WeakerSNR is the lower of the known signals of the directions, nil if none is
// known.
func (p NodeLinkPair) WeakerSNR() *float64 {
	var out *float64
	for _, link := range []*NodeLink{p.AToB, p.BToA} {
		if link != nil && link.SNR != nil && (out == nil || *link.SNR < *out) {
			out = link.SNR
		}
	}

	return out
}

type nodeLinkKey struct{ from, to string }

// NodeLinkStore keeps the links between nodes in memory for UI reads.
type NodeLinkStore struct {
	mu      sync.RWMutex
	items   map[nodeLinkKey]NodeLink
	changes chan struct{}
}

func NewNodeLinkStore() *NodeLinkStore {
	return &NodeLinkStore{
		items:   make(map[nodeLinkKey]NodeLink),
		changes: make(chan struct{}, 1),
	}
}

// Load adds what was saved.
func (s *NodeLinkStore) Load(items []NodeLink, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, item := range items {
		s.observe(item, now)
	}
}

// Observe adds an observation. It returns the link as it is kept now, and
// whether that differs from what was kept before and so has to be saved.
func (s *NodeLinkStore) Observe(link NodeLink, now time.Time) (NodeLink, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.observe(link, now)
}

func (s *NodeLinkStore) observe(link NodeLink, now time.Time) (NodeLink, bool) {
	link.From, link.To = NormalizeNodeID(link.From), NormalizeNodeID(link.To)
	if link.From == "" || link.To == "" || link.From == link.To {
		return NodeLink{}, false
	}
	// A clock which is ahead must not keep a link for longer.
	if link.HeardAt.After(now) {
		link.HeardAt = now
	}
	if now.Sub(link.HeardAt) > NodeLinkMaxAge {
		return NodeLink{}, false
	}
	if link.SNR != nil && (math.IsNaN(*link.SNR) || math.IsInf(*link.SNR, 0)) {
		link.SNR = nil
	}
	switch {
	case link.SNR == nil:
		link.SNRAt = time.Time{}
	case link.SNRAt.IsZero() || link.SNRAt.After(link.HeardAt):
		link.SNRAt = link.HeardAt
	}

	key := nodeLinkKey{from: link.From, to: link.To}
	old, known := s.items[key]
	// A drawing may still show the signal as stored, or already as it counts now.
	drawn := nodeLinkSignal(old.SNR)
	if known {
		old = old.asOf(now)
		s.items[key] = old
	}
	// One which has expired is gone, also before it is removed.
	known = known && now.Sub(old.HeardAt) <= NodeLinkMaxAge
	if known {
		link = mergeNodeLinks(old, link)
		if sameNodeLink(old, link) {
			// The signal may have got too old since it was drawn.
			if nodeLinkSignal(old.SNR) != drawn {
				s.notify()
			}

			return old, false
		}
	}
	s.items[key] = link
	// A new time alone changes nothing which is drawn.
	signal := nodeLinkSignal(link.SNR)
	if !known || signal != drawn || signal != nodeLinkSignal(old.SNR) {
		s.notify()
	}

	return link, true
}

// asOf is the link as it counts at now. Times which a clock has put ahead are
// brought back, and an old signal is unknown.
func (l NodeLink) asOf(now time.Time) NodeLink {
	if l.HeardAt.After(now) {
		l.HeardAt = now
	}
	if l.SNRAt.After(now) {
		l.SNRAt = now
	}
	if l.SNR != nil && now.Sub(l.SNRAt) > NodeLinkMaxAge {
		l.SNR, l.SNRAt = nil, time.Time{}
	}

	return l
}

// mergeNodeLinks keeps the latest time and the latest signal, as an
// observation without one doesn't say that the signal has changed.
func mergeNodeLinks(old, next NodeLink) NodeLink {
	newer, older := next, old
	if old.HeardAt.After(next.HeardAt) {
		newer, older = old, next
	}
	out := newer
	if older.SNR != nil && (newer.SNR == nil || older.SNRAt.After(newer.SNRAt)) &&
		newer.HeardAt.Sub(older.SNRAt) <= NodeLinkMaxAge {
		out.SNR, out.SNRAt, out.Source = older.SNR, older.SNRAt, older.Source
	}
	// A signal which is too old by now isn't carried along.
	if out.SNR != nil && out.HeardAt.Sub(out.SNRAt) > NodeLinkMaxAge {
		out.SNR, out.SNRAt = nil, time.Time{}
	}

	return out
}

func sameNodeLink(a, b NodeLink) bool {
	sameSNR := (a.SNR == nil && b.SNR == nil) || (a.SNR != nil && b.SNR != nil && *a.SNR == *b.SNR)

	return sameSNR && a.Source == b.Source && a.SNRAt.Equal(b.SNRAt) && a.HeardAt.Equal(b.HeardAt)
}

// nodeLinkSignal is the quality class of a signal, by which links are told apart
// on the map.
func nodeLinkSignal(snr *float64) int {
	switch {
	case snr == nil:
		return 0
	case float32(*snr) >= SNRGood:
		return 1
	case float32(*snr) >= SNRFair:
		return 2
	default:
		return 3
	}
}

// Snapshot returns the pairs of nodes which were heard of within NodeLinkMaxAge,
// the one heard of last first.
func (s *NodeLinkStore) Snapshot(now time.Time) []NodeLinkPair {
	s.mu.RLock()
	defer s.mu.RUnlock()

	pairs := make(map[nodeLinkKey]NodeLinkPair, len(s.items))
	for _, item := range s.items {
		if now.Sub(item.HeardAt) > NodeLinkMaxAge {
			continue
		}
		key := nodeLinkKey{from: min(item.From, item.To), to: max(item.From, item.To)}
		pair := pairs[key]
		pair.A, pair.B = key.from, key.to
		item = item.asOf(now)
		if item.SNR != nil {
			snr := *item.SNR
			item.SNR = &snr
		}
		if item.From == pair.A {
			pair.AToB = &item
		} else {
			pair.BToA = &item
		}
		pairs[key] = pair
	}

	out := make([]NodeLinkPair, 0, len(pairs))
	for _, pair := range pairs {
		out = append(out, pair)
	}
	slices.SortFunc(out, func(a, b NodeLinkPair) int {
		return cmp.Or(b.HeardAt().Compare(a.HeardAt()), strings.Compare(a.A, b.A), strings.Compare(a.B, b.B))
	})

	return out
}

// Expire removes the links which were not heard of within NodeLinkMaxAge, and
// the signals which are older than that.
func (s *NodeLinkStore) Expire(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	for key, item := range s.items {
		current := item.asOf(now)
		if now.Sub(current.HeardAt) > NodeLinkMaxAge {
			delete(s.items, key)
			changed = true

			continue
		}
		s.items[key] = current
		changed = changed || nodeLinkSignal(item.SNR) != nodeLinkSignal(current.SNR)
	}
	if changed {
		s.notify()
	}
}

func (s *NodeLinkStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = make(map[nodeLinkKey]NodeLink)
	s.notify()
}

// Changes has a value after the map of links would look different: a direction
// is new or gone, or its signal has another quality. New times and small changes
// of a signal don't count. Changes which come before it is read are merged.
func (s *NodeLinkStore) Changes() <-chan struct{} {
	return s.changes
}

func (s *NodeLinkStore) notify() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}
