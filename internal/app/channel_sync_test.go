package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
	"github.com/skobkin/meshgo/internal/projections"
	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

// channelFixture wires a runtime as Initialize does, on a database of its own.
type channelFixture struct {
	t     *testing.T
	ctx   context.Context
	db    *sql.DB
	bus   *bus.PubSubBus
	queue *persistence.WriterQueue
	sync  *ChannelSync
	rt    *Runtime
}

func newChannelFixture(t *testing.T, queueSize int) *channelFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	db, err := persistence.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	b := bus.New(logger)
	store := domain.NewChatStore()
	queue := persistence.NewWriterQueue(logger, queueSize)
	queue.Start(ctx)
	rt := &Runtime{Ctx: ctx}
	rt.Core.Config = config.Default()
	rt.Core.Config.Connection.Host = "node.invalid"
	rt.Core.Paths.ConfigFile = filepath.Join(dir, "config.json")
	rt.Persistence.DB = db
	rt.Persistence.ChatRepo = persistence.NewChatRepo(db)
	rt.Persistence.MessageRepo = persistence.NewMessageRepo(db)
	rt.Persistence.ChannelRepo = persistence.NewChannelRepo(db)
	rt.Persistence.WriterQueue = queue
	rt.Domain.Bus = b
	rt.Domain.ChatStore = store
	store.Start(ctx, b)
	projections.StartPersistenceProjection(ctx, b, queue,
		persistence.NewNodeCoreRepo(db), persistence.NewNodePositionRepo(db), persistence.NewNodeTelemetryRepo(db),
		nil, rt.Persistence.ChatRepo, rt.Persistence.MessageRepo, store, nil)
	sync := NewChannelSync(logger, queue, rt.Persistence.ChannelRepo, store)
	sync.FollowSelection(rt)
	t.Cleanup(func() {
		cancel()
		b.Close()
		_ = db.Close()
	})

	return &channelFixture{t: t, ctx: ctx, db: db, bus: b, queue: queue, sync: sync, rt: rt}
}

// connect runs a radio service against node, as cmd and app do.
func (f *channelFixture) connect(node *radiotest.Node) *radio.Service {
	f.t.Helper()
	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		f.t.Fatalf("create codec: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	service := radio.NewService(logger, f.bus, node, codec, radio.WithChannelSync(f.sync))
	f.rt.Connectivity.Radio = service
	conn := f.bus.Subscribe(bus.TopicConnStatus)
	go f.rt.captureConnStatus(f.ctx, conn)
	service.Start(f.ctx)

	return service
}

// eventually waits for the state which the bus consumers reach on their own.
func (f *channelFixture) eventually(what string, check func() (bool, string)) {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ok, got := check()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("%s, got %s", what, got)
		}
		time.Sleep(time.Millisecond)
	}
}

// databaseHistory maps every chat key in the database to its title and messages.
func (f *channelFixture) databaseHistory() map[string]string {
	f.t.Helper()
	rows, err := f.db.QueryContext(f.ctx, `
		SELECT c.chat_key, c.title || ':' || COALESCE(
			(SELECT group_concat(body, ',') FROM (SELECT body FROM messages m WHERE m.chat_key = c.chat_key ORDER BY body)), '')
		FROM chats c
		UNION ALL
		SELECT DISTINCT chat_key, 'no chat' FROM messages WHERE chat_key NOT IN (SELECT chat_key FROM chats)`)
	if err != nil {
		f.t.Fatalf("query history: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			f.t.Fatalf("scan history: %v", err)
		}
		out[key] = value
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("read history: %v", err)
	}

	return out
}

func (f *channelFixture) storeHistory() map[string]string {
	store := f.rt.Domain.ChatStore
	out := make(map[string]string)
	for _, chat := range store.ChatListSorted() {
		var bodies string
		for _, msg := range store.Messages(chat.Key) {
			if bodies != "" {
				bodies += ","
			}
			bodies += msg.Body
		}
		out[chat.Key] = chat.Title + ":" + bodies
	}

	return out
}

