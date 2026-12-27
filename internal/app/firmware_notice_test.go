package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func warning(text string) busmsg.ClientNotification {
	return busmsg.ClientNotification{Level: generated.LogRecord_WARNING, Message: text}
}

func nodeFrame(num uint32, deviceID string) radio.DecodedFrame {
	return radio.DecodedFrame{MyInfo: &radio.MyInfo{NodeNum: num, DeviceID: []byte(deviceID)}}
}

// newIdentifiedCollector has heard from node 1 already.
func newIdentifiedCollector() *FirmwareNoticeCollector {
	c := NewFirmwareNoticeCollector()
	c.handleFrame(nodeFrame(1, "one"))

	return c
}

func notify(c *FirmwareNoticeCollector, n busmsg.ClientNotification) {
	c.handleFrame(radio.DecodedFrame{ClientNotification: &n})
}

func noticeTexts(c *FirmwareNoticeCollector) []string {
	var out []string
	for _, n := range c.Notices() {
		out = append(out, fmt.Sprintf("%s ×%d", n.Text, n.Count))
	}

	return out
}

func TestFirmwareNoticesFilterAndClean(t *testing.T) {
	typed := func(kind generated.ClientNotification_NotificationType, text string) busmsg.ClientNotification {
		return busmsg.ClientNotification{Level: generated.LogRecord_INFO, Type: kind, Message: text}
	}
	c := newIdentifiedCollector()
	notify(c, busmsg.ClientNotification{Level: generated.LogRecord_INFO, Message: "untyped info"})
	notify(c, busmsg.ClientNotification{Message: "no level"})
	notify(c, typed(generated.ClientNotification_POSITION_SENT_SLEEPING, "position sent"))
	notify(c, typed(generated.ClientNotification_TELEMETRY_SENT_SLEEPING, "telemetry sent"))
	notify(c, warning(" \n\x00 "))
	notify(c, typed(generated.ClientNotification_MQTT_SERVER_UNREACHABLE, " typed\ninfo\x00 "))
	notify(c, busmsg.ClientNotification{Message: "key payload", KeyProblem: true})

	want := []string{"key payload ×1", "typed info ×1"}
	if got := noticeTexts(c); !slices.Equal(got, want) {
		t.Fatalf("notices: %q", got)
	}
}

func TestFirmwareNoticeRepeats(t *testing.T) {
	c := newIdentifiedCollector()
	channel := func(text string) busmsg.ClientNotification {
		return busmsg.ClientNotification{
			Level: generated.LogRecord_WARNING, Type: generated.ClientNotification_CHANNEL_NAME_ISSUES, Message: text,
		}
	}
	duty := func(minutes int, replyID uint32) busmsg.ClientNotification {
		n := warning(fmt.Sprintf("Duty cycle limit exceeded. You can send again in %d mins", minutes))
		n.ReplyID = replyID

		return n
	}
	typedDuty := duty(3, 0)
	typedDuty.Type, typedDuty.Message = generated.ClientNotification_DUTY_CYCLE_LIMIT_EXCEEDED, "typed wait"

	notify(c, channel("a"))
	notify(c, channel("b"))
	notify(c, channel("a"))
	notify(c, warning("plain"))
	notify(c, busmsg.ClientNotification{Level: generated.LogRecord_ERROR, Message: "plain"})
	notify(c, duty(5, 1))
	notify(c, duty(4, 2))
	notify(c, typedDuty)

	want := []string{"typed wait ×3", "plain ×1", "plain ×1", "a ×2", "b ×1"}
	if got := noticeTexts(c); !slices.Equal(got, want) {
		t.Fatalf("notices: %q", got)
	}
}

func TestFirmwareNoticesKeepTheLatestTwenty(t *testing.T) {
	c := newIdentifiedCollector()
	for i := range firmwareNoticesMax {
		notify(c, warning(fmt.Sprint(i)))
	}
	// A repeat makes the oldest the newest.
	notify(c, warning("0"))
	notify(c, warning("more"))

	got := c.Notices()
	if len(got) != firmwareNoticesMax || got[0].Text != "more" || got[1].Text != "0" || got[len(got)-1].Text != "2" {
		t.Fatalf("notices: %q", noticeTexts(c))
	}
}

