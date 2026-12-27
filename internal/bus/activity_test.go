package bus

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

type activityRun struct {
	activity Activity
	bus      *PubSubBus
	events   Subscription
	cancel   context.CancelFunc
	started  time.Time
}

// startActivity must be called in a synctest bubble. Nothing reads the events
// until the test does.
func startActivity(t *testing.T) *activityRun {
	t.Helper()
	run := &activityRun{bus: New(slog.New(slog.DiscardHandler)), started: time.Now()}
	run.events = run.bus.Subscribe(TopicPacketActivity)
	ctx, cancel := context.WithCancel(t.Context())
	run.cancel = cancel
	run.activity.Start(ctx, run.bus)
	t.Cleanup(func() {
		cancel()
		run.bus.Unsubscribe(run.events)
		for range run.events {
		}
		run.bus.Close()
		synctest.Wait()
	})

	return run
}

type seenActivity struct {
	kind busmsg.ActivityKind
	at   time.Duration // of the event, since the start
}

// take returns the events which have been published by now.
func (r *activityRun) take(t *testing.T) []seenActivity {
	t.Helper()
	var seen []seenActivity
	for {
		synctest.Wait()
		select {
		case raw := <-r.events:
			event, ok := raw.(busmsg.PacketActivity)
			if !ok {
				t.Fatalf("got %T", raw)
			}
			seen = append(seen, seenActivity{event.Kind, event.At.Sub(r.started)})
		default:
			return seen
		}
	}
}

func (r *activityRun) expect(t *testing.T, want ...seenActivity) {
	t.Helper()
	if got := r.take(t); !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

func TestActivityPublishesAtOnceThenMerges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startActivity(t)
		run.activity.Signal(busmsg.ActivityNodeData)
		run.expect(t, seenActivity{busmsg.ActivityNodeData, 0})

		time.Sleep(10 * time.Millisecond)
		run.activity.Signal(busmsg.ActivityNodeData)
		time.Sleep(10 * time.Millisecond)
		run.activity.Signal(busmsg.ActivityNodeData)
		time.Sleep(29 * time.Millisecond)
		run.expect(t) // 49 ms after the first
		time.Sleep(time.Millisecond)
		// One for both, with the time of the later one.
		run.expect(t, seenActivity{busmsg.ActivityNodeData, 20 * time.Millisecond})

		time.Sleep(time.Hour)
		run.expect(t)
		// The first after a pause goes at once again.
		run.activity.Signal(busmsg.ActivityNodeData)
		run.expect(t, seenActivity{busmsg.ActivityNodeData, time.Hour + 50*time.Millisecond})
	})
}

func TestActivityKindsDontHoldEachOtherUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startActivity(t)
		run.activity.Signal(busmsg.ActivityNodeData)
		run.expect(t, seenActivity{busmsg.ActivityNodeData, 0})
		time.Sleep(10 * time.Millisecond)
		run.activity.Signal(busmsg.ActivityNodeData)
		run.expect(t)
		// Another kind goes while one is held back.
		run.activity.Signal(busmsg.ActivityBrokerData)
		run.expect(t, seenActivity{busmsg.ActivityBrokerData, 10 * time.Millisecond})
		run.activity.Signal(busmsg.ActivityNodeDownload)
		run.expect(t, seenActivity{busmsg.ActivityNodeDownload, 10 * time.Millisecond})
		run.activity.Signal(busmsg.ActivityBrokerData)

		time.Sleep(40 * time.Millisecond)
		run.expect(t, seenActivity{busmsg.ActivityNodeData, 10 * time.Millisecond})
		time.Sleep(10 * time.Millisecond)
		run.expect(t, seenActivity{busmsg.ActivityBrokerData, 10 * time.Millisecond})
	})
}

func TestActivityUnderABurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startActivity(t)
		for range 100_000 {
			run.activity.Signal(busmsg.ActivityNodeData)
		}
		time.Sleep(time.Millisecond)
		run.activity.Signal(busmsg.ActivityNodeData)
		time.Sleep(time.Second)
		// The first and the last, however many there were.
		run.expect(t,
			seenActivity{busmsg.ActivityNodeData, 0},
			seenActivity{busmsg.ActivityNodeData, time.Millisecond},
		)
	})
}

func TestActivitySignalDoesNotAllocate(t *testing.T) {
	var activity Activity
	activity.wake = make(chan struct{}, 1)
	if allocs := testing.AllocsPerRun(100, func() {
		activity.pending = activityTimes{}
		activity.Signal(busmsg.ActivityNodeData)
		activity.Signal(busmsg.ActivityNodeData)
	}); allocs != 0 {
		t.Fatalf("%v allocations", allocs)
	}
}

func TestActivityNeverWaitsForTheBus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startActivity(t)
		// Enough to fill the bus until it blocks who publishes.
		for range 1000 {
			run.activity.Signal(busmsg.ActivityNodeData)
			time.Sleep(activityInterval)
		}
		synctest.Wait()
		for range 100_000 {
			run.activity.Signal(busmsg.ActivityNodeData)
		}
		last := time.Since(run.started)

		events := run.take(t)
		if len(events) > 300 {
			t.Fatalf("%d events were kept", len(events))
		}
		if got := events[len(events)-1].at; got != last {
			t.Fatalf("the last event is from %v, want %v", got, last)
		}
	})
}

func TestActivityEndsWithItsContext(t *testing.T) {
	for name, blocked := range map[string]bool{"idle": false, "bus blocked": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startActivity(t)
				if blocked {
					for range 1000 {
						run.activity.Signal(busmsg.ActivityNodeData)
						time.Sleep(activityInterval)
					}
				}
				run.cancel()
				run.take(t)
				run.activity.Signal(busmsg.ActivityBrokerData)
				time.Sleep(time.Second)
				run.expect(t)
				// A goroutine which is left over fails the bubble.
			})
		})
	}
}

func TestActivityDropsAHeldEventAtShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startActivity(t)
		run.activity.Signal(busmsg.ActivityNodeData)
		run.take(t)
		run.activity.Signal(busmsg.ActivityNodeData)
		run.cancel()
		time.Sleep(time.Second)
		run.expect(t)
	})
}

func TestActivityWithoutStartOrBus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var idle, busless Activity
		busless.Start(t.Context(), nil)
		for _, activity := range []*Activity{&idle, &busless} {
			activity.Signal(busmsg.ActivityNodeData)
			if activity.pending != (activityTimes{}) {
				t.Fatal("an event is kept")
			}
		}
		// What came before Start stays dropped.
		messageBus := New(slog.New(slog.DiscardHandler))
		events := messageBus.Subscribe(TopicPacketActivity)
		ctx, cancel := context.WithCancel(t.Context())
		idle.Start(ctx, messageBus)
		time.Sleep(time.Second)
		if len(events) != 0 {
			t.Fatal("an old event was published")
		}
		cancel()
		synctest.Wait()
		messageBus.Close()
	})
}
