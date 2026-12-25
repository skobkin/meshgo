package persistence

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"
)

// ErrWriterStopped means that the queue stopped before it ran the command.
var ErrWriterStopped = errors.New("db writer queue is stopped")

type writeCmd struct {
	name string
	fn   func(context.Context) error
	// wait is nil for commands that nobody waits for.
	wait *writeWait
}

type writeWait struct {
	ctx context.Context
	// claimed is taken either by the worker, which then runs the command and
	// reports to done, or by a waiter that gives up, so that it never runs.
	claimed atomic.Bool
	done    chan error
}

// WriterQueue runs persistence commands asynchronously with bounded retries.
type WriterQueue struct {
	logger *slog.Logger
	queue  chan writeCmd
	// stopped is closed when no more commands will run.
	stopped chan struct{}
}

func NewWriterQueue(logger *slog.Logger, capacity int) *WriterQueue {
	if capacity <= 0 {
		capacity = 256
	}

	return &WriterQueue{
		logger: logger,
		queue:  make(chan writeCmd, capacity),

		stopped: make(chan struct{}),
	}
}

func (w *WriterQueue) Enqueue(name string, fn func(context.Context) error) {
	cmd := writeCmd{name: name, fn: fn}
	select {
	case w.queue <- cmd:
	default:
		go func() { w.queue <- cmd }()
	}
}

// EnqueueAndWait runs fn on the queue and returns the result of its last attempt.
// It sets no time limit of its own. When ctx ends or the queue stops, a command
// that has not started never runs; a running one has its context cancelled and
// its result is still awaited, so no failure is reported for committed work.
func (w *WriterQueue) EnqueueAndWait(ctx context.Context, name string, fn func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	wait := &writeWait{ctx: ctx, done: make(chan error, 1)}
	select {
	case w.queue <- writeCmd{name: name, fn: fn, wait: wait}:
	case <-ctx.Done():
		return ctx.Err()
	case <-w.stopped:
		return ErrWriterStopped
	}

	var cause error
	select {
	case err := <-wait.done:
		return err
	case <-ctx.Done():
		cause = ctx.Err()
	case <-w.stopped:
		cause = ErrWriterStopped
	}
	if wait.claimed.CompareAndSwap(false, true) {
		return cause
	}

	return <-wait.done
}

func (w *WriterQueue) Start(ctx context.Context) {
	go func() {
		defer close(w.stopped)
		for {
			select {
			case <-ctx.Done():
				return
			case cmd := <-w.queue:
				w.run(ctx, cmd)
			}
		}
	}()
}

func (w *WriterQueue) run(ctx context.Context, cmd writeCmd) {
	if cmd.wait == nil {
		_ = w.runWithRetry(ctx, cmd)

		return
	}
	// Both cases of the worker's select can be ready, and a stopped queue must not
	// start new work.
	if ctx.Err() != nil || cmd.wait.ctx.Err() != nil || !cmd.wait.claimed.CompareAndSwap(false, true) {
		return
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(cmd.wait.ctx, cancel)
	defer stop()

	cmd.wait.done <- w.runWithRetry(runCtx, cmd)
}

func (w *WriterQueue) runWithRetry(ctx context.Context, cmd writeCmd) error {
	const maxAttempts = 3
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err = cmd.fn(ctx); err == nil {
			return nil
		}
		w.logger.Error("db write failed", "cmd", cmd.name, "attempt", attempt, "error", err)
		if attempt == maxAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(attempt) * 300 * time.Millisecond):
		}
	}

	return err
}
