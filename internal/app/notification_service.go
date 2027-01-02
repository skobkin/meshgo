package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/notifications"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const (
	notificationTitleNodeDiscovered = "New node discovered"
	notificationTitleUpdatePrefix   = "Update available: "
	notificationCurrentVersionLabel = "Current version: "
	notificationTitleNodeWarning    = "Node warning"
	// The firmware repeats a warning for every packet which it affects.
	nodeWarningInterval = time.Hour
	// outageLimit is how long the node may be away before the user is told.
	outageLimit = time.Minute
)

// NotificationService listens to bus events and emits user-facing notifications.
type NotificationService struct {
	bus           bus.MessageBus
	chatStore     *domain.ChatStore
	nodeStore     *domain.NodeStore
	currentConfig func() config.AppConfig
	isForeground  func() bool
	sender        notifications.Sender
	logger        *slog.Logger

	updateMu            sync.Mutex
	lastNotifiedVersion string

	// The fields below are only used by the goroutine of Start.
	now             func() time.Time
	after           func(time.Duration) <-chan time.Time
	notifiedNotices map[notifiedNotice]time.Time

	connState busmsg.ConnectionState
	// connection is the one which was made last. It is empty where the next one is
	// news: before the first, after a disconnect and for another target.
	connection busmsg.ConnectionStatus
	// outage fires when the connection has been gone for outageLimit. It is nil
	// while that isn't measured.
	outage    <-chan time.Time
	outageErr string
	// outageTold is set once outage has fired, even if nothing was shown. The
	// clock is no help here, as it jumps when the computer sleeps.
	outageTold bool
}

// notifiedNotice is a node warning which the limit is counted for.
type notifiedNotice struct {
	identity uint64
	key      firmwareNoticeKey
}

type messageMeta struct {
	From string `json:"from"`
}

func NewNotificationService(
	messageBus bus.MessageBus,
	chatStore *domain.ChatStore,
	nodeStore *domain.NodeStore,
	currentConfig func() config.AppConfig,
	isForeground func() bool,
	sender notifications.Sender,
	logger *slog.Logger,
) *NotificationService {
	if logger == nil {
		logger = slog.Default().With("component", "app.notifications")
	}

	return &NotificationService{
		bus:           messageBus,
		chatStore:     chatStore,
		nodeStore:     nodeStore,
		currentConfig: currentConfig,
		isForeground:  isForeground,
		sender:        sender,
		logger:        logger,

		now:             time.Now,
		after:           time.After,
		notifiedNotices: make(map[notifiedNotice]time.Time),
	}
}

func (s *NotificationService) Start(ctx context.Context) {
	if s == nil || s.bus == nil || s.sender == nil {
		return
	}

	textSub := s.bus.Subscribe(bus.TopicTextMessage)
	nodeSub := s.bus.Subscribe(bus.TopicNodeDiscovered)
	connSub := s.bus.Subscribe(bus.TopicConnStatus)
	updateSub := s.bus.Subscribe(bus.TopicUpdateSnapshot)
	alertSub := s.bus.Subscribe(bus.TopicFirmwareAlerts)
	waypointSub := s.bus.Subscribe(bus.TopicWaypointAdded)

	go func() {
		defer s.bus.Unsubscribe(textSub, bus.TopicTextMessage)
		defer s.bus.Unsubscribe(nodeSub, bus.TopicNodeDiscovered)
		defer s.bus.Unsubscribe(connSub, bus.TopicConnStatus)
		defer s.bus.Unsubscribe(updateSub, bus.TopicUpdateSnapshot)
		defer s.bus.Unsubscribe(alertSub, bus.TopicFirmwareAlerts)
		defer s.bus.Unsubscribe(waypointSub, bus.TopicWaypointAdded)

		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-textSub:
				if !ok {
					return
				}
				msg, ok := raw.(domain.ChatMessage)
				if !ok {
					continue
				}
				s.handleIncomingMessage(msg)
			case raw, ok := <-nodeSub:
				if !ok {
					return
				}
				event, ok := raw.(domain.NodeDiscovered)
				if !ok {
					continue
				}
				s.handleNodeDiscovered(event)
			case raw, ok := <-connSub:
				if !ok {
					return
				}
				status, ok := raw.(busmsg.ConnectionStatus)
				if !ok {
					continue
				}
				s.handleConnectionStatus(status)
			case <-s.outage:
				s.handleOutage()
			case raw, ok := <-updateSub:
				if !ok {
					return
				}
				snapshot, ok := raw.(updates.Result)
				if !ok {
					continue
				}
				s.handleUpdateSnapshot(snapshot)
			case raw, ok := <-alertSub:
				if !ok {
					return
				}
				alert, ok := raw.(firmwareAlert)
				if !ok {
					continue
				}
				s.handleFirmwareAlert(alert)
			case raw, ok := <-waypointSub:
				if !ok {
					return
				}
				added, ok := raw.(domain.WaypointAdded)
				if !ok {
					continue
				}
				s.handleWaypointAdded(added)
			}
		}
	}()
}

