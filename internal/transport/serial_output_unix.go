//go:build !windows

package transport

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// fileOutput is a descriptor of our own for writing to the port. The library
// keeps its descriptor blocking and private, so a write to it can't be stopped.
// Ours is non-blocking, which gives writes that a deadline ends.
type fileOutput struct{ *os.File }

// openSerialOutput must come before the library opens the port, as that makes
// the port exclusive.
func openSerialOutput(portName string) (serialOutput, error) {
	// #nosec G304 -- the port is the one the user has chosen.
	file, err := os.OpenFile(portName, os.O_WRONLY|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		// The caller names the port itself.
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return nil, pathErr.Err
		}

		return nil, err
	}

	return fileOutput{file}, nil
}

func (o fileOutput) check() error {
	if err := o.SetWriteDeadline(time.Time{}); err != nil {
		return fmt.Errorf("writes to the port can't be canceled: %w", err)
	}

	return nil
}

// abort sets a deadline in the past, which also ends a waiting write.
func (o fileOutput) abort() error {
	return o.SetWriteDeadline(time.Unix(1, 0))
}
