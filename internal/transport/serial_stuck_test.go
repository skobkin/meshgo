package transport

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.bug.st/serial"
)

// stuckPort takes no data: Write blocks until release is closed, also after
// Close and after its output was discarded, as a write which nothing can stop.
type stuckPort struct {
	serial.Port
	release chan struct{}
	writes  atomic.Int32
}

func (p *stuckPort) ResetOutputBuffer() error { return nil }

func (p *stuckPort) Write(buf []byte) (int, error) {
	p.writes.Add(1)
	<-p.release

	return len(buf), nil
}

func (p *stuckPort) Close() error { return nil }

func TestSerialWriteDoesNotHangOnAStuckPort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := &stuckPort{release: make(chan struct{})}
		tr := &SerialTransport{port: port}
		write := func(timeout time.Duration) <-chan error {
			done := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(t.Context(), timeout)
				defer cancel()
				done <- tr.WriteFrame(ctx, []byte("demo"))
			}()

			return done
		}

		if err := <-write(time.Second); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stuck write: %v", err)
		}
		// Nothing may get mixed with the frame which is still going out.
		if err := <-write(time.Second); !errors.Is(err, context.DeadlineExceeded) || port.writes.Load() != 1 {
			t.Fatalf("write behind a stuck one: %v, %d writes to the port", err, port.writes.Load())
		}
		var returned time.Time
		waiting := make(chan error, 1)
		go func() {
			err := tr.WriteFrame(context.Background(), []byte("demo"))
			returned = time.Now()
			waiting <- err
		}()
		synctest.Wait()
		started := time.Now()
		if err := tr.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if err := <-waiting; !errors.Is(err, errSerialClosed) || !returned.Equal(started) {
			t.Fatalf("write which waited: %v", err)
		}
		// The write can't be stopped, so Close gives up on it.
		if took := time.Since(started); took != serialStopRetry+serialStopLimit {
			t.Fatalf("close took %v", took)
		}

		// Another port of the same transport is not held up.
		next := &stuckPort{release: make(chan struct{})}
		close(next.release)
		tr.mu.Lock()
		tr.port, tr.writes = next, nil
		tr.mu.Unlock()
		if err := <-write(time.Second); err != nil || next.writes.Load() != 1 {
			t.Fatalf("write to the next port: %v", err)
		}
		close(port.release)
	})
}

// purgedPort takes no data until its output is discarded, from the purges'th
// time on, as when the first purge comes before the write was issued.
type purgedPort struct {
	serial.Port
	purges  int
	aborted chan struct{}

	mu    sync.Mutex
	calls []string
	wrote int
}

func newPurgedPort(purges int) *purgedPort {
	return &purgedPort{purges: purges, aborted: make(chan struct{})}
}

func (p *purgedPort) log(call string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, call)
}

func (p *purgedPort) Write([]byte) (int, error) {
	<-p.aborted
	p.log("write ended")

	return p.wrote, errors.New("aborted")
}

func (p *purgedPort) ResetOutputBuffer() error {
	p.log("purge")
	if p.purges--; p.purges == 0 {
		close(p.aborted)
	}

	return nil
}

func (p *purgedPort) Close() error {
	p.log("close")

	return nil
}

// The write is stuck with nothing of its frame taken, which is discarded too.
func TestSerialCloseEndsARunningWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := newPurgedPort(3)
		tr := &SerialTransport{port: port}
		done := make(chan error, 1)
		go func() { done <- tr.WriteFrame(context.Background(), []byte("demo")) }()
		synctest.Wait()
		started := time.Now()
		if err := tr.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if took := time.Since(started); took != 3*serialStopRetry {
			t.Fatalf("close took %v", took)
		}
		if err := <-done; !errors.Is(err, errSerialClosed) {
			t.Fatalf("running write: %v", err)
		}
		// The writer has ended before the rest is discarded and the port closed.
		want := []string{"purge", "purge", "purge", "write ended", "purge", "close"}
		if !slices.Equal(port.calls, want) {
			t.Fatalf("calls: %q, want %q", port.calls, want)
		}
	})
}

type wholePort struct{ *purgedPort }

func (p wholePort) Write(buf []byte) (int, error) { return len(buf), nil }

