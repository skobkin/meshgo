package radio

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/transport"
)

const moved = "disconnected 192.0.2.10 (manual)"

// A write which neither its context nor closing ends must not hide what the user
// does, and the node is unknown from the start.
func TestDisconnectWhileAWriteIsStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		run := startManual(t, node)
		run.expect(t, connecting, connected)
		stuck := make(chan struct{})
		node.set(func() { node.stuck = stuck })
		admin := sendAdmin(run.svc, rebootMessage())
		synctest.Wait()

		run.svc.Disconnect()
		run.expect(t, offline)
		if err := run.svc.node.check("!00000001"); !errors.Is(err, ErrNodeUnknown) {
			t.Fatalf("the node of the ended connection: %v", err)
		}
		run.svc.Connect(nil)
		run.expect(t, connecting)
		run.svc.Disconnect()
		run.expect(t, offline)
		run.svc.Connect(nil)
		run.expect(t, connecting)
		if node.dialCount() != 1 {
			t.Fatalf("%d attempts while the old write runs", node.dialCount())
		}

		node.set(func() { node.stuck = nil })
		close(stuck)
		run.expect(t, connected)
		if err := <-admin; !errors.Is(err, ErrWriteInterrupted) {
			t.Fatalf("stuck write: %v", err)
		}
		node.expectWritten(t)
	})
}

func TestReplacingTheLinkEndsWithTheService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		defer messageBus.Close()
		svc := NewService(slog.New(slog.DiscardHandler), messageBus, newLinkedNode(), newTestCodec(t))
		// Held by a write which never returns.
		svc.writeGate <- struct{}{}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			svc.setDialing(ctx, true)
		}()
		synctest.Wait()
		cancel()
		<-done
	})
}

// The status published during an attempt has its target. Settings saved since
// then show once the attempt is over.
func TestFinalStatusHasTheSavedTarget(t *testing.T) {
	tests := map[string]bool{"an interrupted attempt": false, "a replaced attempt": true}
	for name, uninterruptible := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newLinkedNode()
				gate := make(chan struct{})
				node.dialGate, node.uninterruptible = gate, uninterruptible
				run := startManual(t, node)
				run.expect(t, connecting)
				node.set(func() { node.target, node.dialErr = "192.0.2.10", transport.ErrReplaced })
				run.svc.RetryNow()
				run.svc.Disconnect()
				if uninterruptible {
					run.expect(t, offline)
					close(gate)
					run.expect(t, moved)
				} else {
					run.expect(t, offline, moved)
				}
				run.svc.RetryNow()
				run.expect(t)
				if got := strings.Count(run.log.String(), "disconnected at the user's request"); got != 1 {
					t.Fatalf("logged %d times", got)
				}
			})
		})
	}
}

// Nothing gets to a connection which is still closing, however soon it is sent.
func TestNothingIsWrittenWhileTheOldConnectionCloses(t *testing.T) {
	for name, wait := range map[string]bool{"at once": false, "during the close": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newLinkedNode()
				node.closeTime = 5 * time.Second
				run := startManual(t, node)
				run.expect(t, connecting, connected)
				old := currentLink(run.svc)
				run.svc.Disconnect()
				run.svc.Connect(nil)
				if wait {
					synctest.Wait()
				}
				expectNotConnected(t, <-sendAdmin(run.svc, rebootMessage()))
				expectNotConnected(t, (<-run.svc.SendText("dm:!abcd0001", "hi", TextSendOptions{})).Err)
				expectNotConnected(t, run.svc.SendMQTTProxy(t.Context(), old, proxyMessage("msh/demo", 1)))
				node.expectWritten(t)
			})
		})
	}
}

func TestDisconnectAgainWhileTheOldConnectionCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.closeTime = 5 * time.Second
		run := startManual(t, node)
		run.expect(t, connecting, connected)
		run.svc.Disconnect()
		run.expect(t, offline)
		run.svc.Connect(nil)
		run.expect(t, connecting)
		run.svc.Disconnect()
		run.expect(t, offline)
		time.Sleep(time.Minute)
		run.expect(t)
		if node.dialCount() != 1 {
			t.Fatalf("%d attempts", node.dialCount())
		}
	})
}

// The status tells of the disconnect also if Connect follows at once.
func TestDisconnectShowsBeforeConnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		run := startManual(t, node)
		run.expect(t, connecting, connected)
		run.svc.Disconnect()
		run.svc.Connect(nil)
		run.expect(t, offline, connecting, connected)
	})
}

