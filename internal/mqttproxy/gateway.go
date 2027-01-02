package mqttproxy

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// gatewayWait is how long the node may take to give back a packet which was
	// sent to it. It drops what it has no use for.
	gatewayWait = 10 * time.Second
	// gatewayLimit bounds the packets which are waited for.
	gatewayLimit = 64
)

type packetKey struct{ from, id uint32 }

type uplink struct {
	gateway uint32
	at      time.Time
}

// uplinks remembers which gateway has uplinked a packet which is on its way to
// the node.
type uplinks struct {
	mu      sync.Mutex
	waiting map[packetKey]uplink
}

// note keeps the first gateway of a packet: the node takes the first copy only.
func (u *uplinks) note(from, id, gateway uint32, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	key := packetKey{from, id}
	if old, ok := u.waiting[key]; ok && now.Sub(old.at) <= gatewayWait {
		return
	}
	if u.waiting == nil {
		u.waiting = make(map[packetKey]uplink)
	}
	if len(u.waiting) >= gatewayLimit {
		u.evict(now)
	}
	u.waiting[key] = uplink{gateway: gateway, at: now}
}

// evict drops what has waited too long, or else the oldest. The lock is held.
func (u *uplinks) evict(now time.Time) {
	var oldest packetKey
	var oldestAt time.Time
	for key, entry := range u.waiting {
		if now.Sub(entry.at) > gatewayWait {
			delete(u.waiting, key)
		} else if oldestAt.IsZero() || entry.at.Before(oldestAt) {
			oldest, oldestAt = key, entry.at
		}
	}
	if len(u.waiting) >= gatewayLimit {
		delete(u.waiting, oldest)
	}
}

// take gives the gateway of a packet which the node has now received.
func (u *uplinks) take(from, id uint32, now time.Time) (gateway uint32, ok bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	key := packetKey{from, id}
	entry, ok := u.waiting[key]
	delete(u.waiting, key)

	return entry.gateway, ok && now.Sub(entry.at) <= gatewayWait
}

// gatewayNum reads a gateway ID like !0000abcd.
func gatewayNum(id string) (uint32, bool) {
	digits, ok := strings.CutPrefix(id, "!")
	if !ok || len(digits) != 8 {
		return 0, false
	}
	num, err := strconv.ParseUint(digits, 16, 32)

	return uint32(num), err == nil && num != 0
}
