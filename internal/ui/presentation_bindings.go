package ui

import (
	"sync"

	"fyne.io/fyne/v2"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

type presentationCallbackGate struct {
	mu               sync.Mutex
	pendingSchedules sync.WaitGroup
	runningCallbacks sync.WaitGroup
	active           bool
	schedule         func(func())
}

func newPresentationCallbackGate(schedule func(func())) *presentationCallbackGate {
	return &presentationCallbackGate{
		active:   true,
		schedule: schedule,
	}
}

func (g *presentationCallbackGate) Do(callback func()) {
	if g == nil || callback == nil || g.schedule == nil {
		return
	}
	g.mu.Lock()
	if !g.active {
		g.mu.Unlock()

		return
	}
	g.pendingSchedules.Add(1)
	g.mu.Unlock()
	defer g.pendingSchedules.Done()

	g.schedule(func() {
		g.mu.Lock()
		if !g.active {
			g.mu.Unlock()

			return
		}
		g.runningCallbacks.Add(1)
		g.mu.Unlock()

		defer g.runningCallbacks.Done()
		callback()
	})
}

func (g *presentationCallbackGate) Stop() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.active = false
	g.mu.Unlock()
	g.pendingSchedules.Wait()
	g.runningCallbacks.Wait()
}

func bindPresentationListeners(
	dep RuntimeDependencies,
	fyApp fyne.App,
	connStatusPresenter *connectionStatusPresenter,
	connectionPause *connectionPauseNotice,
	connectionProgress *connectionProgressStrip,
	sendGate *channelSendGate,
	updateIndicator *updateIndicator,
	refreshSidebar func(),
) (func(), func()) {
	callbackGate := newPresentationCallbackGate(fyne.Do)

	setStatus := func(status busmsg.ConnectionStatus) {
		if connStatusPresenter != nil {
			connStatusPresenter.Set(status, fyApp.Settings().ThemeVariant())
		}
		if connectionPause != nil {
			connectionPause.Update(status)
		}
		if connectionProgress != nil {
			connectionProgress.SetConnection(status)
		}
		sendGate.SetConnection(status)
	}
	// Events only tell that the download status has changed, so it is read here.
	refreshDownloadStatus := func() {
		download := currentDownloadStatus(dep)
		if connStatusPresenter != nil {
			connStatusPresenter.SetDownload(download, fyApp.Settings().ThemeVariant())
		}
		if connectionProgress != nil {
			connectionProgress.SetDownload(download)
		}
		sendGate.SetDownload(download)
	}

	appLogger.Debug("starting UI event listeners")
	stopUIListeners := startUIEventListeners(
		dep.Data.Bus,
		func(status busmsg.ConnectionStatus) {
			callbackGate.Do(func() { setStatus(status) })
		},
		func() {
			callbackGate.Do(func() {
				if connStatusPresenter != nil {
					connStatusPresenter.Refresh(fyApp.Settings().ThemeVariant())
				}
			})
		},
		func() {
			callbackGate.Do(refreshDownloadStatus)
		},
	)
	// Read only now that the listeners are subscribed, so no change is missed.
	if status, ok := currentConnStatus(dep); ok {
		setStatus(status)
	}
	refreshDownloadStatus()

	appLogger.Debug("starting update snapshot listener")
	stopUpdateSnapshots := startUpdateSnapshotListener(dep.Data.Bus, func(snapshot updates.Result) {
		callbackGate.Do(func() {
			if updateIndicator != nil {
				updateIndicator.ApplySnapshot(snapshot)
			}
			if refreshSidebar != nil {
				refreshSidebar()
			}
		})
	})

	return func() {
			callbackGate.Stop()
			stopUIListeners()
		}, func() {
			callbackGate.Stop()
			stopUpdateSnapshots()
		}
}