func TestSerialCloseKeepsTheOutputOfWholeFrames(t *testing.T) {
	port := wholePort{newPurgedPort(1)}
	tr := &SerialTransport{port: port}
	if err := tr.WriteFrame(t.Context(), []byte("demo")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if want := []string{"close"}; !slices.Equal(port.calls, want) {
		t.Fatalf("calls: %q, want %q", port.calls, want)
	}
}

// A frame which was left partly written is discarded too.
func TestSerialCloseDiscardsAFrameCutOffEarlier(t *testing.T) {
	port := newPurgedPort(0)
	port.wrote = 2
	close(port.aborted)
	tr := &SerialTransport{port: port}
	if err := tr.WriteFrame(t.Context(), []byte("demo")); err == nil {
		t.Fatal("write did not fail")
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if want := []string{"write ended", "purge", "close"}; !slices.Equal(port.calls, want) {
		t.Fatalf("calls: %q, want %q", port.calls, want)
	}
}

// latePort takes its first frame only once release is closed, and the later
// ones at once.
type latePort struct {
	serial.Port
	release chan struct{}
	writes  atomic.Int32
	purges  atomic.Int32
}

func (p *latePort) Write(buf []byte) (int, error) {
	if p.writes.Add(1) == 1 {
		<-p.release
	}

	return len(buf), nil
}

func (p *latePort) ResetOutputBuffer() error {
	p.purges.Add(1)

	return nil
}

func (p *latePort) Close() error { return nil }

// A frame reported as failed may not go out after Close, also when its writer
// finished meanwhile. A later frame reported as sent must get out.
func TestSerialCloseDiscardsAnAbandonedFrame(t *testing.T) {
	for _, tc := range []struct {
		name   string
		later  bool
		purges int32
	}{
		{name: "finished later", purges: 1},
		{name: "followed by a sent frame", later: true, purges: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				port := &latePort{release: make(chan struct{})}
				tr := &SerialTransport{port: port}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if err := tr.WriteFrame(ctx, []byte("demo")); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("stuck write: %v", err)
				}
				close(port.release)
				synctest.Wait()
				if tc.later {
					if err := tr.WriteFrame(t.Context(), []byte("next")); err != nil {
						t.Fatalf("later write: %v", err)
					}
				}
				if err := tr.Close(); err != nil {
					t.Fatalf("close: %v", err)
				}
				if got := port.purges.Load(); got != tc.purges {
					t.Fatalf("output discarded %d times, want %d", got, tc.purges)
				}
			})
		})
	}
}

// gatedContext holds up one call of Done or Err until release is closed, to
// place a caller or a writer exactly.
type gatedContext struct {
	context.Context
	done, err atomic.Int32 // calls left until the held one
	release   chan struct{}
}

func newGatedContext(ctx context.Context) *gatedContext {
	return &gatedContext{Context: ctx, release: make(chan struct{})}
}

func (c *gatedContext) Done() <-chan struct{} {
	if c.done.Add(-1) == 0 {
		<-c.release
	}

	return c.Context.Done()
}

func (c *gatedContext) Err() error {
	if c.err.Add(-1) == 0 {
		<-c.release
	}

	return c.Context.Err()
}

// discardedAfterWrite reports whether the output was discarded after the last
// write ended.
func (p *purgedPort) discardedAfterWrite() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.calls) - 1; i >= 0; i-- {
		switch p.calls[i] {
		case "purge":
			return true
		case "write ended":
			return false
		}
	}

	return false
}

// finishingPort takes a whole frame once aborted is closed, which no purge does.
type finishingPort struct{ *purgedPort }

func (p finishingPort) Write(buf []byte) (int, error) {
	<-p.aborted
	p.log("write ended")

	return len(buf), nil
}

// The frame goes out while Close runs, before its caller has noticed anything.
func TestSerialCloseDiscardsAFrameFinishingDuringClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := finishingPort{newPurgedPort(0)}
		tr := &SerialTransport{port: port}
		ctx := newGatedContext(t.Context())
		// The second call of Done is where the caller waits for the writer.
		ctx.done.Store(2)
		done := make(chan error, 1)
		go func() { done <- tr.WriteFrame(ctx, []byte("demo")) }()
		synctest.Wait()
		go func() {
			time.Sleep(time.Millisecond)
			close(port.aborted)
		}()
		if err := tr.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		close(ctx.release)
		if err := <-done; !errors.Is(err, errSerialClosed) {
			t.Fatalf("write: %v", err)
		}
		if !port.discardedAfterWrite() {
			t.Fatalf("output was kept: %q", port.calls)
		}
	})
}

// The frame goes out just as its caller's context ends. What the caller is told
// and what Close does with the output must agree.
func TestSerialWriteFinishingAsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := finishingPort{newPurgedPort(0)}
		tr := &SerialTransport{port: port}
		canceled, cancel := context.WithCancel(t.Context())
		ctx := newGatedContext(canceled)
		done := make(chan error, 1)
		go func() { done <- tr.WriteFrame(ctx, []byte("demo")) }()
		synctest.Wait()
		// The writer has asked already, so the next call is the caller's.
		ctx.err.Store(1)
		cancel()
		synctest.Wait()
		close(port.aborted)
		synctest.Wait()
		if err := tr.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		close(ctx.release)
		if err := <-done; err != nil && !port.discardedAfterWrite() {
			t.Fatalf("reported as failed (%v), yet the output was kept: %q", err, port.calls)
		}
	})
}

