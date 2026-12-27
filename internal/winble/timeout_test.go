package winble

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// checkReadable fails if the text of the context error reaches the user.
func checkReadable(t *testing.T, err error) {
	t.Helper()
	if strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		t.Errorf("unreadable: %v", err)
	}
}

func TestDeadlineTexts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()

	_, waitErr := newCompletion().wait(ctx, func() {}, time.Millisecond)
	for name, err := range map[string]error{
		"context": contextError(ctx),
		"wait":    waitErr,
		"retry":   retryUnreachable(ctx, "test", time.Hour, func() error { return ErrUnreachable }),
		"retried": retryUnreachable(context.Background(), "test", 0, sequence(ErrUnreachable, waitErr)),
		"lost":    connectedError(ctx, hresultError(hresultAborted)),
		"pairing": pairError(pairingResult{opErr: waitErr, ctxErr: ctx.Err()}),
	} {
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: not a deadline: %v", name, err)
		}
		checkReadable(t, err)
	}

	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := contextError(canceled); err != context.Canceled { //nolint:errorlint // Unchanged.
		t.Errorf("got %v", err)
	}
}

func sequence(results ...error) func() error {
	return func() error {
		result := results[0]
		results = results[1:]

		return result
	}
}
