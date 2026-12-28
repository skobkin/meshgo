package radio

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/skobkin/meshgo/internal/domain"
)

// The user reads these as they are.
//
//nolint:staticcheck // ST1005: they are whole sentences for the send status.
var (
	// ErrNodeChanged refuses a message which was meant to go out through another
	// node than the connected one.
	ErrNodeChanged = errors.New("The connected node has changed, check the chat and send again")
	// ErrNodeUnknown refuses a message while the node has not told who it is.
	// Nothing was transmitted.
	ErrNodeUnknown = errors.New("The node is not ready yet, send again in a moment")
)

// connectedNode is the node of the current connection. Unlike the codec's local
// node it is unknown between two connections, because the next one may lead to
// another device.
type connectedNode struct {
	// lock is held while a message goes out, so that no new connection can start
	// between checking the node and writing to it.
	lock chanLock
	id   atomic.Pointer[string]
}

func (n *connectedNode) identify(id string) {
	id = domain.NormalizeNodeID(id)
	n.id.Store(&id)
}

// drop makes the node unknown at once. forget has to follow, as it waits for a
// message which is going out.
func (n *connectedNode) drop() {
	n.id.Store(nil)
}

// forget is called once the connection is closed, before another one is made.
func (n *connectedNode) forget(ctx context.Context) {
	// Without the lock the service is stopping, and nothing is connected again.
	if n.lock.lock(ctx) {
		defer n.lock.unlock()
	}
	n.id.Store(nil)
}

// checkRequestNode tells why a request for the node want can't be sent. A number
// which the node has had before on this connection is as good as its current one,
// as firmware 2.8 changes it while it is being configured. An empty want isn't
// checked.
func (s *Service) checkRequestNode(want string) error {
	if want == "" {
		return nil
	}
	// Read before the numbers: handleFrame notes a new one before the node is
	// identified by it.
	id := s.node.id.Load()
	if id == nil {
		return ErrNodeUnknown
	}
	if s.currentNodeID(*id) != s.currentNodeID(domain.NormalizeNodeID(want)) {
		return ErrNodeChanged
	}

	return nil
}

// currentNodeID replaces a former number of the connected node in id by its
// current one.
func (s *Service) currentNodeID(id string) string {
	num, err := strconv.ParseUint(strings.TrimPrefix(id, "!"), 16, 32)
	if err != nil {
		return id
	}

	return formatNodeNum(s.nodeNumbers.resolve(uint32(num)))
}

// check tells why a message for the node want can't be sent. The answer holds
// until the message is written if the caller has the lock, or a ticket of the
// connection from before.
func (n *connectedNode) check(want string) error {
	switch id := n.id.Load(); {
	case id == nil:
		return ErrNodeUnknown
	case *id != domain.NormalizeNodeID(want):
		return ErrNodeChanged
	default:
		return nil
	}
}
