package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	saveWarningMaxRunes = 200
	saveWarningMaxCount = 4
)

// SaveReport collects what the node has to say while settings are saved. A save
// may succeed although the node has corrected or rejected a part of it.
type SaveReport struct {
	mu       sync.Mutex
	warnings []string
	skipped  []NodeProfileSkip
}

type saveReportKey struct{}

// WithSaveReport returns a context which makes a save collect the node's
// warnings into the report.
func WithSaveReport(ctx context.Context) (context.Context, *SaveReport) {
	report := &SaveReport{}

	return context.WithValue(ctx, saveReportKey{}, report), report
}

// Warnings returns the texts in the order of their arrival. They come from the
// node, so they are only fit to be shown as plain text.
func (r *SaveReport) Warnings() []string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.warnings)
}

// Skipped returns what a profile export or import has left out.
func (r *SaveReport) Skipped() []NodeProfileSkip {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.skipped)
}

// ReportSkipped notes left out sections in the report of ctx, if it has one.
func ReportSkipped(ctx context.Context, skipped ...NodeProfileSkip) {
	r, ok := ctx.Value(saveReportKey{}).(*SaveReport)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.skipped = append(r.skipped, skipped...)
}

// cleanNodeText makes a text from the node fit to be shown: a single line of
// printable characters, cut after maxRunes.
func cleanNodeText(text string, maxRunes int) string {
	text = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(text, ""), func(c rune) bool {
		return unicode.IsSpace(c) || !unicode.IsPrint(c)
	}), " ")
	if utf8.RuneCountInString(text) > maxRunes {
		text = string([]rune(text)[:maxRunes]) + "…"
	}

	return text
}

func (r *SaveReport) add(text string) {
	text = cleanNodeText(text, saveWarningMaxRunes)

	r.mu.Lock()
	defer r.mu.Unlock()
	if text == "" || len(r.warnings) >= saveWarningMaxCount || slices.Contains(r.warnings, text) {
		return
	}
	r.warnings = append(r.warnings, text)
}

// localNodeResolver is an adminSender which knows the former numbers of the node
// which it is connected to. It forgets them when the connection is lost.
type localNodeResolver interface {
	// ResolveLocalNode returns the current number for a former one, and any
	// other number as it is.
	ResolveLocalNode(num uint32) uint32
}

// errLinkLost ends an operation whose connection is gone.
var errLinkLost = errors.New("connection changed")

// nodeLink follows the node which one operation talks to. Firmware 2.8 can change
// its own number while it is being configured, and then it no longer answers to
// the old one. The link is good for one connection only, so that a change never
// leads to another device.
type nodeLink struct {
	service *NodeSettingsService
	num     uint32
	// remoteVia is the connected node on the way to a remote target.
	remoteVia string
	// reload asks for the channels once the operation is over.
	reload bool
	// lost is why the connection is gone.
	lost error
	// requests are the IDs of the messages sent through the link.
	requests []uint32

	conn bus.Subscription
	// local is nil unless the target is the local node.
	local bus.Subscription
	// notices and report are nil unless warnings are wanted.
	notices bus.Subscription
	report  *SaveReport
}

// openLink must be followed by close.
func (s *NodeSettingsService) openLink(ctx context.Context, target NodeSettingsTarget, nodeNum uint32) *nodeLink {
	link := &nodeLink{service: s, num: nodeNum, conn: s.bus.Subscribe(bus.TopicConnStatus)}
	if target.IsLocal {
		// Listening starts first, so that no change is missed in between.
		link.local = s.bus.Subscribe(bus.TopicLocalNode)
		if resolver, ok := s.radio.(localNodeResolver); ok {
			link.num = resolver.ResolveLocalNode(nodeNum)
		}
	} else {
		link.remoteVia = target.LocalNodeID
	}
	if report, ok := ctx.Value(saveReportKey{}).(*SaveReport); ok {
		link.report = report
		link.notices = s.bus.Subscribe(bus.TopicClientNotification)
	}

	return link
}

// localNodeID is the node which the messages of the link have to leave through.
func (l *nodeLink) localNodeID() string {
	if l.local != nil {
		return formatNodeID(l.num)
	}

	return l.remoteVia
}

func (l *nodeLink) close() {
	// What has arrived with the last answer still counts.
	_ = l.update()
	l.service.bus.Unsubscribe(l.conn, bus.TopicConnStatus)
	if l.local != nil {
		l.service.bus.Unsubscribe(l.local, bus.TopicLocalNode)
	}
	if l.notices != nil {
		l.service.bus.Unsubscribe(l.notices, bus.TopicClientNotification)
	}
}

// update takes what has arrived, without waiting.
func (l *nodeLink) update() error {
	l.drainNotices()
	for {
		if err := l.drainConn(); err != nil {
			return err
		}
		select {
		case raw, ok := <-l.local:
			if ok {
				if err := l.takeLocal(raw); err != nil {
					return err
				}

				continue
			}
		default:
		}

		return nil
	}
}

func (l *nodeLink) drainNotices() {
	for {
		select {
		case raw, ok := <-l.notices:
			if ok {
				l.noteNotice(raw)

				continue
			}
		default:
		}

		return
	}
}

// drainConn takes the connection statuses. Once the connection is lost, nothing
// which follows belongs to the link.
func (l *nodeLink) drainConn() error {
	for l.lost == nil {
		select {
		case raw, ok := <-l.conn:
			if ok {
				_ = l.noteConn(raw)

				continue
			}
		default:
		}

		break
	}

	return l.lost
}

func (l *nodeLink) noteConn(raw any) error {
	status, ok := raw.(busmsg.ConnectionStatus)
	if ok && status.State != busmsg.ConnectionStateConnected && l.lost == nil {
		l.lost = fmt.Errorf("%w to %s", errLinkLost, status.State)
	}

	return l.lost
}

// takeLocal applies a number change, unless the connection was lost before it.
func (l *nodeLink) takeLocal(raw any) error {
	if err := l.drainConn(); err != nil {
		return err
	}
	node, ok := raw.(busmsg.LocalNodeInfo)
	if ok && node.PreviousNum == l.num {
		l.service.logger.Info("node number has changed", "old", l.num, "new", node.NodeNum)
		l.num = node.NodeNum
	}

	return nil
}

func (l *nodeLink) noteNotice(raw any) {
	notification, ok := raw.(busmsg.ClientNotification)
	if !ok || notification.Level < generated.LogRecord_WARNING {
		return
	}
	// A warning which names a message of another operation isn't about this one.
	if notification.ReplyID != 0 && !slices.Contains(l.requests, notification.ReplyID) {
		return
	}
	l.report.add(notification.Message)
}
