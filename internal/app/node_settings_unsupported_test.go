package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// withoutStrings makes the node behave like firmware which was built without the
// ringtone and the canned messages: it only acknowledges the requests.
func withoutStrings(node *settingsNode) {
	node.hook = func(sent sentAdmin) bool {
		switch sent.message.GetPayloadVariant().(type) {
		case *generated.AdminMessage_GetRingtoneRequest, *generated.AdminMessage_GetCannedMessageModuleMessagesRequest:
			node.status(sent.id, domain.MessageStatusAcked)

			return true
		}

		return false
	}
}

func sentStrings(node *settingsNode) int {
	count := 0
	for _, sent := range node.written() {
		switch sent.message.GetPayloadVariant().(type) {
		case *generated.AdminMessage_SetRingtoneMessage, *generated.AdminMessage_SetCannedMessageModuleMessages:
			count++
		}
	}

	return count
}

var localSettingsTarget = NodeSettingsTarget{NodeID: "!00000001", IsLocal: true}

func TestExternalNotificationSettingsWithoutRingtone(t *testing.T) {
	service, node := newSettingsNode(t)
	node.storeWrites = true
	node.modules[generated.AdminMessage_EXTNOTIF_CONFIG] = &generated.ModuleConfig{
		PayloadVariant: &generated.ModuleConfig_ExternalNotification{
			ExternalNotification: &generated.ModuleConfig_ExternalNotificationConfig{Enabled: true},
		},
	}
	withoutStrings(node)

	settings, err := service.LoadExternalNotificationSettings(t.Context(), localSettingsTarget)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !settings.Enabled || !settings.RingtoneUnsupported || settings.Ringtone != "" {
		t.Fatalf("settings: %+v", settings)
	}

	if err := service.SaveExternalNotificationSettings(t.Context(), localSettingsTarget, settings); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := sentStrings(node); got != 0 || node.ringtone != "ring" {
		t.Fatalf("ringtone written %d times, now %q", got, node.ringtone)
	}
}

func TestCannedMessageSettingsWithoutMessages(t *testing.T) {
	service, node := newSettingsNode(t)
	node.storeWrites = true
	node.modules[generated.AdminMessage_CANNEDMSG_CONFIG] = &generated.ModuleConfig{
		PayloadVariant: &generated.ModuleConfig_CannedMessage{
			CannedMessage: &generated.ModuleConfig_CannedMessageConfig{SendBell: true},
		},
	}
	withoutStrings(node)

	settings, err := service.LoadCannedMessageSettings(t.Context(), localSettingsTarget)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !settings.SendBell || !settings.MessagesUnsupported || settings.Messages != "" {
		t.Fatalf("settings: %+v", settings)
	}

	if err := service.SaveCannedMessageSettings(t.Context(), localSettingsTarget, settings); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := sentStrings(node); got != 0 || node.canned != "canned" {
		t.Fatalf("messages written %d times, now %q", got, node.canned)
	}
}

func TestOptionalAdminStringKeepsOtherErrors(t *testing.T) {
	if value, err := optionalAdminString("", errAdminUnanswered); value != nil || err != nil {
		t.Fatalf("unanswered: %v, %v", value, err)
	}
	if _, err := optionalAdminString("", context.DeadlineExceeded); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("other error: %v", err)
	}
	if value, err := optionalAdminString("", nil); err != nil || value == nil {
		t.Fatalf("empty value: %v, %v", value, err)
	}
}

func TestLoadRingtoneReplies(t *testing.T) {
	ack := func(node *settingsNode, sent sentAdmin) { node.status(sent.id, domain.MessageStatusAcked) }
	respond := func(node *settingsNode, sent sentAdmin) {
		publishAdminReply(node.bus, node.num, sent.id, &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_GetRingtoneResponse{GetRingtoneResponse: "ring"},
		})
	}
	tests := []struct {
		name   string
		remote bool
		reply  func(*settingsNode, sentAdmin)
		want   error
	}{
		{name: "acknowledged only", reply: ack, want: errAdminUnanswered},
		{name: "response soon after the acknowledgement", reply: func(node *settingsNode, sent sentAdmin) {
			ack(node, sent)
			go func() {
				time.Sleep(50 * time.Millisecond)
				respond(node, sent)
			}()
		}},
		{name: "remote node", remote: true, reply: ack, want: context.DeadlineExceeded},
		{name: "only queued", reply: func(node *settingsNode, sent sentAdmin) {
			node.status(sent.id, domain.MessageStatusSent)
		}, want: context.DeadlineExceeded},
		{name: "silence", reply: func(*settingsNode, sentAdmin) {}, want: context.DeadlineExceeded},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			service, node := newSettingsNode(t)
			node.hook = func(sent sentAdmin) bool {
				test.reply(node, sent)

				return true
			}
			// Longer than the grace period, so that it can run out first.
			ctx, cancel := context.WithTimeout(t.Context(), adminAnswerGrace+500*time.Millisecond)
			defer cancel()

			ringtone, err := service.LoadRingtone(ctx, NodeSettingsTarget{NodeID: "!00000001", IsLocal: !test.remote})

			if !errors.Is(err, test.want) {
				t.Fatalf("error %v, want %v", err, test.want)
			}
			if test.want == nil && ringtone != "ring" {
				t.Fatalf("ringtone %q", ringtone)
			}
		})
	}
}

func TestLoadRingtoneFailsWhenTheConnectionIsLost(t *testing.T) {
	service, node := newSettingsNode(t)
	node.hook = func(sentAdmin) bool {
		node.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})

		return true
	}

	_, err := service.LoadRingtone(t.Context(), localSettingsTarget)

	if err == nil || errors.Is(err, errAdminUnanswered) {
		t.Fatalf("error %v", err)
	}
}
