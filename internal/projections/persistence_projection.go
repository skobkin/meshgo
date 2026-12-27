package projections

import (
	"context"
	"strconv"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// WriteQueue serializes persistence writes from async domain events.
type WriteQueue interface {
	Enqueue(name string, fn func(context.Context) error)
}

// HistoryLimitsProvider returns current node history caps.
type HistoryLimitsProvider interface {
	PositionHistoryLimit() int
	TelemetryHistoryLimit() int
	IdentityHistoryLimit() int
}

// ChatKeyResolver tells where the history of a chat key is now.
type ChatKeyResolver interface {
	ResolveChatKey(key string, revision uint64) (string, string)
}

// StartPersistenceProjection writes what is published on the bus to the database.
// A nil keys leaves every message under the chat key it was published with.
func StartPersistenceProjection(
	ctx context.Context,
	b bus.MessageBus,
	queue WriteQueue,
	coreRepo domain.NodeCoreRepository,
	positionRepo domain.NodePositionRepository,
	telemetryRepo domain.NodeTelemetryRepository,
	historyLimits HistoryLimitsProvider,
	chatRepo domain.ChatRepository,
	msgRepo domain.MessageRepository,
	keys ChatKeyResolver,
	tracerouteRepo domain.TracerouteRepository,
) {
	coreSub := b.Subscribe(bus.TopicNodeCore)
	positionSub := b.Subscribe(bus.TopicNodePosition)
	telemetrySub := b.Subscribe(bus.TopicNodeTelemetry)
	// One subscription, so that the writer gets statuses and messages in the
	// order they were published, as the chat store does.
	messageSub := b.Subscribe(bus.TopicTextMessage, bus.TopicMessageStatus)
	var tracerouteSub bus.Subscription
	if tracerouteRepo != nil {
		tracerouteSub = b.Subscribe(bus.TopicTracerouteUpdate)
	}

	go func() {
		defer b.Unsubscribe(coreSub, bus.TopicNodeCore)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-coreSub:
				if !ok {
					return
				}
				update, ok := raw.(domain.NodeCoreUpdate)
				if !ok {
					continue
				}
				copyUpdate := update
				queue.Enqueue("upsert_node_core", func(writeCtx context.Context) error {
					limit := 0
					if historyLimits != nil {
						limit = historyLimits.IdentityHistoryLimit()
					}

					return coreRepo.Upsert(writeCtx, copyUpdate, limit)
				})
			}
		}
	}()

	go func() {
		defer b.Unsubscribe(positionSub, bus.TopicNodePosition)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-positionSub:
				if !ok {
					return
				}
				update, ok := raw.(domain.NodePositionUpdate)
				if !ok {
					continue
				}
				copyUpdate := update
				queue.Enqueue("upsert_node_position", func(writeCtx context.Context) error {
					limit := 0
					if historyLimits != nil {
						limit = historyLimits.PositionHistoryLimit()
					}

					return positionRepo.Upsert(writeCtx, copyUpdate, limit)
				})
			}
		}
	}()

	go func() {
		defer b.Unsubscribe(telemetrySub, bus.TopicNodeTelemetry)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-telemetrySub:
				if !ok {
					return
				}
				update, ok := raw.(domain.NodeTelemetryUpdate)
				if !ok {
					continue
				}
				copyUpdate := update
				queue.Enqueue("upsert_node_telemetry", func(writeCtx context.Context) error {
					limit := 0
					if historyLimits != nil {
						limit = historyLimits.TelemetryHistoryLimit()
					}

					return telemetryRepo.Upsert(writeCtx, copyUpdate, limit)
				})
			}
		}
	}()

	// early has the statuses which came before their message. Only the writer
	// uses it.
	early := domain.NewStatusBuffer(time.Now)
	// replacedPackets has the packets of failed messages which were sent again. Only the
	// writer uses it.
	var replacedPackets domain.ReplacedPackets

	go func() {
		defer b.Unsubscribe(messageSub, bus.TopicTextMessage, bus.TopicMessageStatus)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-messageSub:
				if !ok {
					return
				}
				switch event := raw.(type) {
				case domain.ChatMessage:
					queue.Enqueue("insert_message", func(writeCtx context.Context) error {
						// Resolved on the writer, where the channels are moved too: the
						// message may have been waiting since before a move.
						msg, title := resolveChat(keys, event)
						replacedPackets.Follow(&msg)
						early.Apply(&msg)
						replaced, err := msgRepo.ReplaceFailed(writeCtx, msg)
						if err != nil {
							return err
						}
						// The row keeps its time, so the chat stays as it is.
						if replaced {
							replacedPackets.Add(msg.ReplacesDeviceMessageID, msg.DeviceMessageID)
							early.Forget(msg.DeviceMessageID)

							return nil
						}
						if _, err := msgRepo.Insert(writeCtx, msg); err != nil {
							return err
						}
						chat := domain.Chat{
							Key:       msg.ChatKey,
							Type:      domain.ChatTypeForKey(msg.ChatKey),
							Title:     title,
							UpdatedAt: msg.At,
						}
						if msg.Direction == domain.MessageDirectionOut {
							chat.LastSentByMeAt = msg.At
						}

						if err := chatRepo.Upsert(writeCtx, chat); err != nil {
							return err
						}
						early.Forget(msg.DeviceMessageID)

						return nil
					})
				case domain.MessageStatusUpdate:
					queue.Enqueue("update_message_status", func(writeCtx context.Context) error {
						found, err := msgRepo.UpdateStatusByDeviceMessageID(writeCtx, event.DeviceMessageID, event.Status)
						if err == nil && !found {
							early.Put(event)
						}

						return err
					})
				}
			}
		}
	}()

	if tracerouteRepo != nil {
		go func() {
			defer b.Unsubscribe(tracerouteSub, bus.TopicTracerouteUpdate)
			for {
				select {
				case <-ctx.Done():
					return
				case raw, ok := <-tracerouteSub:
					if !ok {
						return
					}
					update, ok := raw.(busmsg.TracerouteUpdate)
					if !ok {
						continue
					}
					rec := domain.TracerouteRecord{
						RequestID:    stringFromUint32(update.RequestID),
						TargetNodeID: update.TargetNodeID,
						StartedAt:    update.StartedAt,
						UpdatedAt:    update.UpdatedAt,
						CompletedAt:  update.CompletedAt,
						Status:       update.Status,
						ForwardRoute: append([]string(nil), update.ForwardRoute...),
						ForwardSNR:   append([]int32(nil), update.ForwardSNR...),
						ReturnRoute:  append([]string(nil), update.ReturnRoute...),
						ReturnSNR:    append([]int32(nil), update.ReturnSNR...),
						ErrorText:    update.Error,
						DurationMS:   update.DurationMS,
					}
					queue.Enqueue("upsert_traceroute", func(writeCtx context.Context) error {
						return tracerouteRepo.Upsert(writeCtx, rec)
					})
				}
			}
		}()
	}
}

// resolveChat returns msg under the chat key which holds its history now, and
// the title to give that chat if it has none.
func resolveChat(keys ChatKeyResolver, msg domain.ChatMessage) (domain.ChatMessage, string) {
	if keys == nil {
		return msg, msg.ChatKey
	}
	key, title := keys.ResolveChatKey(msg.ChatKey, msg.ChatRevision)
	msg.ChatKey = key
	if title == "" || domain.IsDMKey(key) {
		title = key
	}

	return msg, title
}

func stringFromUint32(v uint32) string {
	return strconv.FormatUint(uint64(v), 10)
}
