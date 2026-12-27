package app

import (
	"strings"
	"time"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	// The firmware sends at most 400 bytes.
	firmwareNoticeMaxRunes = 400
	// Firmware before 2.8 doesn't say what a notification is about, so these are
	// recognised by their texts. The duty cycle one is repeated with another
	// number of minutes.
	dutyCycleTextPrefix  = "Duty cycle limit exceeded"
	lowEntropyTextPrefix = "Compromised keys were detected"
	// The name of the other node comes before this.
	duplicateKeyText = "has advertised your public key"
)

type firmwareNoticeKind int

const (
	firmwareNoticeOther firmwareNoticeKind = iota
	firmwareNoticeDutyCycle
	firmwareNoticeKeyProblem
)

// firmwareNoticeKey tells notifications apart: repeats have the same key.
type firmwareNoticeKey struct {
	dutyCycle bool
	// level is only used for notifications without a type.
	level generated.LogRecord_Level
	kind  generated.ClientNotification_NotificationType
	text  string
}

// classifiedNotice is a notification which is worth showing to the user.
type classifiedNotice struct {
	kind firmwareNoticeKind
	key  firmwareNoticeKey
	text string
}

// classifyFirmwareNotice reports false for notifications which are only fit
// for the log. The text of the result is safe to show as plain text.
func classifyFirmwareNotice(n busmsg.ClientNotification) (classifiedNotice, bool) {
	text := cleanNodeText(n.Message, firmwareNoticeMaxRunes)
	notice := classifiedNotice{text: text, key: firmwareNoticeKey{kind: n.Type, text: text}}

	switch {
	case n.KeyProblem,
		n.Type == generated.ClientNotification_DUPLICATED_PUBLIC_KEY,
		n.Type == generated.ClientNotification_LOW_ENTROPY_KEY_REGENERATED,
		n.Type == generated.ClientNotification_LOW_ENTROPY_KEY_RESTORE_REJECTED,
		n.Type == generated.ClientNotification_UNSET &&
			(strings.HasPrefix(text, lowEntropyTextPrefix) || strings.Contains(text, duplicateKeyText)):
		notice.kind = firmwareNoticeKeyProblem
	case n.Type == generated.ClientNotification_DUTY_CYCLE_LIMIT_EXCEEDED,
		n.Type == generated.ClientNotification_UNSET && strings.HasPrefix(text, dutyCycleTextPrefix):
		notice.kind = firmwareNoticeDutyCycle
		notice.key = firmwareNoticeKey{dutyCycle: true}
	}

	switch n.Type {
	case generated.ClientNotification_POSITION_SENT_SLEEPING,
		generated.ClientNotification_TELEMETRY_SENT_SLEEPING:
		return classifiedNotice{}, false
	case generated.ClientNotification_UNSET:
		if notice.kind == firmwareNoticeOther && n.Level < generated.LogRecord_WARNING {
			return classifiedNotice{}, false
		}
		if !notice.key.dutyCycle {
			notice.key.level = n.Level
		}
	}

	return notice, text != ""
}

// firmwareNoticeTime is the node's time of a notification, unless the node has
// no clock or one which can't be right.
func firmwareNoticeTime(nodeTime uint32, arrived time.Time) time.Time {
	at := time.Unix(int64(nodeTime), 0)
	if nodeTime == 0 || at.After(arrived.Add(5*time.Minute)) || at.Before(arrived.Add(-24*time.Hour)) {
		return arrived
	}

	return at
}