// A frame reported as sent is not lost for a later one which the port never saw.
func TestSerialCloseKeepsTheOutputBeforeAFrameNeverWritten(t *testing.T) {
	for _, tc := range []struct {
		name     string
		canceled bool
		want     error
	}{
		{name: "live context", want: errSerialClosed},
		// As the app disconnects: the cancellation also closes the transport.
		{name: "canceled context", canceled: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				port := wholePort{newPurgedPort(0)}
				tr := &SerialTransport{port: port}
				if err := tr.WriteFrame(t.Context(), []byte("sent")); err != nil {
					t.Fatalf("write: %v", err)
				}
				canceled, cancel := context.WithCancel(t.Context())
				defer cancel()
				ctx := newGatedContext(canceled)
				// Holds the writer before it gets to the port.
				ctx.err.Store(1)
				done := make(chan error, 1)
				go func() { done <- tr.WriteFrame(ctx, []byte("late")) }()
				synctest.Wait()
				if tc.canceled {
					cancel()
					synctest.Wait()
				}
				go func() {
					time.Sleep(time.Millisecond)
					close(ctx.release)
				}()
				if err := tr.Close(); err != nil {
					t.Fatalf("close: %v", err)
				}
				if err := <-done; !errors.Is(err, tc.want) {
					t.Fatalf("late write: %v", err)
				}
				if want := []string{"close"}; !slices.Equal(port.calls, want) {
					t.Fatalf("calls: %q, want %q", port.calls, want)
				}
			})
		})
	}
}

// racingPort takes every frame after a few yields, and notes which frames it
// still held when its output was last discarded.
type racingPort struct {
	serial.Port
	yields int

	mu        sync.Mutex
	called    []byte // frames for which Write was called
	taken     []byte
	discarded int // how many of taken
}

func (p *racingPort) Write(buf []byte) (int, error) {
	p.mu.Lock()
	p.called = append(p.called, buf[len(buf)-1])
	p.mu.Unlock()
	for range p.yields {
		runtime.Gosched()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.taken = append(p.taken, buf[len(buf)-1])

	return len(buf), nil
}

func (p *racingPort) ResetOutputBuffer() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.discarded = len(p.taken)

	return nil
}

func (p *racingPort) Close() error { return nil }

// Whatever the timing, which the scheduler varies: a frame which was reported as failed, with none sent after
// it, is not kept in the output. And a frame reported as sent is only discarded
// if the port's Write was called for a later one.
func TestSerialCloseRacingWrites(t *testing.T) {
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	defer slog.SetDefault(logger)

	for round := range 6000 {
		port := &racingPort{yields: round % 4}
		tr := &SerialTransport{port: port}
		ctx, cancel := context.WithCancel(t.Context())
		var results [2]error
		written := make(chan struct{})
		closed := make(chan error, 1)
		closeTransport := func() { closed <- tr.Close() }
		mode := round / 32 % 3
		if mode == 2 {
			// Cancellation and Close arrive together, as in the app.
			context.AfterFunc(ctx, closeTransport)
		}
		go func() {
			defer close(written)
			results[0] = tr.WriteFrame(t.Context(), []byte{0})
			results[1] = tr.WriteFrame(ctx, []byte{1})
		}()
		for range round / 4 % 8 {
			runtime.Gosched()
		}
		if mode != 0 {
			cancel()
		}
		if mode != 2 {
			closeTransport()
		}
		if err := <-closed; err != nil {
			t.Fatalf("close: %v", err)
		}
		cancel()
		<-written

		for i, frame := range port.taken {
			calledLater := slices.ContainsFunc(port.called, func(c byte) bool { return c > frame })
			if results[frame] == nil && i < port.discarded && !calledLater {
				t.Fatalf("round %d: frame %d was sent but discarded", round, frame)
			}
		}
		for i, frame := range port.taken {
			sentLater := slices.Contains(results[frame:], nil)
			if results[frame] != nil && !sentLater && i >= port.discarded {
				t.Fatalf("round %d: frame %d failed (%v) but was kept", round, frame, results[frame])
			}
		}
	}
}

// slowPort takes two bytes at a time, each time once step allows it.
type slowPort struct {
	serial.Port
	step  chan struct{}
	calls atomic.Int32
}

func (p *slowPort) Write([]byte) (int, error) {
	p.calls.Add(1)
	<-p.step

	return 2, nil
}

// ResetOutputBuffer ends a waiting write.
func (p *slowPort) ResetOutputBuffer() error {
	select {
	case p.step <- struct{}{}:
	default:
	}

	return nil
}

func (p *slowPort) Close() error { return nil }

// The descriptor may be reused after Close, so the rest of a frame must not be
// written to it.
func TestSerialCloseStopsAPartlyWrittenFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := &slowPort{step: make(chan struct{})}
		tr := &SerialTransport{port: port}
		done := make(chan error, 1)
		go func() { done <- tr.WriteFrame(context.Background(), []byte("demo")) }()
		synctest.Wait()
		if err := tr.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if err := <-done; !errors.Is(err, errSerialClosed) {
			t.Fatalf("running write: %v", err)
		}
		synctest.Wait()
		if got := port.calls.Load(); got != 1 {
			t.Fatalf("%d writes to a closed port", got)
		}
	})
}
