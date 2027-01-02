package app

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/projections"
	"github.com/skobkin/meshgo/internal/radio"
)

const (
	// waypointExpiryCheck bounds the wait for the next expiry, as a timer
	// doesn't count the time which the computer sleeps.
	waypointExpiryCheck = time.Minute
	// waypointSendInterval is the least time between two waypoint packets which
	// the firmware accepts from its client.
	waypointSendInterval = 10 * time.Second
	// waypointAnswerAge is how long the answer of the mesh to a change is waited
	// for.
	waypointAnswerAge = 10 * time.Minute
)

// ErrWaypointChannelRemoved refuses to send to a channel which the node doesn't
// have anymore.
var ErrWaypointChannelRemoved = errors.New("the channel of the waypoint was removed")

// WaypointCooldownError is returned when a waypoint is sent too soon after the
// last one.
type WaypointCooldownError struct {
	Remaining time.Duration
}

func (e *WaypointCooldownError) Error() string {
	return fmt.Sprintf("the next waypoint can be sent in %s", max(e.Remaining, time.Second).Round(time.Second))
}

// WaypointNotice tells that an edit or a deletion which was sent has not reached
// the others for sure. It is published on bus.TopicWaypointNotice.
type WaypointNotice struct {
	// Waypoint is the one as sent, or the deleted one.
	Waypoint domain.Waypoint
	Deletion bool
	// Unconfirmed tells that nobody was heard repeating it, although somebody
	// may have got it. Otherwise it was refused.
	Unconfirmed bool
	Reason      string
}

type waypointRadio interface {
	SendWaypoint(waypoint domain.WaypointPacket, opts radio.WaypointSendOptions) <-chan radio.SendResult
	LocalNodeID() string
}

// WaypointService keeps the waypoints of the mesh, and sends the own ones.
type WaypointService struct {
	logger *slog.Logger
	bus    bus.MessageBus
	store  *domain.WaypointStore
	repo   domain.WaypointRepository
	queue  projections.WriteQueue
	chats  *domain.ChatStore
	radio  waypointRadio

	// mu keeps a change of the store and its write together, so that the writes
	// are queued in the order of the changes. It also guards the fields below.
	mu sync.Mutex
	// deleted has the waypoints which an own deletion is on the way for.
	deleted map[uint32]domain.Waypoint
	// pending are the sent changes which the mesh has not answered, by packet ID.
	pending map[string]pendingWaypointChange
	// early has the failures which came before their change was known.
	early *domain.StatusBuffer
	// clears counts the calls of Reset.
	clears atomic.Uint64
	// Packets which were received before resetAt belong to what was cleared.
	resetAt time.Time

	sendMu   sync.Mutex
	sending  bool
	lastSent time.Time

	// Publishing from the loop which reads the bus could deadlock it, so events
	// wait here for a goroutine of their own.
	outMu sync.Mutex
	out   []busEvent
	wake  chan struct{}
}

type busEvent struct {
	topic string
	event any
}

type pendingWaypointChange struct {
	notice WaypointNotice
	// direct is set for a change sent to one node, where "sent" only means that
	// somebody relays it.
	direct bool
	at     time.Time
}

func NewWaypointService(
	logger *slog.Logger,
	messageBus bus.MessageBus,
	store *domain.WaypointStore,
	repo domain.WaypointRepository,
	queue projections.WriteQueue,
	chats *domain.ChatStore,
	sender waypointRadio,
) *WaypointService {
	return &WaypointService{
		logger:  logger,
		bus:     messageBus,
		store:   store,
		repo:    repo,
		queue:   queue,
		chats:   chats,
		radio:   sender,
		deleted: make(map[uint32]domain.Waypoint),
		pending: make(map[string]pendingWaypointChange),
		early:   domain.NewStatusBuffer(time.Now),
		wake:    make(chan struct{}, 1),
	}
}

// LoadWaypoints fills the store with what was saved and drops what has expired
// since.
func LoadWaypoints(ctx context.Context, store *domain.WaypointStore, repo domain.WaypointRepository) error {
	items, err := repo.List(ctx)
	if err != nil {
		return fmt.Errorf("load waypoints from db: %w", err)
	}
	store.Load(items)
	for _, id := range store.Expire(time.Now()) {
		if err := repo.Delete(ctx, id); err != nil {
			return fmt.Errorf("remove expired waypoint: %w", err)
		}
	}

	return nil
}

