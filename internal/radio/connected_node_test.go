package radio

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	firstNode  = "!00000001"
	secondNode = "!00000002"
)

func (r *syncRun) sendThrough(node, chatKey string) <-chan SendResult {
	return r.svc.SendText(chatKey, "hi", TextSendOptions{LocalNodeID: node})
}

func expectRefusals(t *testing.T, run *syncRun, node *fakeNode, want error, chatKeys ...string) {
	t.Helper()
	for _, chatKey := range chatKeys {
		if got := <-run.sendThrough(firstNode, chatKey); !errors.Is(got.Err, want) {
			t.Fatalf("send to %s: got %v, want %v", chatKey, got.Err, want)
		}
	}
	if texts := node.texts(); len(texts) != 0 {
		t.Fatalf("expected nothing to be written, got %v", texts)
	}
	if published := run.published(); len(published) != 0 {
		t.Fatalf("expected nothing to be published, got %+v", published)
	}
}

func TestServiceRefusesMessagesForAReplacedNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		for _, chatKey := range []string{"dm:!00000009", "channel:0"} {
			if got := <-run.sendThrough(firstNode, chatKey); got.Err != nil {
				t.Fatalf("send to %s: %v", chatKey, got.Err)
			}
		}
		run.published()
		node.mu.Lock()
		node.packets = nil
		node.mu.Unlock()

		// Another device answers at the same address and says nothing at first. The
		// codec still has the ID of the one before.
		node.answer(nil)
		node.fail <- errors.New("unplugged")
		time.Sleep(initialRetryDelay)
		synctest.Wait()
		if node.connectCount() != 2 || run.svc.LocalNodeID() != firstNode {
			t.Fatalf("connects %d, node %s", node.connectCount(), run.svc.LocalNodeID())
		}
		expectRefusals(t, run, node, ErrNodeUnknown, "dm:!00000009")

		// It has the same channels, so their revision stays.
		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 2}}})
		node.send(wireChannel(0, generated.Channel_PRIMARY, "A"))
		node.send(wireChannel(1, generated.Channel_SECONDARY, "B"))
		node.send(wireLoRa(generated.Config_LoRaConfig_LONG_FAST))
		requests := node.sent()
		node.sendConfigComplete(requests[len(requests)-1].id)
		synctest.Wait()
		expectRefusals(t, run, node, ErrNodeChanged, "dm:!00000009", "channel:0")

		if got := <-run.sendThrough(secondNode, "channel:0"); got.Err != nil {
			t.Fatalf("send through the new node: %v", got.Err)
		}
	})
}

// The second message was accepted while the first device was connected, and its
// turn comes when that is gone.
func TestServiceRefusesAQueuedMessageAfterTheConnectionIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		release := make(chan struct{})
		node.onPacket = func(*generated.MeshPacket) { <-release }
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()

		first := run.sendThrough(firstNode, "dm:!00000009")
		second := run.sendThrough(firstNode, "dm:!00000009")
		synctest.Wait()
		node.fail <- errors.New("unplugged")
		// No new connection starts under a message which is being written.
		time.Sleep(initialRetryDelay)
		synctest.Wait()
		if node.connectCount() != 1 {
			t.Fatalf("expected the reconnect to wait, got %d connects", node.connectCount())
		}
		close(release)

		if got := <-first; got.Err != nil {
			t.Fatalf("first message: %v", got.Err)
		}
		if got := <-second; !errors.Is(got.Err, ErrNodeUnknown) {
			t.Fatalf("second message: %v", got.Err)
		}
		if texts := node.texts(); len(texts) != 1 {
			t.Fatalf("expected one message to be written, got %v", texts)
		}
	})
}

