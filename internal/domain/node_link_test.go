package domain

import (
	"math"
	"testing"
	"time"
)

var linkNow = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

func linkAt(from, to string, snr *float64, age time.Duration) NodeLink {
	return NodeLink{From: from, To: to, SNR: snr, Source: NodeLinkDirect, HeardAt: linkNow.Add(-age)}
}

func snrPtr(v float64) *float64 { return &v }

func changed(s *NodeLinkStore) bool {
	select {
	case <-s.Changes():
		return true
	default:
		return false
	}
}

func onlyPair(t *testing.T, s *NodeLinkStore) NodeLinkPair {
	t.Helper()
	pairs := s.Snapshot(linkNow)
	if len(pairs) != 1 {
		t.Fatalf("expected one pair, got %+v", pairs)
	}

	return pairs[0]
}

func TestNodeLinkStorePairsBothDirections(t *testing.T) {
	s := NewNodeLinkStore()
	s.Observe(linkAt("!00000002", "!00000001", snrPtr(3), time.Hour), linkNow)
	s.Observe(linkAt("!00000001", "!00000002", snrPtr(-12), time.Minute), linkNow)

	pair := onlyPair(t, s)
	if pair.A != "!00000001" || pair.B != "!00000002" || pair.AToB == nil || *pair.AToB.SNR != -12 ||
		pair.BToA == nil || *pair.BToA.SNR != 3 {
		t.Fatalf("unexpected pair: %+v", pair)
	}
	if !pair.HeardAt().Equal(linkNow.Add(-time.Minute)) || *pair.WeakerSNR() != -12 {
		t.Fatalf("unexpected summary: %v %v", pair.HeardAt(), *pair.WeakerSNR())
	}
}

func TestNodeLinkStoreRefuses(t *testing.T) {
	tests := map[string]NodeLink{
		"self":      linkAt("!00000001", "!00000001", nil, 0),
		"no from":   linkAt("", "!00000001", nil, 0),
		"no to":     linkAt("!00000001", "unknown", nil, 0),
		"broadcast": linkAt("!ffffffff", "!00000001", nil, 0),
		"too old":   linkAt("!00000002", "!00000001", nil, NodeLinkMaxAge+time.Second),
	}
	for name, link := range tests {
		t.Run(name, func(t *testing.T) {
			s := NewNodeLinkStore()
			if _, save := s.Observe(link, linkNow); save || changed(s) || len(s.Snapshot(linkNow)) != 0 {
				t.Fatalf("expected %+v to be refused", link)
			}
		})
	}
}

func TestNodeLinkStoreMergesObservations(t *testing.T) {
	const a, b = "!00000001", "!00000002"
	tests := []struct {
		name    string
		first   NodeLink
		next    NodeLink
		snr     *float64
		age     time.Duration
		save    bool
		notifed bool
	}{
		{name: "newer time only", first: linkAt(a, b, snrPtr(1), time.Hour), next: linkAt(a, b, snrPtr(1), 0), snr: snrPtr(1), save: true},
		{name: "signal within its class", first: linkAt(a, b, snrPtr(1), time.Hour), next: linkAt(a, b, snrPtr(2), 0), snr: snrPtr(2), save: true},
		{name: "another class", first: linkAt(a, b, snrPtr(1), time.Hour), next: linkAt(a, b, snrPtr(-10), 0), snr: snrPtr(-10), save: true, notifed: true},
		{name: "newer without signal", first: linkAt(a, b, snrPtr(1), time.Hour), next: linkAt(a, b, nil, 0), snr: snrPtr(1), save: true},
		{name: "signal appears", first: linkAt(a, b, nil, time.Hour), next: linkAt(a, b, snrPtr(1), 0), snr: snrPtr(1), save: true, notifed: true},
		{name: "older is ignored", first: linkAt(a, b, snrPtr(1), 0), next: linkAt(a, b, snrPtr(-20), time.Hour), snr: snrPtr(1)},
		{name: "older gives a missing signal", first: linkAt(a, b, nil, 0), next: linkAt(a, b, snrPtr(1), time.Hour), snr: snrPtr(1), save: true, notifed: true},
		{name: "the same again", first: linkAt(a, b, snrPtr(1), 0), next: linkAt(a, b, snrPtr(1), 0), snr: snrPtr(1)},
		{name: "signal of NaN", first: linkAt(a, b, nil, 0), next: linkAt(a, b, snrPtr(math.NaN()), 0)},
		{name: "from the future", first: linkAt(a, b, nil, time.Hour), next: linkAt(a, b, nil, -time.Hour), save: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewNodeLinkStore()
			s.Observe(tt.first, linkNow)
			changed(s)
			_, save := s.Observe(tt.next, linkNow)
			if notified := changed(s); save != tt.save || notified != tt.notifed {
				t.Fatalf("save %v notified %v", save, notified)
			}
			got := onlyPair(t, s).AToB
			if (got.SNR == nil) != (tt.snr == nil) || (tt.snr != nil && *got.SNR != *tt.snr) {
				t.Fatalf("unexpected signal: %+v", got)
			}
			if !got.HeardAt.Equal(linkNow.Add(-tt.age)) {
				t.Fatalf("unexpected time: %v", got.HeardAt)
			}
		})
	}
}