func TestFirmwareNoticeTime(t *testing.T) {
	const seconds = 1_800_000_000
	now := time.Unix(seconds, 0)
	for name, c := range map[string]struct {
		node uint32
		want time.Time
	}{
		"no clock":  {0, now},
		"plausible": {seconds - 60, now.Add(-time.Minute)},
		"future":    {seconds + 3600, now},
		"past":      {1000, now},
	} {
		if got := firmwareNoticeTime(c.node, now); !got.Equal(c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestFirmwareNoticesReadAndClearOnlyWhatWasSeen(t *testing.T) {
	c := newIdentifiedCollector()
	notify(c, warning("first"))
	notify(c, warning("second"))
	seen := c.Notices()[0].Seq
	notify(c, warning("third"))
	notify(c, warning("first"))

	c.MarkRead(seen)
	for _, n := range c.Notices() {
		if unread := n.Text != "second"; n.Unread != unread {
			t.Fatalf("%q unread %v", n.Text, n.Unread)
		}
	}
	c.Clear(seen)
	// "first" was shown, although it has repeated since.
	want := []string{"third ×1"}
	if got := noticeTexts(c); !slices.Equal(got, want) || !c.Notices()[0].Unread {
		t.Fatalf("notices: %q", got)
	}
}

func TestFirmwareNoticesStayReadOverDutyCycleRepeats(t *testing.T) {
	c := newIdentifiedCollector()
	now := time.Unix(1_800_000_000, 0)
	c.now = func() time.Time { return now }
	duty := func(minutes int) {
		notify(c, warning(fmt.Sprintf("Duty cycle limit exceeded. You can send again in %d mins", minutes)))
	}
	newest := func(step string, count int, unread bool) {
		t.Helper()
		n := c.Notices()[0]
		if n.Count != count || n.Unread != unread || !n.Time.Equal(now) {
			t.Fatalf("%s: %+v", step, n)
		}
	}

	duty(9)
	newest("first", 1, true)
	c.MarkRead(c.Notices()[0].Seq)
	now = now.Add(dutyCycleReadFor - time.Second)
	duty(8)
	newest("within the hour", 2, false)
	if got := c.Notices()[0].Text; got != "Duty cycle limit exceeded. You can send again in 8 mins" {
		t.Fatalf("text: %q", got)
	}
	now = now.Add(time.Second)
	duty(7)
	newest("after the hour", 3, true)
	duty(6)
	newest("still unread", 4, true)

	// What has repeated since it was shown is read with it.
	seen := c.Notices()[0].Seq
	duty(6)
	c.MarkRead(seen)
	newest("repeated before it was marked", 5, false)

	// A cleared one comes back read, so that the bell doesn't light up at once.
	c.Clear(c.Notices()[0].Seq)
	now = now.Add(time.Minute)
	duty(5)
	newest("after clear", 1, false)
	now = now.Add(dutyCycleReadFor)
	duty(4)
	newest("an hour after clear", 2, true)

	// Other notices become unread again at once.
	notify(c, warning("other"))
	c.MarkRead(c.Notices()[0].Seq)
	notify(c, warning("other"))
	newest("other repeated", 2, true)

	// Another node's warning has not been read.
	c.MarkRead(c.Notices()[0].Seq)
	c.handleFrame(nodeFrame(2, "two"))
	duty(3)
	newest("other node", 1, true)
}

func TestFirmwareNoticesDropKeyProblemsLast(t *testing.T) {
	c := newIdentifiedCollector()
	key := func(i int) busmsg.ClientNotification {
		return busmsg.ClientNotification{
			Level: generated.LogRecord_WARNING, Type: generated.ClientNotification_DUPLICATED_PUBLIC_KEY,
			Message: fmt.Sprintf("key %d", i),
		}
	}
	notify(c, key(0))
	for i := range firmwareNoticesMax {
		notify(c, warning(fmt.Sprint(i)))
	}
	got := c.Notices()
	if len(got) != firmwareNoticesMax || got[len(got)-1].Text != "key 0" || got[len(got)-2].Text != "1" {
		t.Fatalf("notices: %q", noticeTexts(c))
	}
	// With nothing else left, the oldest key problem goes.
	for i := 1; i <= firmwareNoticesMax; i++ {
		notify(c, key(i))
	}
	got = c.Notices()
	if len(got) != firmwareNoticesMax || got[len(got)-1].Text != "key 1" {
		t.Fatalf("notices: %q", noticeTexts(c))
	}
}

func TestFirmwareNoticesFollowTheNode(t *testing.T) {
	c := newIdentifiedCollector()
	lose := func() {
		c.handleConn(busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	}
	notify(c, warning("old"))

	// A reconnect to the same node, with a notification during the download.
	lose()
	notify(c, warning("early"))
	if got := noticeTexts(c); !slices.Equal(got, []string{"old ×1"}) {
		t.Fatalf("before the node is known: %q", got)
	}
	c.handleFrame(nodeFrame(1, "one"))
	if got := noticeTexts(c); !slices.Equal(got, []string{"early ×1", "old ×1"}) {
		t.Fatalf("same node: %q", got)
	}

	// A new number of the same device.
	c.handleFrame(nodeFrame(5, "one"))
	if len(c.Notices()) != 2 {
		t.Fatalf("renumbered: %q", noticeTexts(c))
	}

	// Another node.
	lose()
	notify(c, warning("other's"))
	c.handleFrame(nodeFrame(2, "two"))
	if got := noticeTexts(c); !slices.Equal(got, []string{"other's ×1"}) {
		t.Fatalf("other node: %q", got)
	}

	// What waits when a connection is lost belongs to nobody.
	lose()
	notify(c, warning("nobody's"))
	lose()
	c.handleFrame(nodeFrame(2, "two"))
	if got := noticeTexts(c); !slices.Equal(got, []string{"other's ×1"}) {
		t.Fatalf("lost: %q", got)
	}
}

// Without a device_id a new number is only recognised on a live connection.
func TestFirmwareNoticesFollowARenumberedNodeWithoutDeviceID(t *testing.T) {
	c := NewFirmwareNoticeCollector()
	c.handleFrame(nodeFrame(1, ""))
	notify(c, warning("kept"))
	frame := nodeFrame(2, "")
	frame.LocalNode = &busmsg.LocalNodeInfo{NodeNum: 2, PreviousNum: 1}
	c.handleFrame(frame)
	if len(c.Notices()) != 1 {
		t.Fatalf("notices: %q", noticeTexts(c))
	}
	c.handleFrame(nodeFrame(3, ""))
	if len(c.Notices()) != 0 {
		t.Fatalf("notices: %q", noticeTexts(c))
	}
}

func TestFirmwareNoticeCollectorFollowsTheBus(t *testing.T) {
	messageBus := newTestMessageBus(t)
	changes := messageBus.Subscribe(bus.TopicFirmwareNotices)
	c := NewFirmwareNoticeCollector()
	c.Start(t.Context(), messageBus)

	n := warning("hello")
	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnecting})
	messageBus.Publish(bus.TopicRadioFrom, nodeFrame(1, "one"))
	messageBus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{ClientNotification: &n})

	select {
	case <-changes:
	case <-time.After(2 * time.Second):
		t.Fatal("no change announced")
	}
	if got := noticeTexts(c); !slices.Equal(got, []string{"hello ×1"}) {
		t.Fatalf("notices: %q", got)
	}
}

// A notification still queued when the drop arrives must not end up with the
// node of the next connection.
func TestFirmwareNoticeCollectorKeepsTheOrderOfTheBus(t *testing.T) {
	messageBus := newTestMessageBus(t)
	c := NewFirmwareNoticeCollector()
	c.Start(t.Context(), messageBus)

	for i := range 200 {
		first, second := nodeFrame(1, "one"), nodeFrame(2, "two")
		old, next := warning(fmt.Sprintf("old %d", i)), warning(fmt.Sprintf("new %d", i))
		messageBus.Publish(bus.TopicRadioFrom, first)
		messageBus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{ClientNotification: &old})
		messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
		messageBus.Publish(bus.TopicRadioFrom, second)
		messageBus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{ClientNotification: &next})

		want := []string{next.Message + " ×1"}
		deadline := time.Now().Add(2 * time.Second)
		for got := noticeTexts(c); !slices.Equal(got, want); got = noticeTexts(c) {
			if slices.Contains(got, old.Message+" ×1") && slices.Contains(got, next.Message+" ×1") ||
				time.Now().After(deadline) {
				t.Fatalf("run %d: %q", i, got)
			}
			time.Sleep(time.Millisecond)
		}
	}
}

