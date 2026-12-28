package radio

import (
	"errors"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

var downloadBA = download(generated.Config_LoRaConfig_LONG_FAST, "B", "A")

var errDatabaseLocked = errors.New("database is locked")

// acknowledge tells that the node has processed the admin packet with this id.
func (n *fakeNode) acknowledge(id string) {
	requestID, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		panic(err)
	}
	n.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
		From: 1, To: 1, Id: 5,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum: generated.PortNum_ROUTING_APP, RequestId: uint32(requestID),
		}},
	}}})
}

func setChannel(t *testing.T, run *syncRun) string {
	t.Helper()
	id, err := run.svc.SendAdmin(1, 0, false, setChannelMessage(), "")
	if err != nil {
		t.Fatalf("set channel: %v", err)
	}

	return id
}

func TestServiceAsksAgainWhenSetChannelIsProcessedLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		hook := &fakeSync{}
		run := startSynced(t, node, hook)
		synctest.Wait()

		// The save gives up and asks for the list, which the node answers before it
		// has applied the change.
		id := setChannel(t, run)
		run.svc.RequestFullConfig()
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, nil)

		node.answer(nil)
		node.acknowledge(id)
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)
		requests := node.sent()
		if len(requests) != 3 || requests[2].id == configOnlyWantConfigID {
			t.Fatalf("requests: %+v", requests)
		}

		download(generated.Config_LoRaConfig_LONG_FAST, "A", "C")(node, requests[2].id)
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, nil)
		if hook.count() != 3 {
			t.Fatalf("synced %d lists", hook.count())
		}

		// The same status again changes nothing.
		node.acknowledge(id)
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, nil)
	})
}

// heldCodec holds full requests after they are encoded, until release is closed.
type heldCodec struct {
	*MeshtasticCodec
	release chan struct{}
}

func (c heldCodec) EncodeWantConfig() ([]byte, uint32, error) {
	payload, id, err := c.MeshtasticCodec.EncodeWantConfig()
	<-c.release

	return payload, id, err
}

func TestServiceAcceptsARequestWrittenJustAfterTheSetChannelReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		id := setChannel(t, run)

		// The report comes while the request is being made, so it isn't counted yet.
		release := make(chan struct{})
		run.svc.codec = heldCodec{MeshtasticCodec: run.svc.codec.(*MeshtasticCodec), release: release}
		run.svc.RequestFullConfig()
		synctest.Wait()
		node.acknowledge(id)
		synctest.Wait()
		close(release)
		synctest.Wait()

		expectSend(t, run, "channel:0", 0, nil)
		if requests := node.sent(); len(requests) != 2 {
			t.Fatalf("requests: %+v", requests)
		}
	})
}

func TestServiceDownloadsOnceAfterAnAcknowledgedSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()

		for _, id := range []string{setChannel(t, run), setChannel(t, run)} {
			node.acknowledge(id)
			synctest.Wait()
		}
		run.svc.RequestFullConfig()
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, nil)

		time.Sleep(time.Hour)
		if requests := node.sent(); len(requests) != 2 {
			t.Fatalf("requests: %+v", requests)
		}
	})
}

func TestServiceForgetsUnansweredSetChannelWithTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		id := setChannel(t, run)

		node.fail <- errors.New("cable pulled")
		time.Sleep(2 * time.Second)
		synctest.Wait()
		before := len(node.sent())
		node.acknowledge(id)
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, nil)
		if extra := len(node.sent()) - before; extra != 0 {
			t.Fatalf("the status of an earlier connection caused %d requests", extra)
		}
	})
}

// failingOnce syncs A and B, then fails to sync them swapped, with a message
// right behind the completion.
func failingOnce(t *testing.T, errs ...error) (*fakeNode, *fakeSync, *syncRun) {
	t.Helper()
	node := newFakeNode()
	node.answersHeartbeats = true
	node.onWantConfig = downloadAB
	hook := &fakeSync{errs: append([]error{nil}, errs...)}
	run := startSynced(t, node, hook)
	synctest.Wait()

	hook.mu.Lock()
	hook.next = 1
	hook.mu.Unlock()
	node.answer(func(node *fakeNode, id uint32) {
		node.answer(nil)
		downloadBA(node, id)
		node.sendText(0, "for B")
	})
	node.reboot()
	synctest.Wait()

	return node, hook, run
}

