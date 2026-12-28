package radio

import (
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	announcedDownload = "download"
	announcedDrop     = "reconnecting"
)

// tapBus records the order of status events. It can hold up whoever announces a
// download status, as the bus does when a subscriber is slow.
type tapBus struct {
	bus.MessageBus

	mu     sync.Mutex
	events []string
	stuck  chan struct{}
}

func (b *tapBus) Publish(topic string, msg any) {
	var stuck chan struct{}
	b.mu.Lock()
	switch topic {
	case bus.TopicConnStatus:
		status, _ := msg.(busmsg.ConnectionStatus)
		b.events = append(b.events, string(status.State))
	case bus.TopicDownloadStatus:
		b.events = append(b.events, announcedDownload)
		stuck = b.stuck
	}
	b.mu.Unlock()
	if stuck != nil {
		<-stuck
	}
	b.MessageBus.Publish(topic, msg)
}

// take returns the events since the last call.
func (b *tapBus) take() []string {
	synctest.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.events
	b.events = nil

	return out
}

var (
	ready       = busmsg.DownloadStatus{ChannelsReady: true}
	awaitConfig = busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
)

func loading(stage busmsg.DownloadStage, received, total int) busmsg.DownloadStatus {
	return busmsg.DownloadStatus{Stage: stage, NodesReceived: received, NodesTotal: total}
}

// expectStatus checks the status, and that it tells the truth about whether a
// channel message is accepted. Only the readiness of a ready status counts.
func expectStatus(t *testing.T, run *syncRun, want busmsg.DownloadStatus) {
	t.Helper()
	synctest.Wait()
	got := run.svc.DownloadStatus()
	if got.ChannelsReady != want.ChannelsReady || (!want.ChannelsReady && got != want) {
		t.Fatalf("status %+v, want %+v", got, want)
	}
	err := run.send("channel:0", "hi", run.svc.channels.revision.Load())
	if (err == nil) != got.ChannelsReady {
		t.Fatalf("ready %t, but a channel message got %v", got.ChannelsReady, err)
	}
}

func expectAnnounced(t *testing.T, run *syncRun, times int) {
	t.Helper()
	got := run.bus.take()
	count := 0
	for _, event := range got {
		if event == announcedDownload {
			count++
		}
	}
	if count != times {
		t.Fatalf("announced %d times in %v, want %d", count, got, times)
	}
}

// downloadWithNodes is downloadAB with the node database around the channels, as
// firmware sends it.
func downloadWithNodes(node *fakeNode, id uint32) {
	node.sendMyInfo(3)
	node.sendNodeInfo(1)
	node.send(wireChannel(0, generated.Channel_PRIMARY, "A"))
	node.send(wireChannel(1, generated.Channel_SECONDARY, "B"))
	node.send(wireLoRa(generated.Config_LoRaConfig_LONG_FAST))
	node.sendNodeInfo(2)
	node.sendNodeInfo(3)
	node.sendConfigComplete(id)
}

func TestServiceReportsTheProgressOfADownload(t *testing.T) {
	tests := []struct {
		name  string
		total uint32
	}{
		{name: "with a node count", total: 3},
		{name: "without a node count"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				run := startSynced(t, node, &fakeSync{})
				synctest.Wait()
				total := int(tc.total)
				expectStatus(t, run, awaitConfig)
				run.bus.take()

				node.sendMyInfo(tc.total)
				expectStatus(t, run, loading(busmsg.DownloadStageConfig, 0, total))
				node.sendNodeInfo(1)
				expectStatus(t, run, loading(busmsg.DownloadStageConfig, 1, total))
				node.send(wireChannel(0, generated.Channel_PRIMARY, "A"))
				node.send(wireLoRa(generated.Config_LoRaConfig_LONG_FAST))
				expectStatus(t, run, loading(busmsg.DownloadStageConfig, 1, total))
				node.sendNodeInfo(2)
				expectStatus(t, run, loading(busmsg.DownloadStageNodes, 2, total))
				node.sendNodeInfo(3)
				expectStatus(t, run, loading(busmsg.DownloadStageNodes, 3, total))
				// One for each change which there is to see.
				changes := 3
				if total > 0 {
					changes++
				}
				expectAnnounced(t, run, changes)

				node.sendConfigComplete(node.sent()[0].id)
				expectStatus(t, run, ready)
				expectAnnounced(t, run, 1)
			})
		})
	}
}

