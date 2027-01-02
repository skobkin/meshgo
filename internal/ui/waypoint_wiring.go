package ui

import (
	"sync/atomic"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
)

// followWaypoints calls onChange on the UI thread after the waypoints have
// changed. The UI lives as long as the app, so it is never stopped.
func followWaypoints(source WaypointAction, onChange func()) {
	if source == nil {
		return
	}
	go func() {
		for range source.Changes() {
			scheduleOnUI(onChange)
		}
	}()
}

// followWaypointNotices calls show on the UI thread for each notice.
func followWaypointNotices(messageBus bus.MessageBus, show func(meshapp.WaypointNotice)) {
	if messageBus == nil {
		return
	}
	var stopped atomic.Bool
	drainTopic(messageBus, bus.TopicWaypointNotice, &stopped, func(raw any) {
		if notice, ok := raw.(meshapp.WaypointNotice); ok {
			scheduleOnUI(func() { show(notice) })
		}
	})
}

// waypointChannelTitle names the channel of a waypoint, as the chat list does.
func waypointChannelTitle(store *domain.ChatStore) func(string) string {
	return func(chatKey string) string {
		if domain.IsRetiredKey(chatKey) {
			return "Removed channel"
		}

		return domain.ChatTitleByKey(store, chatKey)
	}
}
