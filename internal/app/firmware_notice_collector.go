package app

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const (
	firmwareNoticesMax = 20
	// The duty cycle warning comes for every blocked packet, so it stays read
	// for this long after the user has seen it.
	dutyCycleReadFor = time.Hour
)

// FirmwareNoticesChanged tells that the collector has other notices. It carries
// no value, because events may be merged or arrive late.
type FirmwareNoticesChanged struct{}

// FirmwareNotice is a notification of the connected node.
type FirmwareNotice struct {
	// Seq grows with every notification, repeats included. It tells what has
	// been seen.
	Seq uint64
	// Text comes from the node, so it is only fit to be shown as plain text.
	Text string
	// Time is that of the latest repeat.
	Time   time.Time
	Count  int
	Unread bool

	key  firmwareNoticeKey
	kind firmwareNoticeKind
	// firstSeq is the Seq of the arrival which made the entry. Repeats keep it.
	firstSeq uint64
}

// firmwareAlert is a notification which may be worth a system notification.
type firmwareAlert struct {
	// node tells the notifications of one node from those of the next.
	node uint64
	key  firmwareNoticeKey
	text string
}

// FirmwareNoticeCollector keeps the latest notifications of the connected node.
// They are kept across reconnects and dropped when another node connects.
type FirmwareNoticeCollector struct {
	changes chan struct{}
	now     func() time.Time

	mu sync.Mutex
	// notices are ordered by their latest arrival, the oldest first.
	notices  []FirmwareNotice
	seq      uint64
	nodeNum  uint32
	deviceID []byte
	// identified is set once the node of the connection has told who it is.
	// Until then its notifications wait in pending.
	identified bool
	pending    []FirmwareNotice
	// node counts the nodes which have been connected one after another.
	node uint64
	// dutyReadAt is when the user has last seen the duty cycle warning.
	dutyReadAt time.Time
	// alerts wait to be published, which begins once released is set.
	alerts   []firmwareAlert
	released bool
}

func NewFirmwareNoticeCollector() *FirmwareNoticeCollector {
	return &FirmwareNoticeCollector{changes: make(chan struct{}, 1), now: time.Now}
}

// Notices returns the notifications, the newest first. bus.TopicFirmwareNotices
// tells when to read them again. A nil collector has none.
func (c *FirmwareNoticeCollector) Notices() []FirmwareNotice {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	out := slices.Clone(c.notices)
	slices.Reverse(out)

	return out
}

// MarkRead marks what has arrived up to the given Seq as read.
func (c *FirmwareNoticeCollector) MarkRead(upTo uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	changed := false
	for i := range c.notices {
		notice := &c.notices[i]
		seen := notice.Seq <= upTo
		if notice.kind == firmwareNoticeDutyCycle && notice.firstSeq <= upTo {
			seen, c.dutyReadAt = true, c.now()
		}
		if seen && notice.Unread {
			notice.Unread, changed = false, true
		}
	}
	if changed {
		c.announce()
	}
}

// Clear drops the entries which were there at the given Seq, also those which
// have repeated since. What the user hasn't seen stays.
func (c *FirmwareNoticeCollector) Clear(upTo uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	n := len(c.notices)
	c.notices = slices.DeleteFunc(c.notices, func(notice FirmwareNotice) bool { return notice.firstSeq <= upTo })
	if len(c.notices) != n {
		c.announce()
	}
}

// Start follows the bus. It has subscribed when it returns.
func (c *FirmwareNoticeCollector) Start(ctx context.Context, messageBus bus.MessageBus) {
	// One subscription keeps the order of publishing. A notification which is
	// still queued when a connection drops is so taken before the drop, and
	// never goes to the node of the next one.
	sub := messageBus.Subscribe(bus.TopicRadioFrom, bus.TopicConnStatus)
	// Publishing from the handler below could deadlock the bus, see NodeStore.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-c.changes:
				if ctx.Err() != nil {
					return
				}
				// Unlike the changes, alerts can't be merged.
				for _, alert := range c.takeAlerts() {
					messageBus.Publish(bus.TopicFirmwareAlerts, alert)
				}
				messageBus.Publish(bus.TopicFirmwareNotices, FirmwareNoticesChanged{})
			}
		}
	}()
	go func() {
		defer messageBus.Unsubscribe(sub, bus.TopicRadioFrom, bus.TopicConnStatus)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-sub:
				if !ok {
					return
				}
				switch message := raw.(type) {
				case radio.DecodedFrame:
					c.handleFrame(message)
				case busmsg.ConnectionStatus:
					c.handleConn(message)
				}
			}
		}
	}()
}