// expectHistory waits until the database and the chat store both hold want.
func (f *channelFixture) expectHistory(want map[string]string) {
	f.t.Helper()
	f.eventually(fmt.Sprintf("want history %v", want), func() (bool, string) {
		database, store := f.databaseHistory(), f.storeHistory()
		ok := fmt.Sprint(database) == fmt.Sprint(want) && fmt.Sprint(store) == fmt.Sprint(want)

		return ok, fmt.Sprintf("database %v, store %v", database, store)
	})
}

func (f *channelFixture) expectSelected(want string) {
	f.t.Helper()
	f.eventually("want selected chat "+want, func() (bool, string) {
		got := f.rt.CurrentConfig().UI.LastSelectedChat

		return got == want, got
	})
}

func send(service *radio.Service, chatKey string, revision uint64) error {
	res := <-service.SendText(chatKey, "out", radio.TextSendOptions{ChatRevision: revision})

	return res.Err
}

func TestChannelSync_HistoryFollowsChannels(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("A", "B")
	node.AfterDownload(radiotest.Text(1, 101, "first"))
	f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "A:", "channel:1": "B:first"})
	f.rt.RememberSelectedChat("channel:1", 0)

	// Another client swaps the channels; nothing may change before the download
	// has completed, or old history would show under new names.
	node.Hold()
	node.SetChannels("B", "A")
	node.AfterDownload(radiotest.Text(0, 102, "second"))
	node.Reboot()
	f.eventually("the node is asked again", func() (bool, string) {
		n := len(node.Requests())

		return n == 2, fmt.Sprint(n)
	})
	f.expectHistory(map[string]string{"channel:0": "A:", "channel:1": "B:first"})
	node.Release()

	f.expectHistory(map[string]string{"channel:0": "B:first,second", "channel:1": "A:"})
	f.expectSelected("channel:0")
}

func TestChannelSync_SelectedChatReturnsWithARemovedChannel(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("A", "B")
	f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "A:", "channel:1": "B:"})
	f.rt.RememberSelectedChat("channel:1", 0)

	// The removed channel has no messages, so it leaves no chat and its return
	// makes no move.
	node.SetChannels("A")
	node.Reboot()
	f.eventually("the selection leaves the slot", func() (bool, string) {
		got := f.rt.CurrentConfig().UI.LastSelectedChat

		return domain.IsRetiredKey(got), got
	})
	node.SetChannels("A", "B")
	node.Reboot()
	f.expectSelected("channel:1")
}

func TestChannelSync_ClearDatabaseLoadsChannelsAgain(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("A", "B")
	node.AfterDownload(radiotest.Text(1, 101, "gone"))
	f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "A:", "channel:1": "B:gone"})

	// The message may be in the database while its write is still being retried,
	// and a retry after the clearing would bring it back.
	if err := f.queue.EnqueueAndWait(f.ctx, "settle", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("wait for the writer: %v", err)
	}
	// The sender of the message may still be on its way to the database, which
	// makes SQLite refuse the clearing.
	f.eventually("want the database cleared", func() (bool, string) {
		err := f.rt.ClearDatabase()

		return err == nil, fmt.Sprint(err)
	})

	f.expectHistory(map[string]string{"channel:0": "A:", "channel:1": "B:"})
	if requests := node.Requests(); len(requests) != 2 || requests[1] == 69420 {
		t.Fatalf("want a full request after clearing, got %v", requests)
	}
}