// Start takes waypoints from the bus and removes those which expire. It has
// subscribed when it returns.
func (s *WaypointService) Start(ctx context.Context) {
	// One subscription, so that a status doesn't overtake more than it does on
	// the bus already.
	sub := s.bus.Subscribe(bus.TopicWaypoint, bus.TopicMessageStatus)
	go s.publishEvents(ctx)

	go func() {
		defer s.bus.Unsubscribe(sub, bus.TopicWaypoint, bus.TopicMessageStatus)
		for {
			var expiry <-chan time.Time
			if next, ok := s.store.NextExpiry(); ok {
				expiry = time.After(min(max(time.Until(next), 0), waypointExpiryCheck))
			}
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-sub:
				if !ok {
					return
				}
				switch event := raw.(type) {
				case domain.WaypointPacket:
					s.handlePacket(event)
				case domain.MessageStatusUpdate:
					s.handleStatus(event)
				}
			case <-expiry:
				s.expire()
			}
		}
	}()
}

// Reset forgets all waypoints after their table was emptied, also the ones which
// were received before and are still on their way. It has to be called on the
// writer queue, so that no write can come in between: what was taken before is
// not written afterwards.
func (s *WaypointService) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears.Add(1)
	s.resetAt = time.Now()
	s.store.Reset()
	// The chat lines of what is gone.
	s.outMu.Lock()
	s.out = nil
	s.outMu.Unlock()
}

// List returns the waypoints, the one changed longest ago first, each with the
// chat key which its channel has now.
func (s *WaypointService) List() []domain.Waypoint {
	out := s.store.Snapshot()
	for i := range out {
		out[i] = s.resolve(out[i])
	}

	return out
}

func (s *WaypointService) Get(id uint32) (domain.Waypoint, bool) {
	waypoint, ok := s.store.Get(id)
	if !ok {
		return domain.Waypoint{}, false
	}

	return s.resolve(waypoint), true
}

// Changes has a value after the waypoints have changed, for one reader.
func (s *WaypointService) Changes() <-chan struct{} {
	return s.store.Changes()
}

// Save sends a new waypoint, or a new version of the one with the draft's ID,
// and returns it as sent. The store has it a moment later. Limits are told by
// the errors of domain.WaypointDraft.Validate, and a node which can't take a
// waypoint yet by a *WaypointCooldownError.
//
// If ctx ends first, the waypoint may still go out.
func (s *WaypointService) Save(ctx context.Context, draft domain.WaypointDraft) (domain.Waypoint, error) {
	now := time.Now()
	checked := draft
	// A received waypoint may expire later than a new one may. An edit which
	// leaves that time alone is fine.
	if stored, ok := s.store.Get(draft.ID); ok && stored.Expire.After(now) && stored.Expire.Equal(draft.Expire) {
		checked.Expire = time.Time{}
	}
	if err := checked.Validate(now); err != nil {
		return domain.Waypoint{}, err
	}
	from, err := s.sendingNode(draft.LocalNodeID)
	if err != nil {
		return domain.Waypoint{}, err
	}

	latitude, longitude := draft.Latitude, draft.Longitude
	packet := domain.WaypointPacket{
		ID: draft.ID, From: from, Latitude: &latitude, Longitude: &longitude,
		Name: draft.Name, Description: draft.Description, Icon: draft.Icon,
		ChatKey: draft.ChatKey, ChatRevision: draft.ChatRevision,
	}
	if !draft.Expire.IsZero() {
		packet.Expire = uint32(draft.Expire.Unix()) // #nosec G115 -- checked by Validate, or a stored time, which came as a uint32.
	}
	if draft.Locked {
		packet.LockedTo = from
	}
	edit := draft.ID != 0
	if edit {
		stored, err := s.editable(draft.ID, from)
		if err != nil {
			return domain.Waypoint{}, err
		}
		packet.Payload = stored.Payload
		if packet.ChatKey == "" {
			packet.ChatKey, packet.ChatRevision = stored.ChatKey, stored.ChatRevision
		}
	} else {
		if packet.ID, err = s.newID(); err != nil {
			return domain.Waypoint{}, err
		}
		if packet.ChatKey == "" {
			packet.ChatKey, packet.ChatRevision = domain.ChatKeyForChannel(0), s.chats.Revision()
		}
	}

	sent, err := s.send(ctx, packet, radio.WaypointSendOptions{Edit: edit})
	if err != nil {
		return domain.Waypoint{}, err
	}
	// As a new one, which the sent packet is to the rules.
	waypoint, _ := domain.ApplyWaypoint(nil, sent, now)

	return s.resolve(waypoint), nil
}

