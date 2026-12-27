package winble

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCompletionWait(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	t.Run("ended", func(t *testing.T) {
		done := newCompletion()
		done.notify()
		ended, err := done.wait(canceled, func() { t.Fatal("canceled an ended operation") }, time.Minute)
		if !ended || err != nil {
			t.Fatalf("got %v %v", ended, err)
		}
	})
	t.Run("ends when canceled", func(t *testing.T) {
		done := newCompletion()
		ended, err := done.wait(canceled, done.notify, time.Minute)
		if !ended || !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v %v", ended, err)
		}
	})
	t.Run("late completion", func(t *testing.T) {
		done := newCompletion()
		ended, err := done.wait(canceled, func() {}, time.Millisecond)
		if ended || !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v %v", ended, err)
		}
		// Neither call may block, and the end is still seen afterwards.
		done.notify()
		done.notify()
		<-done.done
	})
}

func TestRetryUnreachable(t *testing.T) {
	calls := 0
	err := retryUnreachable(context.Background(), "test", time.Millisecond, func() error {
		calls++
		if calls < 3 {
			return ErrUnreachable
		}

		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("got %v after %d calls", err, calls)
	}

	err = retryUnreachable(context.Background(), "denied", time.Millisecond, func() error { return ErrAccessDenied })
	if !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = retryUnreachable(ctx, "test", time.Hour, func() error { return ErrUnreachable })
	if errors.Is(err, ErrUnreachable) || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: got %v", err)
	}
}

func TestRetryUnreachableDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-ctx.Done()

	for _, test := range []struct {
		name     string
		interval time.Duration
		results  []error
		lost     bool
	}{
		{name: "during the pause", interval: time.Hour, results: []error{ErrUnreachable}, lost: true},
		{name: "during a retry", results: []error{ErrUnreachable, context.DeadlineExceeded}, lost: true},
		{name: "during the first attempt", results: []error{context.DeadlineExceeded}},
	} {
		// The expired deadline must not win over a pause of no length.
		live := ctx
		if test.interval == 0 {
			live = context.Background()
		}
		err := retryUnreachable(live, "test", test.interval, func() error {
			result := test.results[0]
			test.results = test.results[1:]

			return result
		})
		if errors.Is(err, ErrUnreachable) != test.lost || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: got %v", test.name, err)
		}
	}
}