// A reply and a reaction wait in the outbox while another device takes over.
func TestServiceRefusesQueuedMessagesAfterTheNodeWasReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		// A channel message waits for this lock and holds up the ones behind it.
		if !run.svc.channels.lock.lock(t.Context()) {
			t.Fatal("expected the lock")
		}
		run.sendThrough(firstNode, "channel:0")
		var queued []<-chan SendResult
		for _, opts := range []TextSendOptions{
			{LocalNodeID: firstNode, ReplyToDeviceMessageID: "5"},
			{LocalNodeID: firstNode, ReplyToDeviceMessageID: "5", Emoji: 1},
		} {
			queued = append(queued, run.svc.SendText("dm:!00000009", "hi", opts))
		}
		synctest.Wait()

		node.answer(nil)
		node.fail <- errors.New("unplugged")
		time.Sleep(initialRetryDelay)
		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 2}}})
		synctest.Wait()
		if got := run.svc.LocalNodeID(); got != secondNode {
			t.Fatalf("expected the new node to be known, got %s", got)
		}
		run.svc.channels.lock.unlock()

		for i, result := range queued {
			if got := <-result; !errors.Is(got.Err, ErrNodeChanged) {
				t.Fatalf("message %d: got %v, want %v", i, got.Err, ErrNodeChanged)
			}
		}
		if texts := node.texts(); len(texts) != 0 {
			t.Fatalf("expected nothing to be written, got %v", texts)
		}
	})
}

func TestServiceReconnectsToTheSameNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		node.fail <- errors.New("unplugged")
		time.Sleep(initialRetryDelay)
		synctest.Wait()

		if got := <-run.sendThrough(firstNode, "dm:!00000009"); got.Err != nil {
			t.Fatalf("send after the reconnect: %v", got.Err)
		}
	})
}

// requests are the four requests which name the node they have to leave through.
var requests = map[string]func(*Service, string) error{
	"admin": func(svc *Service, node string) error {
		_, err := svc.SendAdmin(1, 0, false, rebootMessage(), node)

		return err
	},
	"set channel": func(svc *Service, node string) error {
		_, err := svc.SendAdmin(1, 0, false, setChannelMessage(), node)

		return err
	},
	"traceroute": func(svc *Service, node string) error {
		_, err := svc.SendTraceroute(9, 0, node)

		return err
	},
	"node info": func(svc *Service, node string) error {
		_, err := svc.SendNodeInfoRequest(9, 0, &generated.User{Id: node}, node)

		return err
	},
	"telemetry": func(svc *Service, node string) error {
		_, err := svc.SendTelemetryRequest(9, 0, TelemetryRequestDevice, node)

		return err
	},
}

func packetCount(node *fakeNode) int {
	synctest.Wait()
	node.mu.Lock()
	defer node.mu.Unlock()

	return len(node.packets)
}

func TestServiceSendsRequestsThroughTheExpectedNodeOnly(t *testing.T) {
	for name, send := range requests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				node.onWantConfig = downloadAB
				run := startSynced(t, node, &fakeSync{})
				synctest.Wait()

				if err := send(run.svc, secondNode); !errors.Is(err, ErrNodeChanged) {
					t.Fatalf("another node: %v", err)
				}
				run.svc.node.drop()
				if err := send(run.svc, firstNode); !errors.Is(err, ErrNodeUnknown) {
					t.Fatalf("unknown node: %v", err)
				}
				if got := packetCount(node); got != 0 {
					t.Fatalf("%d packets written", got)
				}
				// A refused write of a channel leaves the channels known.
				if err := run.svc.checkChannel(run.svc.channels.revision.Load()); err != nil {
					t.Fatalf("channels: %v", err)
				}
				run.svc.node.identify(firstNode)
				for _, expected := range []string{firstNode, ""} {
					if err := send(run.svc, expected); err != nil {
						t.Fatalf("send for %q: %v", expected, err)
					}
				}
			})
		})
	}
}

// replacingCodec runs a hook between the ticket of a request and its write.
type replacingCodec struct {
	Codec
	encoding func()
}

func (c *replacingCodec) EncodeAdmin(to, channel uint32, wantResponse bool, payload *generated.AdminMessage) (EncodedAdmin, error) {
	c.encoding()

	return c.Codec.EncodeAdmin(to, channel, wantResponse, payload)
}

func (c *replacingCodec) EncodeTraceroute(to, channel uint32) (EncodedTraceroute, error) {
	c.encoding()

	return c.Codec.EncodeTraceroute(to, channel)
}

func (c *replacingCodec) EncodeNodeInfoRequest(to, channel uint32, requester *generated.User) (EncodedNodeInfoRequest, error) {
	c.encoding()

	return c.Codec.EncodeNodeInfoRequest(to, channel, requester)
}