// Delete removes a waypoint here, or with forEveryone asks the mesh to do so too
// and removes it once that is sent.
func (s *WaypointService) Delete(ctx context.Context, id uint32, forEveryone bool) error {
	if !forEveryone {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.store.Remove(id) {
			return domain.ErrWaypointNotFound
		}
		s.remove(id)

		return nil
	}

	from, err := s.sendingNode("")
	if err != nil {
		return err
	}
	stored, err := s.editable(id, from)
	if err != nil {
		return err
	}
	latitude, longitude := stored.Latitude, stored.Longitude
	// A full copy, as the other apps send.
	packet := domain.WaypointPacket{
		ID: id, From: from, LockedTo: stored.LockedTo, Latitude: &latitude, Longitude: &longitude,
		Name: stored.Name, Description: stored.Description, Icon: stored.Icon,
		// 1 asks for the deletion.
		Expire: 1, Payload: stored.Payload,
		ChatKey: stored.ChatKey, ChatRevision: stored.ChatRevision,
	}
	// Before the send, as the packet can come back from the radio service first.
	s.mu.Lock()
	s.deleted[id] = stored
	s.mu.Unlock()
	if _, err := s.send(ctx, packet, radio.WaypointSendOptions{Edit: true}); err != nil {
		// With an ended ctx it may still go out.
		if ctx.Err() == nil {
			s.mu.Lock()
			delete(s.deleted, id)
			s.mu.Unlock()
		}

		return err
	}

	return nil
}

func (s *WaypointService) sendingNode(wanted string) (string, error) {
	from := cmp.Or(domain.NormalizeNodeID(wanted), domain.NormalizeNodeID(s.radio.LocalNodeID()))
	if from == "" {
		return "", radio.ErrNodeUnknown
	}

	return from, nil
}

// editable returns the stored waypoint, with its current chat key, if from may
// change it for everyone.
func (s *WaypointService) editable(id uint32, from string) (domain.Waypoint, error) {
	stored, ok := s.Get(id)
	switch {
	case !ok:
		return domain.Waypoint{}, domain.ErrWaypointNotFound
	case !stored.EditableBy(from):
		return domain.Waypoint{}, domain.ErrWaypointLocked
	}

	return stored, nil
}

func (s *WaypointService) newID() (uint32, error) {
	var raw [4]byte
	for {
		if _, err := rand.Read(raw[:]); err != nil {
			return 0, fmt.Errorf("make waypoint id: %w", err)
		}
		id := binary.BigEndian.Uint32(raw[:])
		if _, taken := s.store.Get(id); !taken && id != 0 {
			return id, nil
		}
	}
}

// send passes the packet to the radio service, one at a time and not more often
// than the firmware accepts.
func (s *WaypointService) send(
	ctx context.Context,
	packet domain.WaypointPacket,
	opts radio.WaypointSendOptions,
) (domain.WaypointPacket, error) {
	if domain.IsRetiredKey(packet.ChatKey) {
		return domain.WaypointPacket{}, ErrWaypointChannelRemoved
	}
	s.sendMu.Lock()
	var remaining time.Duration
	switch {
	case s.sending:
		remaining = waypointSendInterval
	case !s.lastSent.IsZero():
		remaining = waypointSendInterval - time.Since(s.lastSent)
	}
	if remaining > 0 {
		s.sendMu.Unlock()

		return domain.WaypointPacket{}, &WaypointCooldownError{Remaining: remaining}
	}
	s.sending = true
	s.sendMu.Unlock()

	result := s.radio.SendWaypoint(packet, opts)
	done := make(chan radio.SendResult, 1)
	// Also counted if the caller gives up, as the write goes on.
	go func() {
		res := <-result
		s.sendMu.Lock()
		s.sending = false
		if res.Err == nil {
			s.lastSent = time.Now()
		}
		s.sendMu.Unlock()
		done <- res
	}()
	select {
	case res := <-done:
		return res.Waypoint, res.Err
	case <-ctx.Done():
		return domain.WaypointPacket{}, ctx.Err()
	}
}

