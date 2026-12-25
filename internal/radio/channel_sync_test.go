package radio

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// fakeSync records the channel lists which the service hands over.
type fakeSync struct {
	mu       sync.Mutex
	calls    []domain.ChannelSet
	revision uint64
	// next is the revision returned by the following calls.
	next uint64
	// errs are returned by the first calls.
	errs []error
	// wait, if set, holds every call until it is closed.
	wait   chan struct{}
	titles map[string]string
	// onSync runs during every call.
	onSync func()
}

func (f *fakeSync) SyncChannels(ctx context.Context, set domain.ChannelSet) (uint64, error) {
	f.mu.Lock()
	f.calls = append(f.calls, set)
	var err error
	if len(f.errs) > 0 {
		err, f.errs = f.errs[0], f.errs[1:]
	}
	wait, next, onSync := f.wait, f.next, f.onSync
	f.mu.Unlock()
	if onSync != nil {
		onSync()
	}
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}

	return next, err
}

func (f *fakeSync) Revision() uint64 { return f.revision }

func (f *fakeSync) ChatTitle(chatKey string) string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.titles[chatKey]
}

func (f *fakeSync) count() int {
	synctest.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.calls)
}

// download answers a request with the given channel names, the first of which
// is the primary channel.
func download(preset generated.Config_LoRaConfig_ModemPreset, names ...string) func(*fakeNode, uint32) {
	return func(node *fakeNode, id uint32) {
		node.sendMyInfo()
		for i, name := range names {
			role := generated.Channel_SECONDARY
			if i == 0 {
				role = generated.Channel_PRIMARY
			}
			node.send(wireChannel(int32(i), role, name))
		}
		node.send(wireLoRa(preset))
		node.sendConfigComplete(id)
	}
}

var downloadAB = download(generated.Config_LoRaConfig_LONG_FAST, "A", "B")

func (n *fakeNode) answer(with func(*fakeNode, uint32)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onWantConfig = with
}

func (n *fakeNode) texts() []string {
	synctest.Wait()
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, packet := range n.packets {
		if packet.GetDecoded().GetPortnum() == generated.PortNum_TEXT_MESSAGE_APP {
			out = append(out, string(packet.GetDecoded().GetPayload()))
		}
	}

	return out
}

func (n *fakeNode) sendText(channel uint32, text string) {
	n.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
		From: 2, To: broadcastNodeNum, Channel: channel, Id: 77,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum: generated.PortNum_TEXT_MESSAGE_APP, Payload: []byte(text),
		}},
	}}})
}

type syncRun struct {
	svc    *Service
	cancel context.CancelFunc

	mu        sync.Mutex
	completed int
	texts     []domain.ChatMessage
}

// startSynced runs the whole service against node until the test ends. It must
// be called in a synctest bubble.
func startSynced(t *testing.T, node *fakeNode, hook ChannelSync) *syncRun {
	t.Helper()
	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	run := &syncRun{cancel: cancel}
	frames := messageBus.Subscribe(bus.TopicRadioFrom)
	texts := messageBus.Subscribe(bus.TopicTextMessage)
	go func() {
		for raw := range frames {
			if frame, _ := raw.(DecodedFrame); frame.WantConfigReady {
				run.mu.Lock()
				run.completed++
				run.mu.Unlock()
			}
		}
	}()
	go func() {
		for raw := range texts {
			msg, _ := raw.(domain.ChatMessage)
			run.mu.Lock()
			run.texts = append(run.texts, msg)
			run.mu.Unlock()
		}
	}()
	run.svc = NewService(slog.New(slog.DiscardHandler), messageBus, node, codec, WithChannelSync(hook))
	run.svc.Start(ctx)
	t.Cleanup(func() {
		cancel()
		synctest.Wait()
		messageBus.Close()
		synctest.Wait()
	})

	return run
}

func (r *syncRun) send(chatKey, text string, revision uint64) error {
	res := <-r.svc.SendText(chatKey, text, TextSendOptions{ChatRevision: revision})

	return res.Err
}

// published returns the text messages published since the last call.
func (r *syncRun) published() []domain.ChatMessage {
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.texts
	r.texts = nil

	return out
}

func (r *syncRun) completions() int {
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.completed
}

