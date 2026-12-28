package app

import (
	"errors"

	"github.com/skobkin/meshgo/internal/radio"
)

// refusedRequest words a refusal of the radio service, whose own texts are about
// chat messages.
type refusedRequest struct {
	text string
	err  error
}

func (e refusedRequest) Error() string { return e.text }

func (e refusedRequest) Unwrap() error { return e.err }

// nodeRequestError rewords the refusal of a request for another node than the
// connected one, and returns any other error as it is.
func nodeRequestError(err error) error {
	switch {
	case errors.Is(err, radio.ErrNodeChanged):
		return refusedRequest{text: "The connected node has changed. Check it and try again.", err: err}
	case errors.Is(err, radio.ErrNodeUnknown):
		return refusedRequest{text: "The node is not ready yet. Try again in a moment.", err: err}
	default:
		return err
	}
}