func (s *WaypointService) resolve(waypoint domain.Waypoint) domain.Waypoint {
	waypoint.ChatKey, waypoint.ChatRevision = s.chats.CurrentChatKey(waypoint.ChatKey, waypoint.ChatRevision)

	return waypoint
}

func (s *WaypointService) handlePacket(packet domain.WaypointPacket) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !packet.ReceivedAt.IsZero() && !packet.ReceivedAt.After(s.resetAt) {
		return
	}
	waypoint, outcome := s.store.Apply(packet, time.Now())
	switch outcome {
	case domain.WaypointCreated, domain.WaypointUpdated:
		s.save(waypoint)
	case domain.WaypointDeleted:
		s.remove(waypoint.ID)
	case domain.WaypointRejected:
		s.logger.Debug("waypoint ignored", "waypoint_id", packet.ID, "from", packet.From, "expire", packet.Expire)
	}
	// A replay from the node's cache is no news, and an edit of the own app has
	// its line already, also if the waypoint was removed here meanwhile.
	if outcome == domain.WaypointCreated && !packet.Replayed && !packet.Edit {
		s.announce(waypoint, packet)
	}
	// A new version gets through where the first may not have.
	if packet.Own && packet.Edit && (outcome == domain.WaypointCreated || outcome == domain.WaypointUpdated) {
		s.replaceFailedLine(waypoint, packet)
	}
	if packet.Own && packet.Edit {
		s.awaitAnswer(waypoint, outcome, packet)
	}
}

// announce makes the chat line of a new waypoint, and the event for the
// notification if it is somebody else's.
func (s *WaypointService) announce(waypoint domain.Waypoint, packet domain.WaypointPacket) {
	message := domain.ChatMessage{
		DeviceMessageID: packet.DeviceMessageID,
		ChatKey:         packet.ChatKey,
		ChatRevision:    packet.ChatRevision,
		Direction:       domain.MessageDirectionIn,
		Body:            domain.WaypointChatBody(waypoint),
		Status:          domain.MessageStatusSent,
		At:              packet.At,
		MetaJSON:        domain.WithWaypointID(packet.MetaJSON, waypoint.ID),
	}
	if packet.Own {
		message.Direction = domain.MessageDirectionOut
		if packet.WantAck {
			message.Status = domain.MessageStatusPending
		}
	}
	s.publish(bus.TopicTextMessage, message)
	if !packet.Own {
		s.publish(bus.TopicWaypointAdded, domain.WaypointAdded{Waypoint: s.resolve(waypoint), Message: message})
	}
}

// replaceFailedLine has the sent packet take over the line of the waypoint, if
// that one has failed, as a resent text does. The line stays in its chat, also
// if the new version went to another channel.
func (s *WaypointService) replaceFailedLine(waypoint domain.Waypoint, packet domain.WaypointPacket) {
	line, ok := s.chats.OwnWaypointLine(waypoint.ID)
	if !ok || line.Status != domain.MessageStatusFailed {
		return
	}
	status := domain.MessageStatusSent
	if packet.WantAck {
		status = domain.MessageStatusPending
	}
	s.publish(bus.TopicTextMessage, domain.ChatMessage{
		DeviceMessageID:         packet.DeviceMessageID,
		ReplacesDeviceMessageID: line.DeviceMessageID,
		ChatKey:                 line.ChatKey,
		ChatRevision:            line.ChatRevision,
		Direction:               domain.MessageDirectionOut,
		Body:                    domain.WaypointChatBody(waypoint),
		Status:                  status,
		At:                      packet.At,
		MetaJSON:                domain.WithWaypointID(packet.MetaJSON, waypoint.ID),
	})
}