func (c *replacingCodec) EncodeTelemetryRequest(to, channel uint32, kind TelemetryRequestKind) (EncodedTelemetryRequest, error) {
	c.encoding()

	return c.Codec.EncodeTelemetryRequest(to, channel, kind)
}

func TestServiceRefusesARequestWhoseConnectionIsReplacedBeforeTheWrite(t *testing.T) {
	for name, send := range requests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				node.onWantConfig = downloadAB
				run := startSynced(t, node, &fakeSync{})
				synctest.Wait()
				run.svc.codec = &replacingCodec{Codec: run.svc.codec, encoding: func() {
					node.fail <- errors.New("unplugged")
					time.Sleep(initialRetryDelay)
					synctest.Wait()
				}}

				if err := send(run.svc, firstNode); !errors.Is(err, ErrNotConnected) {
					t.Fatalf("got %v", err)
				}
				if node.connectCount() != 2 {
					t.Fatalf("connects %d", node.connectCount())
				}
				if got := packetCount(node); got != 0 {
					t.Fatalf("%d packets written", got)
				}
			})
		})
	}
}

func TestServiceAcceptsAFormerNumberOfTheNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		expect := func(stage string) {
			t.Helper()
			if err := run.svc.checkRequestNode(firstNode); err != nil {
				t.Fatalf("%s: %v", stage, err)
			}
		}

		// As handleFrame does it: the number is noted before the node is identified.
		run.svc.nodeNumbers.note(2)
		expect("noted")
		if err := run.svc.checkRequestNode(secondNode); err != nil {
			t.Fatalf("new number before the node is identified: %v", err)
		}
		run.svc.node.identify(secondNode)
		expect("identified")
		if err := run.svc.checkRequestNode(secondNode); err != nil {
			t.Fatalf("new number: %v", err)
		}
		if err := run.svc.checkRequestNode("!00000003"); !errors.Is(err, ErrNodeChanged) {
			t.Fatalf("unrelated number: %v", err)
		}
	})
}

// A request with the old number is good at every moment of the change.
func TestServiceNotesANewNumberBeforeItIdentifiesTheNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The node sends no channels, so that a MyInfo starts the download anew.
		node := newFakeNode()
		run := startSynced(t, node, &fakeSync{})
		myInfo := func(num, nodes uint32) {
			node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{
				MyInfo: &generated.MyNodeInfo{MyNodeNum: num, NodedbCount: nodes},
			}})
			synctest.Wait()
		}
		myInfo(1, 1)
		// The download status is announced while handleFrame is at work.
		var checks []error
		run.svc.bus = &hookBus{MessageBus: run.svc.bus, onTopic: func(topic string) {
			if topic == bus.TopicDownloadStatus {
				checks = append(checks, run.svc.checkRequestNode(firstNode))
			}
		}}

		myInfo(2, 2)

		if len(checks) == 0 {
			t.Fatal("nothing was announced")
		}
		for _, err := range checks {
			if err != nil {
				t.Fatalf("while the frame was handled: %v", err)
			}
		}
	})
}

// The node tells its new number in a MyInfo alone.
func TestServiceFollowsANumberChangeForRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 2}}})
		synctest.Wait()

		for _, expected := range []string{firstNode, secondNode} {
			if _, err := run.svc.SendTraceroute(9, 0, expected); err != nil {
				t.Fatalf("%s: %v", expected, err)
			}
		}
	})
}

// The chats show what an error unwraps to in the end.
func TestServiceMarksAFailedWriteWithoutChangingItsText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		failure := errors.New("broken pipe")
		node.mu.Lock()
		node.packetErr = failure
		node.mu.Unlock()

		_, err := run.svc.SendAdmin(1, 0, false, rebootMessage(), firstNode)
		if !errors.Is(err, ErrWriteFailed) || errors.Is(err, ErrWriteInterrupted) {
			t.Fatalf("admin: %v", err)
		}
		got := <-run.sendThrough(firstNode, "dm:!00000009")
		cause := got.Err
		for errors.Unwrap(cause) != nil {
			cause = errors.Unwrap(cause)
		}
		if !errors.Is(got.Err, ErrWriteFailed) || !errors.Is(cause, failure) {
			t.Fatalf("message: %v, cause %v", got.Err, cause)
		}
	})
}