func expectSend(t *testing.T, run *syncRun, chatKey string, revision uint64, want error) {
	t.Helper()
	if err := run.send(chatKey, "hi", revision); !errors.Is(err, want) {
		t.Fatalf("send to %s at revision %d: got %v, want %v", chatKey, revision, err, want)
	}
}

func TestServiceSyncsChannelsBeforeTheCompletionAndTheNextFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = func(node *fakeNode, id uint32) {
			downloadAB(node, id)
			node.sendText(1, "right after")
		}
		hook := &fakeSync{next: 3, revision: 1, wait: make(chan struct{})}
		run := startSynced(t, node, hook)

		synctest.Wait()
		if hook.count() != 1 || run.completions() != 0 || len(run.published()) != 0 {
			t.Fatal("the frames after the channels must wait for the hook")
		}
		close(hook.wait)
		synctest.Wait()
		if run.completions() != 1 {
			t.Fatal("completion was not published")
		}
		got := run.published()
		if len(got) != 1 || got[0].ChatRevision != 3 {
			t.Fatalf("published: %+v", got)
		}
		titles := []string{hook.calls[0].Slots[0].Title, hook.calls[0].Slots[1].Title}
		if !slices.Equal(titles, []string{"A", "B"}) {
			t.Fatalf("synced %v", titles)
		}
	})
}

func TestServiceRefusesChannelMessagesBeforeTheFirstSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The first request is lost, while heartbeats are answered.
		node := newFakeNode()
		node.answersHeartbeats = true
		hook := &fakeSync{revision: 2, next: 2}
		run := startSynced(t, node, hook)
		synctest.Wait()

		expectSend(t, run, "channel:0", 2, ErrChannelsUnknown)
		expectSend(t, run, "dm:!00000002", 0, nil)
		node.sendText(0, "early")
		got := run.published()
		if len(got) != 2 || got[0].ChatRevision != 2 || got[1].ChatRevision != 2 {
			t.Fatalf("published: %+v", got)
		}

		node.answer(downloadAB)
		time.Sleep(time.Minute)
		expectSend(t, run, "channel:0", 2, nil)
		if texts := node.texts(); len(texts) != 2 {
			t.Fatalf("written: %v", texts)
		}
		if got := run.published(); len(got) != 1 || got[0].ChatRevision != 2 {
			t.Fatalf("published: %+v", got)
		}
	})
}

func TestServiceRefusesAMessageSentDuringAMove(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		hook := &fakeSync{next: 1, wait: make(chan struct{})}
		run := startSynced(t, node, hook)
		synctest.Wait()

		res := run.svc.SendText("channel:0", "hi", TextSendOptions{})
		synctest.Wait()
		if len(res) != 0 {
			t.Fatal("the send did not wait for the hook")
		}
		close(hook.wait)
		if got := <-res; !errors.Is(got.Err, ErrChannelsChanged) {
			t.Fatalf("got %v", got.Err)
		}
		if texts := node.texts(); len(texts) != 0 {
			t.Fatalf("written: %v", texts)
		}
		expectSend(t, run, "channel:0", 1, nil)
		expectSend(t, run, "channel:0", 0, ErrChannelsChanged)
	})
}

func TestServiceRepeatsARequestUntilTheSyncSucceeds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		hook := &fakeSync{errs: []error{errors.New("database is locked")}}
		run := startSynced(t, node, hook)
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)

		time.Sleep(time.Hour)
		if hook.count() != 2 || len(node.sent()) != 2 {
			t.Fatalf("syncs %d, requests %v", hook.count(), node.requestTimes())
		}
		expectSend(t, run, "channel:0", 0, nil)
	})
}

func TestServiceBacksOffWhileTheSyncKeepsFailing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		hook := &fakeSync{}
		for range 100 {
			hook.errs = append(hook.errs, errors.New("database is locked"))
		}
		startSynced(t, node, hook)

		time.Sleep(time.Hour)
		times := node.requestTimes()
		if len(times) < 8 || len(times) > 20 {
			t.Fatalf("requests at %v", times)
		}
		wait := initialRepeatWait
		for i := 1; i < len(times); i++ {
			// The repeat follows a read, here at most a heartbeat after it is due.
			if got := times[i] - times[i-1]; got < wait || got > wait+25*time.Second {
				t.Fatalf("wait %d was %s, want %s: %v", i, got, wait, times)
			}
			wait = min(2*wait, maxRepeatWait)
		}
	})
}

