package persistence

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
)

func newTestWriterQueue(capacity int) *WriterQueue {
	return NewWriterQueue(slog.New(slog.NewTextHandler(io.Discard, nil)), capacity)
}

func TestWriterQueueEnqueueAndWaitReturnsLastAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		queue := newTestWriterQueue(1)
		queue.Start(ctx)

		first, last := errors.New("first"), errors.New("last")
		attempts := 0
		err := queue.EnqueueAndWait(ctx, "fail", func(context.Context) error {
			attempts++
			if attempts < 3 {
				return first
			}

			return last
		})
		if !errors.Is(err, last) || attempts != 3 {
			t.Fatalf("got %v after %d attempts", err, attempts)
		}

		attempts = 0
		err = queue.EnqueueAndWait(ctx, "recover", func(context.Context) error {
			attempts++
			if attempts < 3 {
				return first
			}

			return nil
		})
		if err != nil || attempts != 3 {
			t.Fatalf("got %v after %d attempts", err, attempts)
		}
	})
}

func TestWriterQueueEnqueueAndWaitCancelledBeforeStartNeverRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queueCtx, stop := context.WithCancel(context.Background())
		defer stop()
		queue := newTestWriterQueue(4)
		queue.Start(queueCtx)
		release := make(chan struct{})
		queue.Enqueue("block", func(context.Context) error {
			<-release

			return nil
		})

		ctx, cancel := context.WithCancel(context.Background())
		ran := false
		result := make(chan error, 1)
		go func() {
			result <- queue.EnqueueAndWait(ctx, "abandoned", func(context.Context) error {
				ran = true

				return nil
			})
		}()
		synctest.Wait()
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
		close(release)
		synctest.Wait()
		if ran {
			t.Fatalf("command ran after its failure was reported")
		}
	})
}

func TestWriterQueueEnqueueAndWaitDoneContext(t *testing.T) {
	queue := newTestWriterQueue(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := queue.EnqueueAndWait(ctx, "never", func(context.Context) error {
		t.Errorf("must not run")

		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestWriterQueueEnqueueAndWaitReportsRunningCommandResult(t *testing.T) {
	// The command commits although the caller gives up in the middle of it.
	synctest.Test(t, func(t *testing.T) {
		queueCtx, stop := context.WithCancel(context.Background())
		defer stop()
		queue := newTestWriterQueue(1)
		queue.Start(queueCtx)

		ctx, cancel := context.WithCancel(context.Background())
		release := make(chan struct{})
		var fnCtx context.Context
		result := make(chan error, 1)
		go func() {
			result <- queue.EnqueueAndWait(ctx, "commit", func(c context.Context) error {
				fnCtx = c
				<-release

				return nil
			})
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if len(result) != 0 {
			t.Fatalf("returned while the command was running")
		}
		if fnCtx.Err() == nil {
			t.Fatalf("the command was not told to stop")
		}
		close(release)
		if err := <-result; err != nil {
			t.Fatalf("reported failure for committed work: %v", err)
		}
	})
}

func TestWriterQueueEnqueueAndWaitEndsWhenQueueStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queueCtx, stop := context.WithCancel(context.Background())
		queue := newTestWriterQueue(1)
		queue.Start(queueCtx)

		results := make(chan error, 4)
		for range 4 {
			// One runs, one sits in the queue and two wait for room in it.
			go func() {
				results <- queue.EnqueueAndWait(context.Background(), "stuck", func(c context.Context) error {
					<-c.Done()

					return c.Err()
				})
			}()
		}
		synctest.Wait()
		stop()
		for range 4 {
			if err := <-results; err == nil {
				t.Fatalf("expected an error")
			}
		}

		if err := queue.EnqueueAndWait(context.Background(), "late", func(context.Context) error { return nil }); !errors.Is(err, ErrWriterStopped) {
			t.Fatalf("got %v", err)
		}
	})
}