// Observations without a signal must not keep an old one alive for ever.
func TestNodeLinkStoreDropsAnOldSignal(t *testing.T) {
	s := NewNodeLinkStore()
	s.Observe(linkAt("!00000001", "!00000002", snrPtr(1), 71*time.Hour), linkNow)
	s.Observe(linkAt("!00000001", "!00000002", nil, time.Hour), linkNow)
	later := linkNow.Add(2 * time.Hour)
	changed(s)

	got, _ := s.Observe(NodeLink{From: "!00000001", To: "!00000002", Source: NodeLinkTraceroute, HeardAt: later}, later)
	if got.SNR != nil || got.Source != NodeLinkTraceroute || !changed(s) {
		t.Fatalf("expected the signal to be gone, got %+v", got)
	}
}

// A clock which was ahead and is set right again must not freeze a link.
func TestNodeLinkStoreAfterAClockWhichWasAhead(t *testing.T) {
	const a, b = "!00000001", "!00000002"
	ahead := linkNow.Add(1000 * time.Hour)
	first := NodeLink{From: a, To: b, SNR: snrPtr(1), Source: NodeLinkDirect, HeardAt: ahead}

	t.Run("new observation", func(t *testing.T) {
		s := NewNodeLinkStore()
		s.Observe(first, ahead)
		if _, save := s.Observe(linkAt(a, b, snrPtr(-20), 0), linkNow); !save {
			t.Fatal("expected the link to be saved")
		}
		got := onlyPair(t, s).AToB
		if *got.SNR != -20 || !got.HeardAt.Equal(linkNow) || !got.SNRAt.Equal(linkNow) {
			t.Fatalf("unexpected link: %+v", got)
		}
	})
	t.Run("expiry", func(t *testing.T) {
		s := NewNodeLinkStore()
		s.Observe(first, ahead)
		s.Expire(linkNow)
		s.Expire(linkNow.Add(NodeLinkMaxAge + time.Second))
		if got := s.Snapshot(linkNow); len(got) != 0 {
			t.Fatalf("expected the link to age from now, got %+v", got)
		}
	})
}

func TestNodeLinkStoreForgetsAnOldSignal(t *testing.T) {
	const a, b = "!00000001", "!00000002"
	s := NewNodeLinkStore()
	s.Observe(linkAt(a, b, snrPtr(1), 71*time.Hour), linkNow)
	s.Observe(linkAt(a, b, nil, time.Hour), linkNow)
	later := linkNow.Add(2 * time.Hour)

	if got := s.Snapshot(later); len(got) != 1 || got[0].AToB.SNR != nil || !got[0].AToB.SNRAt.IsZero() {
		t.Fatalf("expected an unknown signal, got %+v", got)
	}
	changed(s)
	s.Expire(later)
	if !changed(s) || onlyPair(t, s).AToB.SNR != nil {
		t.Fatal("expected the signal to be cleared with a change")
	}
	s.Expire(later)
	if changed(s) {
		t.Fatal("expected no further change")
	}
}

// The signal has been shown as unknown, so a new one is a change also before
// the old one is cleared.
func TestNodeLinkStoreTellsOfASignalAfterAnOldOne(t *testing.T) {
	const a, b = "!00000001", "!00000002"
	s := NewNodeLinkStore()
	s.Observe(linkAt(a, b, snrPtr(1), 71*time.Hour), linkNow)
	s.Observe(linkAt(a, b, nil, time.Hour), linkNow)
	changed(s)
	later := linkNow.Add(2 * time.Hour)

	s.Observe(NodeLink{From: a, To: b, SNR: snrPtr(1), Source: NodeLinkDirect, HeardAt: later}, later)
	if !changed(s) {
		t.Fatal("expected a change")
	}
}

func TestNodeLinkStoreTellsOfAnOldSignalOnAnOlderObservation(t *testing.T) {
	const a, b = "!00000001", "!00000002"
	s := NewNodeLinkStore()
	s.Observe(linkAt(a, b, snrPtr(1), 71*time.Hour), linkNow)
	s.Observe(linkAt(a, b, nil, time.Hour), linkNow)
	changed(s)

	if _, save := s.Observe(linkAt(a, b, nil, 2*time.Hour), linkNow.Add(2*time.Hour)); save || !changed(s) {
		t.Fatal("expected a change without anything to save")
	}
}

func TestNodeLinkStoreExpires(t *testing.T) {
	s := NewNodeLinkStore()
	s.Load([]NodeLink{
		linkAt("!00000001", "!00000002", nil, NodeLinkMaxAge-time.Minute),
		linkAt("!00000001", "!00000003", nil, 0),
	}, linkNow)
	if !changed(s) {
		t.Fatal("expected loading to be a change")
	}
	later := linkNow.Add(time.Hour)
	if got := s.Snapshot(later); len(got) != 1 || got[0].B != "!00000003" {
		t.Fatalf("expected the old pair to be left out, got %+v", got)
	}
	s.Expire(later)
	if !changed(s) || len(s.Snapshot(linkNow)) != 1 {
		t.Fatal("expected the old link to be removed")
	}
	s.Expire(later)
	if changed(s) {
		t.Fatal("expected no change without a removal")
	}
}

func TestNodeLinkStoreReturnsNewestPairFirstAndResets(t *testing.T) {
	s := NewNodeLinkStore()
	s.Observe(linkAt("!00000001", "!00000002", nil, time.Hour), linkNow)
	s.Observe(linkAt("!00000003", "!00000001", nil, 0), linkNow)
	if got := s.Snapshot(linkNow); len(got) != 2 || got[0].B != "!00000003" {
		t.Fatalf("unexpected order: %+v", got)
	}
	changed(s)
	s.Reset()
	if !changed(s) || len(s.Snapshot(linkNow)) != 0 {
		t.Fatal("expected an empty store")
	}
}