func TestServiceRepeatsADownloadWithoutLoRaConfig(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = func(node *fakeNode, id uint32) {
			node.sendMyInfo()
			node.send(wireChannel(0, generated.Channel_PRIMARY, "A"))
			node.sendConfigComplete(id)
		}
		hook := &fakeSync{}
		run := startSynced(t, node, hook)
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)

		node.answer(downloadAB)
		time.Sleep(time.Hour)
		if hook.count() != 1 || len(node.sent()) != 2 {
			t.Fatalf("syncs %d, requests %v", hook.count(), node.requestTimes())
		}
		expectSend(t, run, "channel:0", 0, nil)
	})
}

func setChannelMessage() *generated.AdminMessage {
	return &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_SetChannel{
		SetChannel: &generated.Channel{Index: 1},
	}}
}

func TestServiceTreatsSlotsAsUnknownAfterSetChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		hook := &fakeSync{}
		run := startSynced(t, node, hook)
		synctest.Wait()

		if _, err := run.svc.SendAdmin(1, 0, false, setChannelMessage()); err != nil {
			t.Fatalf("set channel: %v", err)
		}
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)
		expectSend(t, run, "dm:!00000002", 0, nil)

		// Nobody asks for the new list, as after a save which has failed.
		time.Sleep(time.Minute)
		requests := node.sent()
		if len(requests) != 2 || requests[1].id == configOnlyWantConfigID {
			t.Fatalf("requests: %+v", requests)
		}
		expectSend(t, run, "channel:0", 0, nil)
	})
}

func TestServiceIgnoresALateProbeAnswerAfterAChannelChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		hook := &fakeSync{}
		run := startSynced(t, node, hook)
		synctest.Wait()

		// A config-only request is outstanding.
		node.answer(nil)
		node.reboot()
		synctest.Wait()
		if requests := node.sent(); len(requests) != 2 || requests[1].id != configOnlyWantConfigID {
			t.Fatalf("requests: %+v", requests)
		}

		if _, err := run.svc.SendAdmin(1, 0, false, setChannelMessage()); err != nil {
			t.Fatalf("set channel: %v", err)
		}
		run.svc.RequestFullConfig()
		synctest.Wait()
		requests := node.sent()
		if len(requests) != 3 || requests[2].id == configOnlyWantConfigID {
			t.Fatalf("requests: %+v", requests)
		}

		downloadAB(node, configOnlyWantConfigID)
		synctest.Wait()
		if hook.count() != 1 {
			t.Fatal("the old channel list was accepted")
		}
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)

		download(generated.Config_LoRaConfig_LONG_FAST, "A", "C")(node, requests[2].id)
		synctest.Wait()
		if hook.count() != 2 {
			t.Fatal("the new channel list was not synced")
		}
		expectSend(t, run, "channel:0", 0, nil)
	})
}

func TestServiceIgnoresADownloadRequestedBeforeAChannelChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		hook := &fakeSync{}
		run := startSynced(t, node, hook)
		synctest.Wait()

		if _, err := run.svc.SendAdmin(1, 0, false, setChannelMessage()); err != nil {
			t.Fatalf("set channel: %v", err)
		}
		downloadAB(node, node.sent()[0].id)
		synctest.Wait()
		if hook.count() != 0 {
			t.Fatal("a channel list from before the change was synced")
		}
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)

		node.answer(downloadAB)
		time.Sleep(time.Minute)
		expectSend(t, run, "channel:0", 0, nil)
	})
}

func TestServiceWritesNoRequestBeforeThePendingSetChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		release := make(chan struct{})
		node.onPacket = func(*generated.MeshPacket) { <-release }
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()

		done := make(chan error)
		go func() {
			_, err := run.svc.SendAdmin(1, 0, false, setChannelMessage())
			done <- err
		}()
		synctest.Wait()
		node.reboot()
		synctest.Wait()
		if requests := node.sent(); len(requests) != 1 {
			t.Fatalf("asked for the list before set_channel was written: %+v", requests)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("set channel: %v", err)
		}
		synctest.Wait()
		if requests := node.sent(); len(requests) != 2 {
			t.Fatalf("requests: %+v", requests)
		}
		expectSend(t, run, "channel:0", 0, nil)
	})
}

