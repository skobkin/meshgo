package winble

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// completion is told when an asynchronous operation ends. notify never blocks and
// may be called at any time, also after nobody waits anymore.
type completion struct {
	once sync.Once
	done chan struct{}
}

func newCompletion() *completion {
	return &completion{done: make(chan struct{})}
}

func (c *completion) notify() {
	c.once.Do(func() { close(c.done) })
}

// wait waits for the operation. When ctx ends first, it cancels the operation,
// gives it grace to end and returns the error of ctx. ended tells whether the
// operation is over.
func (c *completion) wait(ctx context.Context, cancel func(), grace time.Duration) (ended bool, err error) {
	select {
	case <-c.done:
		return true, nil
	case <-ctx.Done():
	}
	// The operation may have ended at the same moment.
	select {
	case <-c.done:
		return true, nil
	default:
	}

	cancel()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-c.done:
		return true, contextError(ctx)
	case <-timer.C:
		return false, contextError(ctx)
	}
}

// retryUnreachable repeats the operation while the node is unreachable and ctx
// lives. A deadline which ends the retries after an unreachable attempt matches
// both ErrUnreachable and context.DeadlineExceeded. A cancellation says nothing
// about the node.
func retryUnreachable(
	ctx context.Context, name string, interval time.Duration, operation func() error,
) error {
	unreachable := false
	for {
		err := operation()
		if !errors.Is(err, ErrUnreachable) {
			// The limit may hit while a retry is running.
			if unreachable && errors.Is(err, context.DeadlineExceeded) {
				return fmt.Errorf("%w (%w)", ErrUnreachable, err)
			}

			return err
		}
		unreachable = true
		logger().Debug("node unreachable", "operation", name, "error", err)
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("%w (%w)", err, errNoAnswer)
			}

			return ctx.Err()
		case <-time.After(interval):
		}
	}
}