func TestServiceRestartsTheProgressWithARepeatedDownload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		run := startSynced(t, node, &fakeSync{})
		node.sendMyInfo(3)
		node.sendNodeInfo(2)
		expectStatus(t, run, loading(busmsg.DownloadStageNodes, 1, 3))

		node.sendMyInfo(5)
		expectStatus(t, run, loading(busmsg.DownloadStageConfig, 0, 5))
	})
}

func TestServiceReportsNothingDuringABackgroundRefresh(t *testing.T) {
	tests := []struct {
		name   string
		answer func(*fakeNode, uint32)
		syncs  []error
	}{
		{name: "the same list", answer: downloadWithNodes},
		{name: "the same list fails to sync", answer: downloadWithNodes, syncs: []error{nil, errDatabaseLocked}},
		{
			name: "an incomplete list",
			answer: func(node *fakeNode, id uint32) {
				node.sendMyInfo(3)
				node.sendNodeInfo(2)
				node.sendConfigComplete(id)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				node.onWantConfig = downloadAB
				run := startSynced(t, node, &fakeSync{errs: tc.syncs})
				synctest.Wait()
				before := run.svc.DownloadStatus()
				run.bus.take()

				node.answer(tc.answer)
				run.svc.RequestFullConfig()
				synctest.Wait()
				expectStatus(t, run, ready)
				expectAnnounced(t, run, 0)
				if got := run.svc.DownloadStatus(); got != before {
					t.Fatalf("status changed from %+v to %+v", before, got)
				}
			})
		})
	}
}

func TestServiceReportsProgressAgainAfterAReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadWithNodes
		run := startSynced(t, node, &fakeSync{})
		expectStatus(t, run, ready)
		run.bus.take()

		node.answer(nil)
		node.reboot()
		expectStatus(t, run, awaitConfig)
		expectAnnounced(t, run, 1)

		// Only the config is asked for, so no other nodes arrive.
		node.sendMyInfo(3)
		node.sendNodeInfo(1)
		expectStatus(t, run, loading(busmsg.DownloadStageConfig, 1, 3))
		downloadAB(node, configOnlyWantConfigID)
		expectStatus(t, run, ready)
	})
}

func TestServiceReportsADropAfterTheConnectionStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		expectStatus(t, run, ready)
		run.bus.take()

		node.answer(nil)
		node.fail <- errors.New("cable pulled")
		expectStatus(t, run, awaitConfig)
		if got, want := run.bus.take(), []string{announcedDrop, announcedDownload}; !slices.Equal(got, want) {
			t.Fatalf("events %v, want %v", got, want)
		}

		node.answer(downloadAB)
		time.Sleep(2 * time.Second)
		expectStatus(t, run, ready)
	})
}

func TestServiceReportsChannelsAsUnknownAfterSetChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		expectStatus(t, run, ready)
		run.bus.take()

		id := setChannel(t, run)
		expectStatus(t, run, awaitConfig)
		expectAnnounced(t, run, 1)

		node.answer(nil)
		node.acknowledge(id)
		expectStatus(t, run, awaitConfig)
		node.answer(downloadAB)
		run.svc.RequestFullConfig()
		expectStatus(t, run, ready)
	})
}

// The report on a write makes a list which was taken for current outdated.
func TestServiceReportsChannelsAsUnknownWhenSetChannelIsProcessedLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		id := setChannel(t, run)
		run.svc.RequestFullConfig()
		expectStatus(t, run, ready)
		run.bus.take()

		node.answer(nil)
		node.acknowledge(id)
		expectStatus(t, run, awaitConfig)
		expectAnnounced(t, run, 1)
	})
}

