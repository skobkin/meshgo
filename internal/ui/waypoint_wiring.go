package ui

import "github.com/skobkin/meshgo/internal/domain"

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

// waypointChannelTitle names the channel of a waypoint, as the chat list does.
func waypointChannelTitle(store *domain.ChatStore) func(string) string {
	return func(chatKey string) string {
		if domain.IsRetiredKey(chatKey) {
			return "Removed channel"
		}

		return domain.ChatTitleByKey(store, chatKey)
	}
}