// The attempt succeeds after Disconnect. Until that connection is closed,
// nothing may be written to it, also after Connect.
func TestNothingIsWrittenToALateConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		gate := make(chan struct{})
		node.dialGate, node.uninterruptible, node.closeTime = gate, true, 5*time.Second
		run := startManual(t, node)
		run.expect(t, connecting)
		run.svc.Disconnect()
		close(gate)
		synctest.Wait()
		run.svc.Connect(nil)
		expectNotConnected(t, <-sendAdmin(run.svc, rebootMessage()))
		node.expectWritten(t)
	})
}

// A message which was taken between two connections is not for the one which
// Connect makes after Disconnect.
func TestMQTTMessageDoesNotOutliveDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		run := startManual(t, node)
		synctest.Wait()
		node.set(func() { node.dialErr = errors.New("refused") })
		node.Drop()
		synctest.Wait()
		done := sendProxy(t.Context(), run.svc)
		synctest.Wait()
		run.svc.Disconnect()
		synctest.Wait()
		node.set(func() { node.dialErr = nil })
		run.svc.Connect(nil)
		expectNotConnected(t, <-done)
		node.expectWritten(t)
	})
}

func TestDisconnectResetsTheBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.dialErr = errors.New("refused")
		run := startManual(t, node)
		time.Sleep(10 * time.Second)
		run.svc.Disconnect()
		synctest.Wait()
		dials := node.dialCount()
		run.svc.Connect(nil)
		time.Sleep(initialRetryDelay)
		synctest.Wait()
		if got := node.dialCount() - dials; got != 2 {
			t.Fatalf("%d attempts in the first second", got)
		}
	})
}

// What runs beside the reader has to end before the next connection is made.
// Disconnect and Connect are answered meanwhile.
func TestNextAttemptWaitsForTheTasks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		ctx, cancel := context.WithCancel(t.Context())
		var hold atomic.Bool
		release := make(chan struct{})
		messageBus := &hookBus{MessageBus: bus.New(slog.New(slog.DiscardHandler))}
		messageBus.onTopic = func(topic string) {
			if topic == bus.TopicRawFrameOut && hold.CompareAndSwap(true, false) {
				<-release
			}
		}
		var statuses []string
		messageBus.onPublish = func(status busmsg.ConnectionStatus) {
			statuses = append(statuses, string(status.State)+" "+string(status.Paused))
		}
		svc := NewService(slog.New(slog.DiscardHandler), messageBus, node, newTestCodec(t))
		svc.Start(ctx)
		synctest.Wait()
		// The next frame which goes out is a heartbeat.
		hold.Store(true)
		time.Sleep(26 * time.Second)
		synctest.Wait()
		statuses = nil
		node.Drop()
		time.Sleep(time.Minute)
		synctest.Wait()
		svc.Disconnect()
		synctest.Wait()
		svc.Connect(nil)
		synctest.Wait()
		if hold.Load() || node.dialCount() != 1 {
			t.Fatalf("heartbeat held: %t, %d attempts", !hold.Load(), node.dialCount())
		}
		// Answered while the old task is still held.
		want := []string{"reconnecting ", "disconnected manual", "connecting "}
		if !slices.Equal(statuses, want) {
			t.Fatalf("statuses while held %q", statuses)
		}
		close(release)
		synctest.Wait()
		want = append(want, "connected ")
		if node.dialCount() != 2 || !slices.Equal(statuses, want) {
			t.Fatalf("%d attempts, statuses %q", node.dialCount(), statuses)
		}
		cancel()
		synctest.Wait()
		messageBus.Close()
		synctest.Wait()
	})
}

// A write which nothing ends must not keep a lost connection shown as
// established, and the next connection waits for it.
func TestLossWhileAWriteIsStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		run := startManual(t, node)
		run.expect(t, connecting, connected)
		stuck := make(chan struct{})
		node.set(func() { node.stuck = stuck })
		// It holds the node too, which the end of a connection waits for.
		text := run.svc.SendText("dm:!abcd0001", "hi", TextSendOptions{LocalNodeID: run.svc.LocalNodeID()})
		synctest.Wait()

		node.Drop()
		run.expect(t, "reconnecting demo_0001: connection dropped")
		// The write which is still running keeps others from starting.
		if err := <-sendAdmin(run.svc, rebootMessage()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("send behind the stuck write: %v", err)
		}
		time.Sleep(time.Minute)
		run.expect(t)
		if node.dialCount() != 1 {
			t.Fatalf("%d attempts while the old write runs", node.dialCount())
		}
		run.svc.Disconnect()
		run.expect(t, offline)
		run.svc.Connect(nil)
		run.expect(t, connecting)
		if node.dialCount() != 1 {
			t.Fatalf("%d attempts while the old write runs", node.dialCount())
		}

		node.set(func() { node.stuck = nil })
		close(stuck)
		run.expect(t, connected)
		if got := <-text; !errors.Is(got.Err, ErrWriteInterrupted) {
			t.Fatalf("stuck write: %v", got.Err)
		}
		node.expectWritten(t)
	})
}

