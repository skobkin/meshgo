package domain

import (
	"errors"
	"fmt"
	"math"
	"time"
	"unicode/utf8"
)

// The firmware's buffers hold this many bytes of text.
const (
	MaxWaypointNameBytes        = 29
	MaxWaypointDescriptionBytes = 99
)

// The errors of a draft or of a change, which the user reads.
var (
	ErrWaypointNameTooLong        = fmt.Errorf("name is longer than %d bytes", MaxWaypointNameBytes)
	ErrWaypointDescriptionTooLong = fmt.Errorf("description is longer than %d bytes", MaxWaypointDescriptionBytes)
	ErrWaypointText               = errors.New("text is not valid UTF-8")
	ErrWaypointCoordinates        = errors.New("coordinates are outside the map")
	ErrWaypointExpiry             = errors.New("expiry time has to be in the future")
	ErrWaypointIcon               = errors.New("icon is not a character")
	ErrWaypointLocked             = errors.New("only the node which the waypoint is locked to can change it")
	ErrWaypointNotFound           = errors.New("the waypoint does not exist anymore")
)

// WaypointDraft is what the user has filled in to create or edit a waypoint.
type WaypointDraft struct {
	// ID is 0 for a new waypoint.
	ID uint32
	// ChatKey is the chat of the channel to send to, and ChatRevision the
	// ChatStore revision at which it was chosen. Empty means the primary channel
	// for a new waypoint, and the channel of the waypoint for an edit.
	ChatKey      string
	ChatRevision uint64
	// LocalNodeID is the connected node which the user meant. Empty means any.
	LocalNodeID string
	Latitude    float64
	Longitude   float64
	Name        string
	Description string
	Icon        uint32
	// Expire is zero for a waypoint which stays.
	Expire time.Time
	// Locked keeps everyone but the own node from changing it.
	Locked bool
}

// Validate tells why the draft can't be sent at now.
func (d WaypointDraft) Validate(now time.Time) error {
	if !ValidWaypointCoordinates(d.Latitude, d.Longitude) {
		return ErrWaypointCoordinates
	}
	if err := ValidateWaypointName(d.Name); err != nil {
		return err
	}
	if err := ValidateWaypointDescription(d.Description); err != nil {
		return err
	}
	if d.Icon != 0 && (d.Icon > utf8.MaxRune || !utf8.ValidRune(rune(d.Icon))) { // #nosec G115 -- checked first.
		return ErrWaypointIcon
	}

	return ValidateWaypointExpiry(d.Expire, now)
}

func ValidateWaypointName(name string) error {
	return validateWaypointText(name, MaxWaypointNameBytes, ErrWaypointNameTooLong)
}

func ValidateWaypointDescription(description string) error {
	return validateWaypointText(description, MaxWaypointDescriptionBytes, ErrWaypointDescriptionTooLong)
}

func validateWaypointText(text string, limit int, tooLong error) error {
	if !utf8.ValidString(text) {
		return ErrWaypointText
	}
	if len(text) > limit {
		return tooLong
	}

	return nil
}

// ValidateWaypointExpiry accepts the zero time, which is "never".
func ValidateWaypointExpiry(expire, now time.Time) error {
	if expire.IsZero() {
		return nil
	}
	// The largest value means "never" to the Android app.
	if expire.Unix() <= now.Unix() || expire.Unix() >= math.MaxInt32 {
		return ErrWaypointExpiry
	}

	return nil
}
