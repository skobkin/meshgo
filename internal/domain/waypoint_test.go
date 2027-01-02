package domain

import (
	"math"
	"testing"
	"time"
)

const (
	waypointOwner = "!00000002"
	waypointOther = "!00000003"
)

const waypointNow uint32 = 1_800_000_000

func waypointPacket(from string, change ...func(*WaypointPacket)) WaypointPacket {
	lat, lon := 55.5, 37.5
	out := WaypointPacket{ID: 7, From: from, Latitude: &lat, Longitude: &lon, Name: "Camp", ChatKey: "channel:0"}
	for _, apply := range change {
		apply(&out)
	}

	return out
}

func TestApplyWaypoint(t *testing.T) {
	now := time.Unix(int64(waypointNow), 0)
	unlocked := &Waypoint{ID: 7, From: waypointOwner, Name: "Old"}
	locked := &Waypoint{ID: 7, From: waypointOwner, LockedTo: waypointOwner, Name: "Old"}
	expire := func(v uint32) func(*WaypointPacket) { return func(p *WaypointPacket) { p.Expire = v } }
	lockedTo := func(v string) func(*WaypointPacket) { return func(p *WaypointPacket) { p.LockedTo = v } }
	noPlace := func(p *WaypointPacket) { p.Latitude, p.Longitude = nil, nil }

	for name, tc := range map[string]struct {
		stored *Waypoint
		in     WaypointPacket
		want   WaypointOutcome
	}{
		"new":                    {in: waypointPacket(waypointOwner), want: WaypointCreated},
		"known":                  {stored: unlocked, in: waypointPacket(waypointOwner), want: WaypointUpdated},
		"anyone edits":           {stored: unlocked, in: waypointPacket(waypointOther), want: WaypointUpdated},
		"owner edits locked":     {stored: locked, in: waypointPacket(waypointOwner, lockedTo(waypointOwner)), want: WaypointUpdated},
		"owner unlocks":          {stored: locked, in: waypointPacket(waypointOwner), want: WaypointUpdated},
		"other edits locked":     {stored: locked, in: waypointPacket(waypointOther), want: WaypointRejected},
		"other takes over":       {stored: locked, in: waypointPacket(waypointOther, lockedTo(waypointOther)), want: WaypointRejected},
		"other deletes locked":   {stored: locked, in: waypointPacket(waypointOther, expire(1)), want: WaypointRejected},
		"locked to another node": {in: waypointPacket(waypointOther, lockedTo(waypointOwner)), want: WaypointRejected},
		"delete":                 {stored: unlocked, in: waypointPacket(waypointOther, expire(1)), want: WaypointDeleted},
		"delete without place":   {stored: unlocked, in: waypointPacket(waypointOwner, expire(1), noPlace), want: WaypointDeleted},
		"past expiry deletes":    {stored: unlocked, in: waypointPacket(waypointOwner, expire(waypointNow)), want: WaypointDeleted},
		"delete of unknown":      {in: waypointPacket(waypointOwner, expire(1)), want: WaypointRejected},
		"expired unknown":        {in: waypointPacket(waypointOwner, expire(100)), want: WaypointRejected},
		"no place":               {in: waypointPacket(waypointOwner, noPlace), want: WaypointRejected},
		"bad place": {in: waypointPacket(waypointOwner, func(p *WaypointPacket) {
			v := 91.0
			p.Latitude = &v
		}), want: WaypointRejected},
		"no id":     {in: waypointPacket(waypointOwner, func(p *WaypointPacket) { p.ID = 0 }), want: WaypointRejected},
		"no sender": {in: waypointPacket("unknown"), want: WaypointRejected},
	} {
		t.Run(name, func(t *testing.T) {
			got, outcome := ApplyWaypoint(tc.stored, tc.in, now)
			if outcome != tc.want {
				t.Fatalf("outcome %v, want %v", outcome, tc.want)
			}
			if outcome == WaypointDeleted && got.Name != tc.stored.Name {
				t.Fatalf("expected the stored waypoint, got %+v", got)
			}
		})
	}
}

func TestApplyWaypoint_Expiry(t *testing.T) {
	now := time.Unix(int64(waypointNow), 0)
	for name, tc := range map[string]struct {
		expire uint32
		want   time.Time
	}{
		"never":              {expire: 0},
		"never from Android": {expire: math.MaxInt32},
		"later":              {expire: 1_800_000_060, want: time.Unix(1_800_000_060, 0)},
	} {
		t.Run(name, func(t *testing.T) {
			in := waypointPacket(waypointOwner)
			in.Expire = tc.expire
			got, outcome := ApplyWaypoint(nil, in, now)
			if outcome != WaypointCreated || !got.Expire.Equal(tc.want) {
				t.Fatalf("got %v %v, want expiry %v", outcome, got.Expire, tc.want)
			}
		})
	}
}

func TestWaypointStoreExpires(t *testing.T) {
	now := time.Unix(int64(waypointNow), 0)
	store := NewWaypointStore()
	in := waypointPacket(waypointOwner)
	in.Expire = waypointNow + 60
	if _, outcome := store.Apply(in, now); outcome != WaypointCreated {
		t.Fatalf("outcome %v", outcome)
	}
	if next, ok := store.NextExpiry(); !ok || !next.Equal(now.Add(time.Minute)) {
		t.Fatalf("next expiry %v %v", next, ok)
	}
	if got := store.Expire(now.Add(59 * time.Second)); len(got) != 0 {
		t.Fatalf("expired too early: %v", got)
	}
	// An expired one which is still there doesn't count as known.
	again := waypointPacket(waypointOwner)
	if _, outcome := store.Apply(again, now.Add(2*time.Minute)); outcome != WaypointCreated {
		t.Fatalf("outcome %v", outcome)
	}
	store.Apply(in, now)
	if got := store.Expire(now.Add(time.Minute)); len(got) != 1 || len(store.Snapshot()) != 0 {
		t.Fatalf("expired %v", got)
	}
	if _, ok := store.NextExpiry(); ok {
		t.Fatal("expected no next expiry")
	}
}