// Settings saved after the next attempt has been announced show before it.
func TestSaveAfterTheAttemptIsAnnounced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.closeTime = 5 * time.Second
		run := startManual(t, node)
		run.expect(t, connecting, connected)
		run.svc.Disconnect()
		run.expect(t, offline)
		run.svc.Connect(nil)
		run.expect(t, connecting)
		node.set(func() { node.target = "192.0.2.10" })
		run.svc.RetryNow()
		time.Sleep(5 * time.Second)
		run.expect(t, "connecting 192.0.2.10", "connected 192.0.2.10")
	})
}

// Disconnect and Connect come between the success of an attempt and the start of
// its link. What Connect wants done is left, and the link takes no writes.
func TestConnectBeforeTheLinkStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.closeTime = 5 * time.Second
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := &hookBus{MessageBus: bus.New(slog.New(slog.DiscardHandler))}
		svc := NewService(slog.New(slog.DiscardHandler), messageBus, node, newTestCodec(t), WithChannelSync(&fakeSync{}))
		var preparedBefore []int
		once := false
		messageBus.onTopic = func(topic string) {
			// The first announcement comes right before the link starts.
			if topic == bus.TopicDownloadStatus && !once {
				once = true
				svc.Disconnect()
				svc.Connect(func() { preparedBefore = append(preparedBefore, node.dialCount()) })
			}
		}
		svc.Start(ctx)
		time.Sleep(time.Second)
		synctest.Wait()
		// The closing takes its time, and nothing may get out meanwhile.
		sent := sendAdmin(svc, rebootMessage())
		expectNotConnected(t, <-sent)
		node.expectWritten(t)
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(preparedBefore) != 1 || preparedBefore[0] != 1 || node.dialCount() != 2 {
			t.Fatalf("prepared before the attempts %v of %d", preparedBefore, node.dialCount())
		}
		cancel()
		time.Sleep(time.Minute)
		synctest.Wait()
		messageBus.Close()
		synctest.Wait()
	})
}

// A send while a lost connection is closing is refused for what it lacks, so
// that it can be retried.
func TestSendWhileALostConnectionCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.closeTime = 5 * time.Second
		sync := &fakeSync{}
		run := startManual(t, node, WithChannelSync(sync))
		run.expect(t, connecting, connected)
		id := run.svc.LocalNodeID()
		revision := run.svc.channels.revision.Load()
		if got := <-run.svc.SendText("channel:0", "hi", TextSendOptions{ChatRevision: revision}); got.Err != nil {
			t.Fatalf("send while connected: %v", got.Err)
		}
		node.set(func() { node.written = nil })
		node.Drop()
		synctest.Wait()
		got := <-run.svc.SendText("channel:0", "hi", TextSendOptions{ChatRevision: revision})
		if !errors.Is(got.Err, ErrChannelsUnknown) {
			t.Fatalf("channel message: %v", got.Err)
		}
		got = <-run.svc.SendText("dm:!abcd0001", "hi", TextSendOptions{LocalNodeID: id})
		if !errors.Is(got.Err, ErrNodeUnknown) {
			t.Fatalf("direct message: %v", got.Err)
		}
		node.expectWritten(t)
	})
}

func TestOfflineSendTellsOfTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		run := startManual(t, node, WithChannelSync(&fakeSync{}))
		run.expect(t, connecting, connected)
		id := run.svc.LocalNodeID()
		run.svc.Disconnect()
		run.expect(t, offline)
		for _, chatKey := range []string{"dm:!abcd0001", "channel:0"} {
			got := <-run.svc.SendText(chatKey, "hi", TextSendOptions{LocalNodeID: id})
			expectNotConnected(t, got.Err)
		}
	})
}

// A request whose connection has gone leaves the state of the download and of
// the channels alone.
func TestNothingChangesForAGoneConnection(t *testing.T) {
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	defer messageBus.Close()
	svc := NewService(slog.New(slog.DiscardHandler), messageBus, newLinkedNode(), newTestCodec(t))
	ticket := svc.ticket()
	svc.link.Store(&linkState{number: 1, dialing: true})

	if err := svc.sendWantConfig(t.Context()); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("want_config: %v", err)
	}
	if got := svc.download.requestCount(); got != 0 {
		t.Fatalf("%d downloads requested", got)
	}
	epoch := svc.channels.epoch.Load()
	if err := svc.invalidateChannels(t.Context(), ticket, "1"); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("channel write: %v", err)
	}
	if svc.channels.epoch.Load() != epoch || svc.download.needsFull() {
		t.Fatal("the channel list was given up")
	}
}
