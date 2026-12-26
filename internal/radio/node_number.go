package radio

import "sync"

// nodeNumbers follows the number of the node on the current connection. Firmware
// 2.8 changes it while it is being configured, and then sends a MyInfo alone.
type nodeNumbers struct {
	mu      sync.Mutex
	current uint32
	former  map[uint32]bool
	// channelsStale tells that the channels have not been asked for since the
	// last change. The codec forgets the unnamed ones at any MyInfo.
	channelsStale bool
	// downloading is set after a reboot until the node tells its number, which
	// it does as a part of the download which follows.
	downloading bool
}

// note records the number which the node tells, and returns the previous one if
// it differs.
func (n *nodeNumbers) note(num uint32) uint32 {
	n.mu.Lock()
	defer n.mu.Unlock()
	previous := n.current
	n.current = num
	downloading := n.downloading
	n.downloading = false
	if previous == 0 || previous == num {
		return 0
	}
	if n.former == nil {
		n.former = make(map[uint32]bool)
	}
	n.former[previous] = true
	delete(n.former, num)
	n.channelsStale = !downloading

	return previous
}

// rebooted tells that the node has restarted and is asked for everything.
func (n *nodeNumbers) rebooted() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.downloading = true
}

// forget is for the end of a connection: the next one may be to another node.
func (n *nodeNumbers) forget() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.current, n.former, n.channelsStale, n.downloading = 0, nil, false, false
}

func (n *nodeNumbers) resolve(num uint32) uint32 {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.former[num] {
		return n.current
	}

	return num
}

func (n *nodeNumbers) takeStale() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	stale := n.channelsStale
	n.channelsStale = false

	return stale
}

// ResolveLocalNode returns the current number of the connected node if num is
// one which it has had on this connection, and num otherwise.
func (s *Service) ResolveLocalNode(num uint32) uint32 {
	return s.nodeNumbers.resolve(num)
}

// RequestStaleChannels asks for the channels again if the node has changed its
// number and they haven't been asked for since. It doesn't wait.
func (s *Service) RequestStaleChannels() {
	if s.nodeNumbers.takeStale() {
		s.RequestFullConfig()
	}
}