// A list can be handed over after its epoch has passed. Readiness is about the
// current epoch, as the check of a channel message is.
func TestSyncDownloadIsNotReadyInALaterEpoch(t *testing.T) {
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	t.Cleanup(messageBus.Close)
	svc := NewService(slog.New(slog.DiscardHandler), messageBus, nil, nil, WithChannelSync(&fakeSync{}))
	list := &ChannelDownload{}
	epoch := svc.channels.epoch.Load()
	if !svc.syncDownload(t.Context(), list, epoch) || !svc.DownloadStatus().ChannelsReady {
		t.Fatalf("status after a sync: %+v", svc.DownloadStatus())
	}

	svc.newEpoch()
	if svc.syncDownload(t.Context(), list, epoch) {
		t.Fatal("a list of an earlier epoch was taken for current")
	}
	if got := svc.DownloadStatus(); got != awaitConfig {
		t.Fatalf("status %+v", got)
	}
	if err := svc.checkChannel(svc.channels.revision.Load()); !errors.Is(err, ErrChannelsUnknown) {
		t.Fatalf("channel check: %v", err)
	}
}

// set_channel waits for a running sync, and its new epoch is what counts after
// both are done.
func TestServiceIsNotReadyAfterASetChannelWhichWaitedForASync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		release := make(chan struct{})
		run := startSynced(t, node, &fakeSync{wait: release})
		synctest.Wait()

		done := make(chan error, 1)
		go func() {
			_, err := run.svc.SendAdmin(1, 0, false, setChannelMessage(), "")
			done <- err
		}()
		synctest.Wait()
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("set channel: %v", err)
		}
		expectStatus(t, run, awaitConfig)
	})
}

func TestServiceReportsThatAnIncompleteListWillBeAskedForAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		run := startSynced(t, node, &fakeSync{})
		node.sendMyInfo(0)
		node.send(wireChannel(0, generated.Channel_PRIMARY, "A"))
		synctest.Wait()
		run.bus.take()

		node.sendConfigComplete(node.sent()[0].id)
		expectStatus(t, run, loading(busmsg.DownloadStageRetry, 0, 0))
		expectAnnounced(t, run, 1)

		node.answer(downloadAB)
		time.Sleep(time.Minute)
		expectStatus(t, run, ready)
	})
}

func TestServiceReportsAFailingSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		run := startSynced(t, node, &fakeSync{errs: []error{errDatabaseLocked, errDatabaseLocked}})
		node.sendMyInfo(0)
		node.send(wireChannel(0, generated.Channel_PRIMARY, "A"))
		node.send(wireChannel(1, generated.Channel_SECONDARY, "B"))
		node.send(wireLoRa(generated.Config_LoRaConfig_LONG_FAST))
		synctest.Wait()
		run.bus.take()

		node.sendConfigComplete(node.sent()[0].id)
		expectStatus(t, run, loading(busmsg.DownloadStageRetry, 0, 0))
		expectAnnounced(t, run, 1)

		// The retry which a message asks for fails once more, then succeeds.
		node.sendText(0, "first")
		expectStatus(t, run, loading(busmsg.DownloadStageRetry, 0, 0))
		expectAnnounced(t, run, 0)
		time.Sleep(syncRetryWait)
		node.sendText(0, "second")
		expectStatus(t, run, ready)
		expectAnnounced(t, run, 1)
	})
}

func TestServiceReportsAChangedListWhichFailsToSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{errs: []error{nil, errDatabaseLocked}})
		expectStatus(t, run, ready)
		run.bus.take()

		node.answer(downloadBA)
		run.svc.RequestFullConfig()
		expectStatus(t, run, loading(busmsg.DownloadStageRetry, 0, 0))
		expectAnnounced(t, run, 1)
	})
}

// A node can send what it hears from the mesh and still leave a request for a
// download unanswered. Nothing is being loaded then.
func TestServiceReportsAnUnansweredRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		// Keeps the node from being silent.
		node.answersHeartbeats = true
		run := startSynced(t, node, &fakeSync{})
		expectStatus(t, run, awaitConfig)
		run.bus.take()

		time.Sleep(time.Minute)
		expectStatus(t, run, loading(busmsg.DownloadStageRetry, 0, 0))
		expectAnnounced(t, run, 1)
		if requests := len(node.sent()); requests != 2 {
			t.Fatalf("%d requests, want the first and its repeat", requests)
		}

		node.sendMyInfo(3)
		expectStatus(t, run, loading(busmsg.DownloadStageConfig, 0, 3))
		downloadAB(node, node.sent()[1].id)
		expectStatus(t, run, ready)
	})
}

