package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
)

// waypointSendTimeout is how long a dialog waits for the node to take a
// waypoint.
const waypointSendTimeout = 30 * time.Second

// waypointUI is what the dialogs of waypoints need. Use it only on the UI
// thread.
type waypointUI struct {
	dep      RuntimeDependencies
	window   fyne.Window
	source   WaypointAction
	gate     *channelSendGate
	channels *domain.ChatStore
	local    func() string
	nodeName func(string) string
	runAsync func(func())
	runOnUI  func(func())

	// open are told when the waypoints change.
	open    map[int]func()
	openSeq int
}

func newWaypointUI(
	dep RuntimeDependencies,
	window fyne.Window,
	gate *channelSendGate,
	local func() string,
	nodeName func(string) string,
) *waypointUI {
	u := &waypointUI{
		dep: dep, window: window, source: dep.Actions.Waypoints, gate: gate,
		channels: dep.Data.ChatStore, local: local, nodeName: nodeName,
		runAsync: dep.UIHooks.RunAsync, runOnUI: dep.UIHooks.RunOnUI,
		open: make(map[int]func()),
	}
	if u.runAsync == nil {
		u.runAsync = func(fn func()) { go fn() }
	}
	if u.runOnUI == nil {
		u.runOnUI = fyne.Do
	}

	return u
}

// watch calls onChange after the waypoints or the send gate have changed.
func (u *waypointUI) watch(onChange func()) (stop func()) {
	u.openSeq++
	id := u.openSeq
	u.open[id] = onChange
	stopGate := u.gate.watch(onChange)

	return func() {
		delete(u.open, id)
		stopGate()
	}
}

func (u *waypointUI) changed() {
	for _, id := range slices.Sorted(maps.Keys(u.open)) {
		if fn := u.open[id]; fn != nil {
			fn()
		}
	}
}

// sendBlocked tells why nothing can be sent to a channel now.
func (u *waypointUI) sendBlocked() string {
	if u.gate == nil {
		return ""
	}

	return u.gate.channelReason()
}

func (u *waypointUI) localID() string {
	return localNodeIDValue(u.local)
}

func (u *waypointUI) name(nodeID string) string {
	if u.nodeName != nil {
		if name := waypointName(domain.Waypoint{Name: u.nodeName(nodeID)}); name != waypointUnnamed {
			return name
		}
	}

	return nodeID
}

// waypointSendState follows a send which a dialog has started.
type waypointSendState struct {
	busy bool
	// failure is the reason of the last attempt, and cooldown the seconds until
	// the next one.
	failure string
	// unsure is set where the packet may still go out, which has to stay known.
	unsure   bool
	cooldown int
	stop     func()
	// closed drops a result which comes after the dialog is gone.
	closed bool
}

// start runs send in the background. done is told whether it worked.
func (s *waypointSendState) start(
	u *waypointUI,
	send func(ctx context.Context) error,
	update func(),
	done func(),
) {
	s.busy, s.failure, s.unsure = true, "", false
	s.stopCooldown()
	update()
	u.runAsync(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waypointSendTimeout)
		defer cancel()
		err := send(ctx)
		u.runOnUI(func() {
			if s.closed {
				return
			}
			s.busy = false
			var wait *app.WaypointCooldownError
			switch {
			case err == nil:
				done()

				return
			case errors.As(err, &wait):
				s.cooldown = max(1, int(math.Ceil(wait.Remaining.Seconds())))
				s.tick(update)
			case errors.Is(err, app.ErrWaypointChannelRemoved):
				s.failure = "The channel of the waypoint was removed. Choose another one."
			case errors.Is(err, context.DeadlineExceeded):
				s.failure, s.unsure = "The node hasn't answered yet. The waypoint may still be sent.", true
			default:
				s.failure = sentence(err.Error())
			}
			appLogger.Info("waypoint not sent", "error", err)
			update()
		})
	})
}

func (s *waypointSendState) tick(update func()) {
	s.stop = startMapAgeTimer(time.Second, func() {
		s.cooldown--
		if s.cooldown > 0 {
			s.tick(update)
		}
		update()
	})
}

// text tells what the send is doing, or why it failed.
func (s *waypointSendState) text() string {
	switch {
	case s.busy:
		return "Sending..."
	case s.cooldown > 0:
		return fmt.Sprintf("The next waypoint can be sent in %d s.", s.cooldown)
	default:
		return s.failure
	}
}

// forgetRefusal drops the reason of a refused send, which is old news once
// something else blocks sending.
func (s *waypointSendState) forgetRefusal() {
	if !s.unsure {
		s.failure = ""
	}
}

func (s *waypointSendState) blocked() bool { return s.busy || s.cooldown > 0 }

func (s *waypointSendState) stopCooldown() {
	s.cooldown = 0
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}

func (s *waypointSendState) close() {
	s.closed = true
	s.stopCooldown()
}