func (s *NotificationService) handleIncomingMessage(msg domain.ChatMessage) {
	prefs := s.notificationPrefs()
	if msg.Direction != domain.MessageDirectionIn {
		return
	}
	// Told about by handleWaypointAdded, which has its own switch.
	if _, ok := domain.WaypointIDFromMeta(msg.MetaJSON); ok {
		return
	}
	if !s.shouldNotify(prefs, prefs.Events.IncomingMessage) {
		return
	}
	s.notifyMessage(msg)
}

func (s *NotificationService) handleWaypointAdded(added domain.WaypointAdded) {
	prefs := s.notificationPrefs()
	if !s.shouldNotify(prefs, prefs.Events.Waypoints) {
		return
	}
	s.notifyMessage(added.Message)
}

// notifyMessage names the chat of msg and who has sent it.
func (s *NotificationService) notifyMessage(msg domain.ChatMessage) {
	senderName := s.senderNameForMessage(msg)
	if senderName == "" {
		senderName = "unknown"
	}
	body := strings.TrimSpace(msg.Body)
	if body == "" {
		body = "(empty)"
	}

	titlePrefix := "#"
	titleSubject := s.chatTitle(msg)
	if chatTypeForNotification(msg.ChatKey) == domain.ChatTypeDM {
		titlePrefix = "@"
		titleSubject = senderName
	}
	if titleSubject == "" {
		titleSubject = strings.TrimSpace(msg.ChatKey)
	}
	if titleSubject == "" {
		titleSubject = "unknown"
	}

	s.send(notifications.Payload{
		Title:   titlePrefix + titleSubject,
		Content: fmt.Sprintf("%s: %s", senderName, body),
	})
}

func (s *NotificationService) handleNodeDiscovered(event domain.NodeDiscovered) {
	prefs := s.notificationPrefs()
	if !s.shouldNotify(prefs, prefs.Events.NodeDiscovered) {
		return
	}

	content := nodeDiscoveredContent(event)
	if content == "" {
		return
	}
	s.send(notifications.Payload{
		Title:   notificationTitleNodeDiscovered,
		Content: content,
	})
}

// handleConnectionStatus tells about a new connection, about one which is gone
// for longer than outageLimit and comes back, and about a stop which needs the
// user. A short drop is not told about.
func (s *NotificationService) handleConnectionStatus(status busmsg.ConnectionStatus) {
	if status.State == "" {
		return
	}
	previous := s.connState
	s.connState = status.State
	sameTarget := status.TransportName == s.connection.TransportName && status.Target == s.connection.Target

	switch status.State {
	case busmsg.ConnectionStateConnected:
		news := s.connection.State == "" || !sameTarget || s.outageTold
		s.forgetConnection()
		s.connection = status
		if news {
			s.notifyConnection(status, string(status.State), "")
		}
	case busmsg.ConnectionStateDisconnected:
		s.forgetConnection()
		// The user knows what they have just done, and a node which isn't set up
		// isn't lost.
		quiet := status.Paused == busmsg.ConnectionPauseManual || status.Paused == busmsg.ConnectionPauseNotConfigured
		if previous != status.State && !quiet {
			s.notifyConnection(status, string(status.State), status.Err)
		}
	default:
		switch {
		case s.connection.State == "":
			// A node which was never reached isn't lost.
		case !sameTarget:
			s.forgetConnection()
		case previous == busmsg.ConnectionStateConnected:
			s.outageErr = status.Err
			s.outage = s.after(outageLimit)
		case status.Err != "":
			s.outageErr = status.Err
		}
	}
}

// forgetConnection also stops measuring an outage.
func (s *NotificationService) forgetConnection() {
	s.connection = busmsg.ConnectionStatus{}
	s.outage, s.outageTold = nil, false
}

// handleOutage is called when outage fires.
func (s *NotificationService) handleOutage() {
	s.outage, s.outageTold = nil, true
	s.notifyConnection(s.connection, "connection lost", s.outageErr)
}

// notifyConnection checks the settings and the foreground at the moment of the
// call.
func (s *NotificationService) notifyConnection(status busmsg.ConnectionStatus, event, errText string) {
	prefs := s.notificationPrefs()
	if !s.shouldNotify(prefs, prefs.Events.ConnectionStatus) {
		return
	}

	transport := notificationTransportName(status.TransportName)
	if transport == "" {
		transport = "Unknown"
	}
	details := strings.TrimSpace(status.Target)
	if details == "" {
		details = "No connection details"
	}
	if errText = strings.TrimSpace(errText); errText != "" {
		details = fmt.Sprintf("%s (error: %s)", details, errText)
	}

	s.send(notifications.Payload{
		Title:   fmt.Sprintf("%s - %s", transport, event),
		Content: details,
	})
}