func TestServiceStaysReadyWhileARefreshIsUnanswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		expectStatus(t, run, ready)
		run.bus.take()

		node.answer(nil)
		run.svc.RequestFullConfig()
		synctest.Wait()
		asked := len(node.sent())
		time.Sleep(time.Minute)
		expectStatus(t, run, ready)
		expectAnnounced(t, run, 0)
		if len(node.sent()) == asked {
			t.Fatal("the request was not repeated, so nothing was tested")
		}
	})
}

func TestServiceWithoutChannelSyncIsAlwaysReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadWithNodes
		run := startSynced(t, node, nil)
		expectStatus(t, run, ready)

		node.answer(nil)
		node.reboot()
		expectStatus(t, run, ready)
		setChannel(t, run)
		expectStatus(t, run, ready)
		node.fail <- errors.New("cable pulled")
		expectStatus(t, run, ready)
		expectAnnounced(t, run, 0)
	})
}

func TestNewServiceHasADownloadStatusWithoutABus(t *testing.T) {
	tests := []struct {
		name    string
		options []ServiceOption
		want    busmsg.DownloadStatus
	}{
		{name: "without channel sync", want: ready},
		{name: "with channel sync", options: []ServiceOption{WithChannelSync(&fakeSync{})}, want: awaitConfig},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewService(nil, nil, nil, nil, tc.options...)
			if got := svc.DownloadStatus(); got != tc.want {
				t.Fatalf("status %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDownloadStatusDoesNotWaitForTheRadio(t *testing.T) {
	svc := NewService(slog.New(slog.DiscardHandler), nil, nil, nil, WithChannelSync(&fakeSync{}))
	svc.progress.mu.Lock()
	defer svc.progress.mu.Unlock()

	if got := svc.DownloadStatus(); got != awaitConfig {
		t.Fatalf("status %+v", got)
	}
}

func TestServiceHoldsNoStatusLockWhileASubscriberIsSlow(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, node *fakeNode, run *syncRun)
		want   busmsg.DownloadStatus
	}{
		{name: "reboot", want: awaitConfig, change: func(_ *testing.T, node *fakeNode, _ *syncRun) { node.reboot() }},
		{
			name: "failed sync", want: loading(busmsg.DownloadStageRetry, 0, 0),
			change: func(_ *testing.T, node *fakeNode, run *syncRun) {
				node.answer(downloadBA)
				run.svc.RequestFullConfig()
			},
		},
		{name: "set channel", want: awaitConfig, change: func(t *testing.T, _ *fakeNode, run *syncRun) {
			go func() {
				if _, err := run.svc.SendAdmin(1, 0, false, setChannelMessage(), ""); err != nil {
					t.Errorf("set channel: %v", err)
				}
			}()
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				node.onWantConfig = downloadAB
				run := startSynced(t, node, &fakeSync{errs: []error{nil, errDatabaseLocked}})
				synctest.Wait()
				node.answer(nil)
				stuck := make(chan struct{})
				defer close(stuck)
				run.bus.mu.Lock()
				run.bus.stuck = stuck
				run.bus.mu.Unlock()

				tc.change(t, node, run)
				synctest.Wait()
				if got := run.svc.DownloadStatus(); got != tc.want {
					t.Fatalf("status %+v", got)
				}
				if !run.svc.progress.mu.TryLock() {
					t.Fatal("publishing with the status locked")
				}
				run.svc.progress.mu.Unlock()
				// Not lock(), which would hang the whole test run.
				select {
				case run.svc.channels.lock <- struct{}{}:
					run.svc.channels.lock.unlock()
				default:
					t.Fatal("publishing with the channel lock held")
				}
			})
		})
	}
}