// ReleaseAlerts lets the alerts out. The radio starts before the notification
// service, so call it once that one has subscribed. Until then they are kept.
func (c *FirmwareNoticeCollector) ReleaseAlerts() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.released = true
	if len(c.alerts) > 0 {
		c.announce()
	}
}

func (c *FirmwareNoticeCollector) takeAlerts() []firmwareAlert {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.released {
		return nil
	}
	alerts := c.alerts
	c.alerts = nil

	return alerts
}

func (c *FirmwareNoticeCollector) handleConn(status busmsg.ConnectionStatus) {
	if status.State == busmsg.ConnectionStateConnected {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The next connection may be to another node. Whose the waiting ones are
	// will never be known.
	c.identified, c.pending = false, nil
}

func (c *FirmwareNoticeCollector) handleFrame(frame radio.DecodedFrame) {
	if frame.MyInfo == nil && frame.ClientNotification == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if info := frame.MyInfo; info != nil && info.NodeNum != 0 {
		var previousNum uint32
		if frame.LocalNode != nil {
			previousNum = frame.LocalNode.PreviousNum
		}
		c.handleMyInfo(*info, previousNum)
	}
	if frame.ClientNotification != nil {
		c.note(*frame.ClientNotification)
	}
}

// handleMyInfo tells the node apart as NodeCapabilitiesTracker does.
func (c *FirmwareNoticeCollector) handleMyInfo(info radio.MyInfo, previousNum uint32) {
	same := info.NodeNum == c.nodeNum || (previousNum != 0 && previousNum == c.nodeNum)
	if len(c.deviceID) > 0 && len(info.DeviceID) > 0 {
		same = bytes.Equal(c.deviceID, info.DeviceID)
	}
	if !same {
		c.node++
		c.deviceID, c.dutyReadAt = nil, time.Time{}
		if len(c.notices) > 0 {
			c.notices = nil
			c.announce()
		}
	}
	c.nodeNum = info.NodeNum
	if len(info.DeviceID) > 0 {
		c.deviceID = bytes.Clone(info.DeviceID)
	}
	c.identified = true
	for _, notice := range c.pending {
		c.add(notice)
	}
	c.pending = nil
}

func (c *FirmwareNoticeCollector) note(notification busmsg.ClientNotification) {
	classified, ok := classifyFirmwareNotice(notification)
	if !ok {
		return
	}
	notice := FirmwareNotice{
		Text: classified.text, Time: firmwareNoticeTime(notification.Time, c.now()),
		key: classified.key, kind: classified.kind,
	}
	if c.identified {
		c.add(notice)

		return
	}
	c.pending = trimNotices(append(c.pending, notice))
}

// add takes a notice, merging it with an earlier one of its kind. The lock is held.
func (c *FirmwareNoticeCollector) add(notice FirmwareNotice) {
	c.seq++
	notice.Seq, notice.firstSeq, notice.Count = c.seq, c.seq, 1
	notice.Unread = notice.kind != firmwareNoticeDutyCycle || c.now().Sub(c.dutyReadAt) >= dutyCycleReadFor
	if i := slices.IndexFunc(c.notices, func(n FirmwareNotice) bool { return n.key == notice.key }); i >= 0 {
		old := c.notices[i]
		notice.firstSeq, notice.Count = old.firstSeq, old.Count+1
		notice.Unread = notice.Unread || old.Unread
		c.notices = slices.Delete(c.notices, i, i+1)
	}
	c.notices = trimNotices(append(c.notices, notice))
	if notice.kind != firmwareNoticeOther {
		alert := firmwareAlert{node: c.node, key: notice.key, text: notice.Text}
		// The duty cycle warning can come many times before the release.
		c.alerts = slices.DeleteFunc(c.alerts, func(a firmwareAlert) bool { return a.node == alert.node && a.key == alert.key })
		c.alerts = append(c.alerts, alert)
	}
	c.announce()
}

// trimNotices keeps the limit. Key problems go last, as they come only once.
func trimNotices(notices []FirmwareNotice) []FirmwareNotice {
	for len(notices) > firmwareNoticesMax {
		i := slices.IndexFunc(notices, func(n FirmwareNotice) bool { return n.kind != firmwareNoticeKeyProblem })
		i = max(i, 0)
		notices = slices.Delete(notices, i, i+1)
	}

	return notices
}

func (c *FirmwareNoticeCollector) announce() {
	select {
	case c.changes <- struct{}{}:
	default:
	}
}
