package transport

import (
	"context"
	"errors"
)

// ErrReplaced means that the transport was replaced while it was connecting, so
// connecting again right away uses the new one.
var ErrReplaced = errors.New("connection settings have changed")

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
