package transport

import (
	"context"
	"errors"
)

// ErrReplaced means that the transport was replaced while it was connecting, so
// connecting again right away uses the new one.
var ErrReplaced = errors.New("connection settings have changed")

// ErrIdle means that ReadFrame's deadline passed before a frame began. The
// connection is still usable: a node has nothing to say most of the time.
var ErrIdle = errors.New("no frame received in time")

// Transport is the common framed I/O contract for transport implementations.
type Transport interface {
	Name() string
	Connect(ctx context.Context) error
	Close() error
	ReadFrame(ctx context.Context) ([]byte, error)
	WriteFrame(ctx context.Context, payload []byte) error
}

// StatusTargetResolver exposes a human-readable endpoint shown in UI status.
type StatusTargetResolver interface {
	StatusTarget() string
}
