package radio

import (
	"bytes"
	"sync/atomic"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// nodeIdentity tells whether the node which is connected is still the same one.
// Unlike nodeNumbers, it keeps the node across connections.
type nodeIdentity struct {
	// Only the connection loop uses num and deviceID.
	num      uint32
	deviceID []byte
	// current counts the nodes connected one after another.
	current atomic.Uint64
}

// recognise returns the identity of the node which tells info. previousNum is
// the number which it has had until now on this connection, or zero.
func (i *nodeIdentity) recognise(info MyInfo, previousNum uint32) uint64 {
	// Without a device ID, only the number and a change seen live can tell.
	same := info.NodeNum == i.num || (previousNum != 0 && previousNum == i.num)
	if len(i.deviceID) > 0 && len(info.DeviceID) > 0 {
		same = bytes.Equal(i.deviceID, info.DeviceID)
	}
	if !same {
		i.current.Add(1)
		// Another node must not inherit it.
		i.deviceID = nil
	}
	i.num = info.NodeNum
	if len(info.DeviceID) > 0 {
		i.deviceID = bytes.Clone(info.DeviceID)
	}

	return i.current.Load()
}

// NodeIdentity is different for each node connected one after another, and zero
// before the first one. It doesn't change when the node only reconnects or takes
// a new number.
func (s *Service) NodeIdentity() uint64 {
	return s.identity.current.Load()
}

// identifyNode takes over what the node says about itself. It returns nil if
// that has no number.
func (s *Service) identifyNode(info MyInfo) *busmsg.LocalNodeInfo {
	if info.NodeNum == 0 {
		return nil
	}
	previousNum := s.nodeNumbers.note(info.NodeNum)
	identity := s.identity.recognise(info, previousNum)
	s.node.identify(formatNodeNum(info.NodeNum))

	return &busmsg.LocalNodeInfo{NodeNum: info.NodeNum, PreviousNum: previousNum, Identity: identity}
}
