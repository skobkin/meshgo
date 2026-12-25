package radio

import (
	"sync"
	"sync/atomic"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// downloadProgress keeps the DownloadStatus. Changes take the mutex, while reads
// take a snapshot, so that the UI never waits for the radio. A change is not an
// announcement: the caller makes that without any lock of this type.
type downloadProgress struct {
	mu      sync.Mutex
	current atomic.Pointer[busmsg.DownloadStatus]
}

func (p *downloadProgress) snapshot() busmsg.DownloadStatus {
	if current := p.current.Load(); current != nil {
		return *current
	}

	return busmsg.DownloadStatus{}
}

// update applies change and reports whether that has made a difference.
func (p *downloadProgress) update(change func(status *busmsg.DownloadStatus)) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	previous := p.snapshot()
	next := previous
	change(&next)
	if next == previous {
		return false
	}
	p.current.Store(&next)

	return true
}

// restart forgets everything, because the channels are unknown.
func (p *downloadProgress) restart() bool {
	return p.update(func(status *busmsg.DownloadStatus) {
		*status = busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
	})
}

// apply follows the frames of a download. Those which come while the channels
// are known belong to a refresh, which the user doesn't wait for.
func (p *downloadProgress) apply(decoded DecodedFrame) bool {
	if decoded.DownloadStart == nil && decoded.NodeInfo == NodeInfoOwnerNone {
		return false
	}

	return p.update(func(status *busmsg.DownloadStatus) {
		if status.ChannelsReady {
			return
		}
		if start := decoded.DownloadStart; start != nil {
			*status = busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig, NodesTotal: start.NodesTotal}
		}
		if decoded.NodeInfo != NodeInfoOwnerNone {
			status.NodesReceived++
		}
		// The node's own entry comes before the channels, the others after them.
		if decoded.NodeInfo == NodeInfoOwnerOther {
			status.Stage = busmsg.DownloadStageNodes
		}
	})
}

// retry tells that a download was of no use, unless the channels are still known.
func (p *downloadProgress) retry() bool {
	return p.update(func(status *busmsg.DownloadStatus) {
		if !status.ChannelsReady {
			status.Stage = busmsg.DownloadStageRetry
		}
	})
}

func (p *downloadProgress) setReady(ready bool) bool {
	return p.update(func(status *busmsg.DownloadStatus) {
		// Channels which were known are only lost here to a list which could not
		// be applied.
		if status.ChannelsReady && !ready {
			status.Stage = busmsg.DownloadStageRetry
		}
		status.ChannelsReady = ready
	})
}

// DownloadStatus returns the current state of the download which makes the
// channels known. bus.TopicDownloadStatus tells when to read it again.
func (s *Service) DownloadStatus() busmsg.DownloadStatus {
	// Without it no message is refused. It is set before the service is used.
	if s.channels.sync == nil {
		return busmsg.DownloadStatus{ChannelsReady: true}
	}

	return s.progress.snapshot()
}

// announceDownload tells that DownloadStatus has changed. The bus blocks while a
// subscriber is slow.
func (s *Service) announceDownload() {
	if s.channels.sync == nil {
		return
	}
	s.bus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
}