func TestServiceSyncsAgainBeforeAChannelMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node, hook, run := failingOnce(t, errDatabaseLocked)

		got := run.published()
		if len(got) != 1 || got[0].ChatRevision != 1 || hook.count() != 3 {
			t.Fatalf("published %+v after %d syncs", got, hook.count())
		}
		expectSend(t, run, "channel:0", 1, nil)

		// The retry has done what the download was asked for.
		before := len(node.sent())
		time.Sleep(time.Hour)
		synctest.Wait()
		if extra := len(node.sent()) - before; extra != 0 {
			t.Fatalf("%d more requests after the list was synced", extra)
		}
	})
}

func TestServiceDoesNotHoldEveryMessageForABrokenDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node, hook, run := failingOnce(t, errDatabaseLocked, errDatabaseLocked, errDatabaseLocked)

		node.sendText(0, "second")
		got := run.published()
		if len(got) != 2 || got[0].ChatRevision != 0 || got[1].ChatRevision != 0 || hook.count() != 3 {
			t.Fatalf("published %+v after %d syncs", got, hook.count())
		}
		time.Sleep(syncRetryWait)
		node.sendText(0, "third")
		synctest.Wait()
		if hook.count() != 4 {
			t.Fatalf("synced %d times", hook.count())
		}
	})
}

func TestServiceDoesNotSyncAnOutdatedListAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node, hook, run := failingOnce(t, errDatabaseLocked, errDatabaseLocked)
		time.Sleep(syncRetryWait)

		setChannel(t, run)
		node.sendText(0, "after the change")
		synctest.Wait()
		if hook.count() != 3 {
			t.Fatalf("synced %d times", hook.count())
		}
	})
}

func TestServiceDistrustsSlotsWhileAChangedListIsNotSynced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		hook := &fakeSync{errs: []error{nil, errDatabaseLocked, errDatabaseLocked}}
		run := startSynced(t, node, hook)
		synctest.Wait()

		// A full download does not start a new epoch. The same list leaves the
		// slots as they were.
		run.svc.RequestFullConfig()
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, nil)

		node.answer(downloadBA)
		run.svc.RequestFullConfig()
		synctest.Wait()
		expectSend(t, run, "channel:0", 0, ErrChannelsUnknown)
	})
}

func TestServiceDropsAListWhichChangesWhileItWaitsToBeSynced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		release := make(chan struct{})
		node.onPacket = func(packet *generated.MeshPacket) {
			if packet.GetDecoded().GetPortnum() == generated.PortNum_TEXT_MESSAGE_APP {
				<-release
			}
		}
		hook := &fakeSync{}
		run := startSynced(t, node, hook)
		synctest.Wait()

		// A message is going out, so set_channel and then the hook wait for it.
		sent := run.svc.SendText("channel:0", "hi", TextSendOptions{})
		synctest.Wait()
		done := make(chan error, 1)
		go func() {
			_, err := run.svc.SendAdmin(1, 0, false, setChannelMessage(), "")
			done <- err
		}()
		synctest.Wait()
		downloadAB(node, node.sent()[0].id)
		synctest.Wait()
		close(release)
		<-sent
		if err := <-done; err != nil {
			t.Fatalf("set channel: %v", err)
		}
		if hook.count() != 1 {
			t.Fatalf("synced a list from before the change: %d syncs", hook.count())
		}
	})
}

func TestServiceRefusesInsteadOfHoldingUpOtherMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{wait: make(chan struct{})})
		synctest.Wait()

		started := time.Now()
		channel := run.svc.SendText("channel:0", "hi", TextSendOptions{})
		direct := run.svc.SendText("dm:!00000002", "hi", TextSendOptions{})
		if got := <-channel; !errors.Is(got.Err, ErrChannelsUnknown) {
			t.Fatalf("channel message: %v", got.Err)
		}
		if got := <-direct; got.Err != nil {
			t.Fatalf("direct message: %v", got.Err)
		}
		if waited := time.Since(started); waited != sendTimeout {
			t.Fatalf("waited %s", waited)
		}
	})
}

func TestUnansweredSetChannelMemoryIsBounded(t *testing.T) {
	var state channelState
	for i := range maxUnansweredWrites + 1 {
		state.rememberWrite(channelWrite{id: strconv.Itoa(i)})
	}

	if len(state.writes) != maxUnansweredWrites {
		t.Fatalf("remembered %d", len(state.writes))
	}
	if _, ok := state.takeWrite("0"); ok {
		t.Fatal("the oldest one was kept")
	}
	if _, ok := state.takeWrite(strconv.Itoa(maxUnansweredWrites)); !ok {
		t.Fatal("the newest one was dropped")
	}
}