// A message can still be on its way to the database when the channels move.
func TestChannelSync_MessagePublishedRightBeforeAMove(t *testing.T) {
	ab := domain.NewChannelSet([]domain.ChannelConfig{{Index: 0, Primary: true, Name: "A"}, {Index: 1, Name: "B"}}, "LongFast")
	ba := domain.NewChannelSet([]domain.ChannelConfig{{Index: 0, Primary: true, Name: "B"}, {Index: 1, Name: "A"}}, "LongFast")
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("full queue %t", full), func(t *testing.T) {
			for run := range 30 {
				f := newChannelFixture(t, 1)
				revision, err := f.sync.SyncChannels(f.ctx, ab)
				if err != nil {
					t.Fatalf("sync channels: %v", err)
				}

				release := make(chan struct{})
				if full {
					started := make(chan struct{})
					f.queue.Enqueue("block", func(context.Context) error {
						close(started)
						<-release

						return nil
					})
					<-started
					f.queue.Enqueue("fill", func(context.Context) error { return nil })
				}

				f.bus.Publish(bus.TopicTextMessage, domain.ChatMessage{
					DeviceMessageID: "7", ChatKey: "channel:1", ChatRevision: revision,
					Direction: domain.MessageDirectionIn, Body: "for B", At: time.Now(),
				})
				done := make(chan error, 1)
				go func() {
					_, err := f.sync.SyncChannels(f.ctx, ba)
					done <- err
				}()
				close(release)
				if err := <-done; err != nil {
					t.Fatalf("run %d: sync channels: %v", run, err)
				}

				f.expectHistory(map[string]string{"channel:0": "B:for B", "channel:1": "A:"})
			}
		})
	}
}

func TestChannelSync_UnknownPresetKeepsChannelsUsable(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("", "Friends")
	node.AfterDownload(radiotest.Text(0, 101, "a"), radiotest.Text(1, 102, "b"))
	service := f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "LongFast:a", "channel:1": "Friends:b"})

	node.SetPreset(1000)
	node.Reboot()
	f.expectHistory(map[string]string{"channel:0": "Unknown (channel 0):a", "channel:1": "Friends:b"})

	node.SetChannels("", "Ops")
	node.Reboot()
	friends := domain.ChatKeyForRetired(domain.ChannelToken("Friends", domain.EffectiveChannelKey([]byte{1}, false, nil)))
	f.expectHistory(map[string]string{"channel:0": "Unknown (channel 0):a", "channel:1": "Ops:", friends: "Friends:b"})
	revision := f.rt.Domain.ChatStore.Revision()
	f.eventually("the new channel can be written to", func() (bool, string) {
		err := send(service, "channel:1", revision)

		return err == nil, fmt.Sprint(err)
	})
	if err := send(service, "channel:0", revision); err != nil {
		t.Fatalf("send to the unnamed channel: %v", err)
	}

	// As after a reconnect, the node sends the same list again.
	requests := len(node.Requests())
	node.Reboot()
	f.eventually("the node is asked again", func() (bool, string) {
		n := len(node.Requests())

		return n > requests, fmt.Sprint(n)
	})
	f.eventually("the channel is still writable", func() (bool, string) {
		err := send(service, "channel:1", revision)

		return err == nil, fmt.Sprint(err)
	})

	node.SetPreset(generated.Config_LoRaConfig_ModemPreset(1)) // LongSlow
	node.Reboot()
	f.eventually("the channel takes the real title and keeps its history", func() (bool, string) {
		got := f.storeHistory()["channel:0"]

		return got == "LongSlow:a,out", got
	})
}

func TestChannelSync_SendFollowsTheStoreRevision(t *testing.T) {
	f := newChannelFixture(t, 64)
	node := radiotest.NewNode("A", "B")
	service := f.connect(node)
	f.expectHistory(map[string]string{"channel:0": "A:", "channel:1": "B:"})
	f.eventually("the first send works", func() (bool, string) {
		err := send(service, "channel:1", f.rt.Domain.ChatStore.Snapshot(0).Revision)

		return err == nil, fmt.Sprint(err)
	})

	node.SetChannels("B", "A")
	node.Reboot()
	f.eventually("the channels move", func() (bool, string) {
		revision := f.rt.Domain.ChatStore.Snapshot(0).Revision

		return revision == 1, fmt.Sprint(revision)
	})
	f.eventually("an outdated send is refused", func() (bool, string) {
		err := send(service, "channel:1", 0)

		return errors.Is(err, radio.ErrChannelsChanged), fmt.Sprint(err)
	})
	if err := send(service, "channel:1", 1); err != nil {
		t.Fatalf("send at the current revision: %v", err)
	}
}
