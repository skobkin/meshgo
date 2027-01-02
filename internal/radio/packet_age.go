package radio

import (
	"time"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	// backlogAge is how old a packet may be and still be live: rx_time has whole
	// seconds, and it is the node's clock.
	backlogAge = time.Minute
	// backlogWindow is how long after a download the node may still be handing
	// over what it has kept while the app was away.
	backlogWindow = 30 * time.Second
)

// isBacklog reports whether the node has kept the packet while the app was away.
//
// Such packets follow the download, mixed with live ones, so only their rx_time
// tells them apart. Ages are only looked at until backlogWindow after it, or a
// node with a wrong clock would never have a live packet again.
func (c *MeshtasticCodec) isBacklog(packet *generated.MeshPacket, now time.Time) bool {
	rxTime := packet.GetRxTime()
	if rxTime < minWallClock || now.Sub(time.Unix(int64(rxTime), 0)) <= backlogAge {
		return false
	}
	downloaded := c.downloadedAt.Load()

	return downloaded == 0 || now.Sub(time.Unix(0, downloaded)) <= backlogWindow
}
