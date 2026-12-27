package winble

import "context"

// timeoutError explains an exceeded time limit in words for the user. Its causes,
// which may include context.DeadlineExceeded, are matched but not shown.
type timeoutError struct {
	text   string
	causes []error
}

func (e *timeoutError) Error() string {
	return e.text
}

func (e *timeoutError) Unwrap() []error {
	return e.causes
}

var errNoAnswer = &timeoutError{text: "no answer in time", causes: []error{context.DeadlineExceeded}}

// contextError is ctx.Err with a readable text for a deadline.
func contextError(ctx context.Context) error {
	if err := ctx.Err(); err != context.DeadlineExceeded { //nolint:errorlint // ctx.Err returns it unwrapped.
		return err
	}

	return errNoAnswer
}