func newAlertTestService(t *testing.T, cfg *config.AppConfig, foreground *bool) (*NotificationService, *bus.PubSubBus, *collectingNotificationSender) {
	t.Helper()
	messageBus := newTestMessageBus(t)
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus, domain.NewChatStore(), domain.NewNodeStore(),
		func() config.AppConfig { return *cfg },
		func() bool { return *foreground },
		sender, nil,
	)

	return service, messageBus, sender
}

func TestNotificationServiceNodeWarnings(t *testing.T) {
	cfg := config.Default()
	foreground := false
	service, _, sender := newAlertTestService(t, &cfg, &foreground)
	now := time.Unix(1_800_000_000, 0)
	service.now = func() time.Time { return now }
	collector := newIdentifiedCollector()
	collector.ReleaseAlerts()

	duty := func(minutes int) busmsg.ClientNotification {
		return warning(fmt.Sprintf("Duty cycle limit exceeded. You can send again in %d mins", minutes))
	}
	key := busmsg.ClientNotification{
		Level: generated.LogRecord_WARNING, Type: generated.ClientNotification_DUPLICATED_PUBLIC_KEY, Message: "duplicate",
	}
	// handle passes n through the collector, which raises the alerts.
	handle := func(n busmsg.ClientNotification, want int) {
		t.Helper()
		notify(collector, n)
		for _, alert := range collector.takeAlerts() {
			service.handleFirmwareAlert(alert)
		}
		if got := len(sender.snapshot()); got != want {
			t.Fatalf("%q: %d notifications, want %d", n.Message, got, want)
		}
	}

	handle(warning("TraceRoute can only be sent once every 30 seconds"), 0)

	// Kept back, so it doesn't use up the hour.
	foreground = true
	handle(duty(9), 0)
	foreground = false
	cfg.UI.Notifications.Events.NodeWarnings = false
	handle(duty(9), 0)
	cfg.UI.Notifications.Events.NodeWarnings = true

	handle(duty(8), 1)
	handle(duty(7), 1)
	handle(key, 2)
	handle(key, 2)
	now = now.Add(nodeWarningInterval - time.Second)
	handle(duty(6), 2)
	now = now.Add(time.Second)
	handle(duty(5), 3)

	// A reconnect keeps the limit, another node has its own.
	collector.handleConn(busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	collector.handleFrame(nodeFrame(1, "one"))
	handle(duty(4), 3)
	collector.handleConn(busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	collector.handleFrame(nodeFrame(2, "two"))
	handle(duty(3), 4)
	handle(key, 5)

	got := sender.snapshot()[0]
	if got.Title != notificationTitleNodeWarning || got.Content != "Duty cycle limit exceeded. You can send again in 8 mins" {
		t.Fatalf("notification: %+v", got)
	}
}

// Firmware 2.7 sends neither a type nor a payload with its key warnings. The
// texts are those of its NodeDB.h and NodeDB.cpp.
func TestOldFirmwareKeyWarningsReachTheSystem(t *testing.T) {
	cfg := config.Default()
	foreground := false
	service, messageBus, sender := newAlertTestService(t, &cfg, &foreground)
	service.Start(t.Context())
	collector := NewFirmwareNoticeCollector()
	collector.Start(t.Context(), messageBus)
	collector.ReleaseAlerts()
	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("codec: %v", err)
	}
	receive := func(wire *generated.FromRadio) {
		t.Helper()
		payload, err := proto.Marshal(wire)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		frame, err := codec.DecodeFromRadio(payload)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		messageBus.Publish(bus.TopicRadioFrom, frame)
	}

	receive(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 7}}})
	texts := []string{
		"Compromised keys were detected and regenerated.",
		"Remote device Base has advertised your public key. This may indicate a compromised key. " +
			"You may need to regenerate your public keys.",
	}
	for i, text := range texts {
		receive(&generated.FromRadio{PayloadVariant: &generated.FromRadio_ClientNotification{
			ClientNotification: &generated.ClientNotification{Level: generated.LogRecord_WARNING, Message: text},
		}})
		if got := sender.waitForCount(t, i+1)[i]; got.Content != text {
			t.Fatalf("notification: %+v", got)
		}
	}
}

// The radio runs before the notification service does.
func TestNodeWarningsWaitForTheNotificationService(t *testing.T) {
	cfg := config.Default()
	foreground := false
	service, messageBus, sender := newAlertTestService(t, &cfg, &foreground)
	changes := messageBus.Subscribe(bus.TopicFirmwareNotices)
	collector := NewFirmwareNoticeCollector()
	collector.Start(t.Context(), messageBus)
	messageBus.Publish(bus.TopicRadioFrom, nodeFrame(1, "one"))
	key := busmsg.ClientNotification{
		Level: generated.LogRecord_WARNING, Type: generated.ClientNotification_DUPLICATED_PUBLIC_KEY, Message: "duplicate",
	}
	for range 2 {
		messageBus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{ClientNotification: &key})
		// The alert would have gone out before this.
		<-changes
	}
	if got := len(collector.Notices()); got != 1 {
		t.Fatalf("expected one notice, got %d", got)
	}

	service.Start(t.Context())
	collector.ReleaseAlerts()

	if got := sender.waitForCount(t, 1); len(got) != 1 || got[0].Content != "duplicate" {
		t.Fatalf("notifications: %+v", got)
	}
}