// awaitAnswer remembers a sent edit or deletion until the mesh has answered. It
// must be called with mu held.
func (s *WaypointService) awaitAnswer(waypoint domain.Waypoint, outcome domain.WaypointOutcome, packet domain.WaypointPacket) {
	now := time.Now()
	for id, change := range s.pending {
		if now.Sub(change.at) > waypointAnswerAge {
			delete(s.pending, id)
		}
	}
	notice := WaypointNotice{Waypoint: waypoint, Deletion: packet.Expire == 1}
	if notice.Deletion {
		// The store has it no longer, if it was removed here meanwhile.
		if deleted, ok := s.deleted[packet.ID]; ok && outcome != domain.WaypointDeleted {
			notice.Waypoint = deleted
		}
		delete(s.deleted, packet.ID)
	}
	if notice.Waypoint.ID == 0 || packet.DeviceMessageID == "" {
		return
	}
	s.pending[packet.DeviceMessageID] = pendingWaypointChange{
		notice: notice, direct: domain.IsDMKey(packet.ChatKey), at: now,
	}

	// The node can have answered before this packet was taken from the bus.
	probe := domain.ChatMessage{
		DeviceMessageID: packet.DeviceMessageID,
		Direction:       domain.MessageDirectionOut,
		Status:          domain.MessageStatusPending,
	}
	s.early.Apply(&probe)
	s.early.Forget(packet.DeviceMessageID)
	if probe.Status == domain.MessageStatusFailed {
		s.report(packet.DeviceMessageID, probe.StatusReason)
	}
}

func (s *WaypointService) handleStatus(update domain.MessageStatusUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()

	change, ok := s.pending[update.DeviceMessageID]
	if !ok {
		if update.Status == domain.MessageStatusFailed {
			s.early.Put(update)
		}

		return
	}
	switch update.Status {
	case domain.MessageStatusFailed:
		s.report(update.DeviceMessageID, update.Reason)
	case domain.MessageStatusSent:
		if !change.direct {
			delete(s.pending, update.DeviceMessageID)
		}
	case domain.MessageStatusAcked:
		delete(s.pending, update.DeviceMessageID)
	case domain.MessageStatusPending:
	}
}

// report must be called with mu held.
func (s *WaypointService) report(packetID, reason string) {
	notice := s.pending[packetID].notice
	delete(s.pending, packetID)
	notice.Reason = reason
	switch reason {
	// Only the sign of life is missing.
	case "MAX_RETRANSMIT", "TIMEOUT", "NO_RESPONSE":
		notice.Unconfirmed = true
	}
	notice.Waypoint = s.resolve(notice.Waypoint)
	s.logger.Info("waypoint change not confirmed", "waypoint_id", notice.Waypoint.ID,
		"deletion", notice.Deletion, "reason", reason)
	s.publish(bus.TopicWaypointNotice, notice)
}

func (s *WaypointService) publish(topic string, event any) {
	s.outMu.Lock()
	s.out = append(s.out, busEvent{topic: topic, event: event})
	s.outMu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *WaypointService) publishEvents(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		}
		s.outMu.Lock()
		events := slices.Clone(s.out)
		s.out = s.out[:0]
		s.outMu.Unlock()
		for _, event := range events {
			// The bus may be closed once ctx has ended.
			if ctx.Err() != nil {
				return
			}
			s.bus.Publish(event.topic, event.event)
		}
	}
}

func (s *WaypointService) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, id := range s.store.Expire(time.Now()) {
		s.logger.Debug("waypoint expired", "waypoint_id", id)
		s.remove(id)
	}
}

// save must be called with mu held.
func (s *WaypointService) save(waypoint domain.Waypoint) {
	clears := s.clears.Load()
	s.queue.Enqueue("upsert_waypoint", func(ctx context.Context) error {
		// The store has dropped it since, so the table must not get it back.
		if s.clears.Load() != clears {
			return nil
		}
		// Resolved on the writer, where the channels are moved too: the waypoint
		// may have been waiting since before a move.
		stored := waypoint
		stored.ChatKey, _ = s.chats.ResolveChatKey(waypoint.ChatKey, waypoint.ChatRevision)

		return s.repo.Upsert(ctx, stored)
	})
}

// remove must be called with mu held.
func (s *WaypointService) remove(id uint32) {
	s.queue.Enqueue("delete_waypoint", func(ctx context.Context) error {
		return s.repo.Delete(ctx, id)
	})
}