func TestServiceAsksForTheListAgainAfterARebootAndAReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()

		node.answer(nil)
		node.reboot()
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)
		downloadAB(node, configOnlyWantConfigID)
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, nil)

		node.fail <- errors.New("cable pulled")
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)
		node.answer(downloadAB)
		time.Sleep(2 * time.Second)
		expectSend(t, run, "channel:0", 0, nil)
	})
}

func TestServiceRequestsNothingWhileDisconnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		node.fail <- errors.New("cable pulled")
		synctest.Wait()

		run.svc.RequestFullConfig()
		synctest.Wait()
		if requests := node.sent(); len(requests) != 1 {
			t.Fatalf("requests: %+v", requests)
		}
		time.Sleep(2 * time.Second)
		if requests := node.sent(); len(requests) != 2 {
			t.Fatalf("requests after reconnecting: %+v", requests)
		}
	})
}

func TestServiceStopsWhileTheSyncWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{wait: make(chan struct{})})
		synctest.Wait()
		res := run.svc.SendText("channel:0", "hi", TextSendOptions{})
		synctest.Wait()

		run.cancel()
		synctest.Wait()
		// The outbox may stop before it answers, but must not write.
		if len(res) == 1 && (<-res).Err == nil {
			t.Fatal("sent during shutdown")
		}
		if texts := node.texts(); len(texts) != 0 {
			t.Fatalf("written: %v", texts)
		}
	})
}

func TestServiceRefusesAnotherChannelAfterAnUnidentifiedList(t *testing.T) {
	const unknown = generated.Config_LoRaConfig_ModemPreset(1000)
	tests := []struct {
		name    string
		channel string // the own name of the channel in slot 1
		title   string // of its chat
		want    error
	}{
		{name: "named, same title", channel: "Ops", title: "Ops"},
		{name: "named, another title", channel: "Ops", title: "Friends", want: ErrChannelsChanged},
		{name: "named, preset title", channel: "Ops", title: "LongFast", want: ErrChannelsChanged},
		{name: "unnamed, named chat", title: "Friends", want: ErrChannelsChanged},
		{name: "unnamed, preset title", title: "LongFast"},
		{name: "unnamed, custom", title: "Custom"},
		{name: "unnamed, numbered", title: "Channel 1"},
		{name: "unnamed, own key", title: "channel:1"},
		{name: "unnamed, no chat"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				node.onWantConfig = download(unknown, "", tc.channel)
				hook := &fakeSync{titles: map[string]string{"channel:1": tc.title}}
				run := startSynced(t, node, hook)
				synctest.Wait()

				expectSend(t, run, "channel:1", 0, tc.want)
				// The unnamed primary channel keeps working.
				expectSend(t, run, "channel:0", 0, nil)

				// A list which can be compared lifts the refusal.
				node.answer(download(generated.Config_LoRaConfig_LONG_FAST, "", tc.channel))
				node.reboot()
				synctest.Wait()
				expectSend(t, run, "channel:1", 0, nil)
			})
		})
	}
}

func TestDownloadStateKeepsARequestMadeBeforeCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var d downloadState
		d.reset()
		d.requested(configOnlyWantConfigID, new(atomic.Uint64))
		number, _, ok := d.answered(configOnlyWantConfigID)
		if !ok {
			t.Fatal("the request is not answered")
		}
		d.requested(configOnlyWantConfigID, new(atomic.Uint64))
		d.completed(number)
		time.Sleep(initialRepeatWait)
		if !d.repeatDue() {
			t.Fatal("the newer request was forgotten")
		}
	})
}

func TestChannelRefusalsReadAsSentences(t *testing.T) {
	for _, err := range []error{ErrChannelsChanged, ErrChannelsUnknown} {
		if !strings.Contains(err.Error(), "send again") {
			t.Fatalf("%q does not tell what to do", err)
		}
	}
}

func TestDownloadStateKeepsAFullRequestWhichIsNotWrittenYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var d downloadState
		d.reset()
		d.requested(configOnlyWantConfigID, new(atomic.Uint64))
		number, _, _ := d.answered(configOnlyWantConfigID)
		d.requireFull()
		// The answer which was being handled, and one which arrives later.
		d.completed(number)
		if _, _, ok := d.answered(configOnlyWantConfigID); ok {
			t.Fatal("an earlier request still counts")
		}
		if !d.needsFull() {
			t.Fatal("the full download is not asked for any more")
		}
		time.Sleep(initialRepeatWait)
		if !d.repeatDue() {
			t.Fatal("the request would never be repeated")
		}
	})
}
