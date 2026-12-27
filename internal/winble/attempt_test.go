package winble

import (
	"context"
	"errors"
	"testing"
	"time"
)

type answer struct {
	pin string
	ok  bool
}

func request(attempt *pairingAttempt) <-chan answer {
	answers := make(chan answer, 2)
	attempt.requestPIN(func(pin string, ok bool) { answers <- answer{pin, ok} })

	return answers
}

func receive(t *testing.T, answers <-chan answer) answer {
	t.Helper()
	select {
	case got := <-answers:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")

		return answer{}
	}
}

func TestPairingAttemptPIN(t *testing.T) {
	attempt := newPairingAttempt(context.Background(), func(context.Context) (uint32, error) {
		return 42, nil
	}, time.Minute)
	defer attempt.end()

	if got := receive(t, request(attempt)); got != (answer{"000042", true}) {
		t.Fatalf("got %+v", got)
	}
	if requested, given, err := attempt.outcome(); !requested || !given || err != nil {
		t.Fatalf("outcome %v %v %v", requested, given, err)
	}
}

func TestPairingAttemptDeclined(t *testing.T) {
	declined := errors.New("declined")
	attempt := newPairingAttempt(context.Background(), func(context.Context) (uint32, error) {
		return 0, declined
	}, time.Minute)
	defer attempt.end()

	if got := receive(t, request(attempt)); got.ok {
		t.Fatalf("got %+v", got)
	}
	if _, given, err := attempt.outcome(); given || !errors.Is(err, declined) {
		t.Fatalf("outcome %v %v", given, err)
	}
}

// stuck is a question which ignores its context.
func stuck(release <-chan struct{}) PasskeyFunc {
	return func(context.Context) (uint32, error) {
		<-release

		return 1, nil
	}
}

func TestPairingAttemptLimit(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	attempt := newPairingAttempt(context.Background(), stuck(release), time.Millisecond)
	defer attempt.end()

	if got := receive(t, request(attempt)); got.ok {
		t.Fatalf("got %+v", got)
	}
	if _, _, err := attempt.outcome(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestPairingAttemptEndDeclines(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	attempt := newPairingAttempt(ctx, stuck(release), time.Minute)
	defer attempt.end()

	pending := request(attempt)
	cancel()
	if got := receive(t, pending); got.ok {
		t.Fatalf("pending: got %+v", got)
	}

	// A later request is answered before requestPIN returns.
	select {
	case got := <-request(attempt):
		if got.ok {
			t.Fatalf("late: got %+v", got)
		}
	default:
		t.Fatal("late request not declined at once")
	}
}

func TestPairingAttemptRequestAfterEnd(t *testing.T) {
	attempt := newPairingAttempt(context.Background(), func(context.Context) (uint32, error) {
		t.Error("asked after the end")

		return 0, nil
	}, time.Minute)
	attempt.end()

	select {
	case got := <-request(attempt):
		if got.ok {
			t.Fatalf("got %+v", got)
		}
	default:
		t.Fatal("not declined at once")
	}
}

func TestPairingAttemptWithoutQuestion(t *testing.T) {
	attempt := newPairingAttempt(context.Background(), nil, time.Minute)
	defer attempt.end()

	if got := receive(t, request(attempt)); got.ok {
		t.Fatalf("got %+v", got)
	}
	if _, _, err := attempt.outcome(); !errors.Is(err, errNoPasskeyQuestion) {
		t.Fatalf("got %v", err)
	}
}