func (s *NotificationService) handleUpdateSnapshot(snapshot updates.Result) {
	prefs := s.notificationPrefs()
	if snapshot.Status != updates.StatusUpdateAvailable || snapshot.Latest == nil {
		return
	}
	if !s.shouldNotify(prefs, prefs.Events.UpdateAvailable) {
		return
	}

	latestVersion := strings.TrimSpace(snapshot.Latest.Version)
	if latestVersion == "" {
		return
	}

	s.updateMu.Lock()
	if s.lastNotifiedVersion == latestVersion {
		s.updateMu.Unlock()

		return
	}
	s.lastNotifiedVersion = latestVersion
	s.updateMu.Unlock()

	currentVersion := strings.TrimSpace(snapshot.CurrentVersion)
	if currentVersion == "" {
		currentVersion = "unknown"
	}
	s.send(notifications.Payload{
		Title:   notificationTitleUpdatePrefix + latestVersion,
		Content: notificationCurrentVersionLabel + currentVersion,
	})
}

// handleFirmwareAlert shows key problems and the duty cycle limit. Other
// warnings of the node are only shown in the app. The alerts come from
// FirmwareNoticeCollector, which knows the node they belong to.
func (s *NotificationService) handleFirmwareAlert(alert firmwareAlert) {
	prefs := s.notificationPrefs()
	if !s.shouldNotify(prefs, prefs.Events.NodeWarnings) {
		return
	}

	now := s.now()
	for notice, at := range s.notifiedNotices {
		if now.Sub(at) >= nodeWarningInterval {
			delete(s.notifiedNotices, notice)
		}
	}
	notice := notifiedNotice{identity: alert.identity, key: alert.key}
	if _, ok := s.notifiedNotices[notice]; ok {
		return
	}
	// Only what is sent counts: one kept back above must not silence the next.
	s.notifiedNotices[notice] = now

	s.send(notifications.Payload{Title: notificationTitleNodeWarning, Content: alert.text})
}

func (s *NotificationService) shouldNotify(prefs config.NotificationConfig, kindEnabled bool) bool {
	if !kindEnabled {
		return false
	}
	if prefs.NotifyWhenFocused {
		return true
	}
	if s.isForeground == nil {
		return true
	}

	return !s.isForeground()
}

func (s *NotificationService) notificationPrefs() config.NotificationConfig {
	cfg := config.Default()
	if s.currentConfig != nil {
		cfg = s.currentConfig()
		cfg.FillMissingDefaults()
	}

	return cfg.UI.Notifications
}

func (s *NotificationService) senderNameForMessage(msg domain.ChatMessage) string {
	meta, ok := parseMessageMeta(msg.MetaJSON)
	if ok {
		if nodeID := domain.NormalizeNodeID(meta.From); nodeID != "" {
			return domain.NodeDisplayNameByID(s.nodeStore, nodeID)
		}
	}
	if nodeID := domain.NormalizeNodeID(domain.NodeIDFromDMChatKey(msg.ChatKey)); nodeID != "" {
		return domain.NodeDisplayNameByID(s.nodeStore, nodeID)
	}

	return ""
}

// chatTitle names the chat which msg is filed under, which is another one than
// its key says if the channels have moved since.
func (s *NotificationService) chatTitle(msg domain.ChatMessage) string {
	if s.chatStore == nil {
		return domain.ChatTitleByKey(nil, msg.ChatKey)
	}
	key, title := s.chatStore.ResolveChatKey(msg.ChatKey, msg.ChatRevision)
	if title := strings.TrimSpace(title); title != "" {
		return title
	}

	return domain.ChatTitleByKey(s.chatStore, key)
}

func (s *NotificationService) send(notification notifications.Payload) {
	title := strings.TrimSpace(notification.Title)
	content := strings.TrimSpace(notification.Content)
	if title == "" && content == "" {
		return
	}
	s.logger.Debug("sending notification", "title", title)
	s.sender.Send(notifications.Payload{
		Title:   title,
		Content: content,
	})
}

func parseMessageMeta(raw string) (messageMeta, bool) {
	if strings.TrimSpace(raw) == "" {
		return messageMeta{}, false
	}
	var meta messageMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return messageMeta{}, false
	}

	return meta, true
}

func chatTypeForNotification(chatKey string) domain.ChatType {
	return domain.ChatTypeForKey(chatKey)
}

func nodeDiscoveredContent(event domain.NodeDiscovered) string {
	nodeID := strings.TrimSpace(event.NodeID)
	if nodeID == "" {
		nodeID = strings.TrimSpace(event.Node.NodeID)
	}
	if nodeID == "" {
		nodeID = "unknown"
	}

	node := event.Node
	node.NodeID = nodeID

	return domain.NodeTaggedName(node)
}

func notificationTransportName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "ip":
		return "IP"
	case "serial":
		return "Serial"
	case "bluetooth":
		return "Bluetooth LE"
	default:
		return strings.TrimSpace(name)
	}
}
