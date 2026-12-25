package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"time"
)

var frameHeader = [2]byte{0x94, 0xC3}

type readFullFunc func(buf []byte) error

// frameReadTimeout limits reading the rest of a frame which has begun. It
// replaces the caller's deadline, so that a frame isn't cut in half by it.
const frameReadTimeout = 5 * time.Second

func encodeFrame(payload []byte) ([]byte, error) {
	if len(payload) > math.MaxUint16 {
		return nil, fmt.Errorf("payload too large: %d", len(payload))
	}

	frame := make([]byte, 4+len(payload))
	frame[0] = frameHeader[0]
	frame[1] = frameHeader[1]
	// #nosec G115 -- length is bounded by math.MaxUint16 above.
	payloadLen := uint16(len(payload))
	binary.BigEndian.PutUint16(frame[2:4], payloadLen)
	copy(frame[4:], payload)

	return frame, nil
}

// readFrame waits for a frame with wait. begin is called whenever a frame may
// have started and returns how to read the rest of it.
func readFrame(wait readFullFunc, begin func() readFullFunc) ([]byte, error) {
	readFull, err := resyncToHeader(wait, begin)
	if err != nil {
		return nil, err
	}

	var lenBuf [2]byte
	if err := readFull(lenBuf[:]); err != nil {
		return nil, fmt.Errorf("read frame length: %w", err)
	}
	ln := int(binary.BigEndian.Uint16(lenBuf[:]))
	if ln <= 0 {
		return nil, fmt.Errorf("invalid frame length: %d", ln)
	}

	payload := make([]byte, ln)
	if err := readFull(payload); err != nil {
		return nil, fmt.Errorf("read frame payload: %w", err)
	}

	return payload, nil
}

// resyncToHeader skips everything up to a frame header and returns how to read
// what follows it.
func resyncToHeader(wait readFullFunc, begin func() readFullFunc) (readFullFunc, error) {
	buf := make([]byte, 1)
	for {
		if err := wait(buf); err != nil {
			// Waiting here means that no frame has begun, whatever else was skipped.
			if isDeadline(err) {
				return nil, fmt.Errorf("%w: %w", ErrIdle, err)
			}

			return nil, fmt.Errorf("read frame header byte 1: %w", err)
		}
		if buf[0] != frameHeader[0] {
			continue
		}
		rest := begin()
		if err := rest(buf); err != nil {
			return nil, fmt.Errorf("read frame header byte 2: %w", err)
		}
		if buf[0] == frameHeader[1] {
			return rest, nil
		}
	}
}

// isDeadline reports whether a read ended because its deadline passed. A serial
// port reports the context's error and a socket its own one. A connection that
// timed out in the network stack is neither.
func isDeadline(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded)
}

func ioReadFullFunc(r io.Reader) readFullFunc {
	return func(buf []byte) error {
		_, err := io.ReadFull(r, buf)

		return err
	}
}
