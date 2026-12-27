package persistence

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

type channelFixture struct {
	t    *testing.T
	db   *sql.DB
	repo *ChannelRepo
}

func newChannelFixture(t *testing.T) channelFixture {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	return channelFixture{t: t, db: db, repo: NewChannelRepo(db)}
}

func testChannelSet(names ...string) domain.ChannelSet {
	var set domain.ChannelSet
	for i, name := range names {
		if name != "" {
			set.Slots = append(set.Slots, domain.ChannelSlot{Index: i, Title: name, Token: domain.ChannelToken(name, nil)})
		}
	}

	return set
}

func retiredKey(name string) string {
	return domain.ChatKeyForRetired(domain.ChannelToken(name, nil))
}

func (f channelFixture) reconcile(names ...string) domain.ChannelPlan {
	f.t.Helper()
	plan, err := f.repo.Reconcile(context.Background(), testChannelSet(names...))
	if err != nil {
		f.t.Fatalf("reconcile %v: %v", names, err)
	}

	return plan
}

func (f channelFixture) message(key, deviceID, body string, at int64, direction domain.MessageDirection) {
	f.t.Helper()
	ctx := context.Background()
	msg := domain.ChatMessage{ChatKey: key, DeviceMessageID: deviceID, Body: body, At: time.UnixMilli(at), Direction: direction}
	if _, err := NewMessageRepo(f.db).Insert(ctx, msg); err != nil {
		f.t.Fatalf("insert message: %v", err)
	}
	chat := domain.Chat{Key: key, Title: key, Type: domain.ChatTypeForKey(key), UpdatedAt: msg.At}
	if direction == domain.MessageDirectionOut {
		chat.LastSentByMeAt = msg.At
	}
	if err := NewChatRepo(f.db).Upsert(ctx, chat); err != nil {
		f.t.Fatalf("upsert chat: %v", err)
	}
}

func (f channelFixture) incoming(key, body string) {
	f.t.Helper()
	f.message(key, "id-"+body, body, 1000, domain.MessageDirectionIn)
}

// state lists every chat as "key title: bodies".
func (f channelFixture) state() []string {
	f.t.Helper()
	rows, err := f.db.QueryContext(context.Background(), `
		SELECT k.chat_key, COALESCE(c.title, '<no chat>'), COALESCE((
			SELECT group_concat(body, ',') FROM (SELECT body FROM messages WHERE chat_key = k.chat_key ORDER BY at, body)
		), '')
		FROM (SELECT chat_key FROM chats UNION SELECT chat_key FROM messages) AS k
		LEFT JOIN chats AS c ON c.chat_key = k.chat_key
		ORDER BY k.chat_key
	`)
	if err != nil {
		f.t.Fatalf("read state: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var key, title, bodies string
		if err := rows.Scan(&key, &title, &bodies); err != nil {
			f.t.Fatalf("scan state: %v", err)
		}
		out = append(out, strings.TrimSpace(key+" "+title+": "+bodies))
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("iterate state: %v", err)
	}

	return out
}

func (f channelFixture) assertState(want ...string) {
	f.t.Helper()
	slices.Sort(want)
	if got := f.state(); !slices.Equal(got, want) {
		f.t.Fatalf("state:\n got %q\nwant %q", got, want)
	}
}

func TestChannelRepoReconcileSwap(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A", "B")
	f.message("channel:0", "1", "a", 1000, domain.MessageDirectionIn)
	f.message("channel:1", "1", "b", 2000, domain.MessageDirectionOut)

	plan := f.reconcile("B", "A")

	if len(plan.Moves) != 2 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	f.assertState("channel:0 B: b", "channel:1 A: a")

	if second := f.reconcile("B", "A"); len(second.Moves) != 0 {
		t.Fatalf("second run moves: %+v", second.Moves)
	}
	f.assertState("channel:0 B: b", "channel:1 A: a")
}

func TestChannelRepoReconcileRemovalAndReturn(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A", "B", "Quiet")
	f.incoming("channel:1", "b")

	f.reconcile("A", "C")
	f.assertState("channel:0 A:", "channel:1 C:", retiredKey("B")+" B: b")

	f.reconcile("A", "C", "B")
	f.assertState("channel:0 A:", "channel:1 C:", "channel:2 B: b")
}

func TestChannelRepoReconcileFirstRun(t *testing.T) {
	f := newChannelFixture(t)
	f.incoming("channel:0", "a")
	f.incoming("channel:3", "leftover")
	f.incoming("dm:!00000001", "direct")

	plan := f.reconcile("A")

	if len(plan.Moves) != 1 || !domain.IsRetiredKey(plan.Moves[0].To) {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	f.assertState("channel:0 A: a", plan.Moves[0].To+" channel:3: leftover", "dm:!00000001 dm:!00000001: direct")

	f.reconcile("A", "", "", "New")
	f.assertState("channel:0 A: a", "channel:3 New:", plan.Moves[0].To+" channel:3: leftover", "dm:!00000001 dm:!00000001: direct")
}

func TestChannelRepoReconcileDuplicatesRetiredTwiceAndMerged(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("B", "B")
	f.message("channel:0", "same", "first", 1000, domain.MessageDirectionIn)
	f.message("channel:1", "same", "copy", 5000, domain.MessageDirectionOut)
	f.message("channel:1", "other", "second", 2000, domain.MessageDirectionIn)
	if _, err := f.db.ExecContext(context.Background(), `UPDATE chats SET updated_at = CASE chat_key WHEN 'channel:0' THEN 1000 ELSE 5000 END`); err != nil {
		t.Fatalf("age chats: %v", err)
	}

	f.reconcile()

	f.assertState(retiredKey("B") + " B: first,second")
	chats, err := NewChatRepo(f.db).ListSortedByLastSentByMe(context.Background())
	if err != nil {
		t.Fatalf("list chats: %v", err)
	}
	if len(chats) != 1 || chats[0].UpdatedAt.UnixMilli() != 5000 || chats[0].LastSentByMeAt.UnixMilli() != 5000 {
		t.Fatalf("newest timestamps were lost: %+v", chats)
	}
}

func TestChannelRepoReconcileHalfFinishedSwap(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A", "B")
	f.incoming("channel:0", "a")
	f.incoming("channel:1", "b")

	f.reconcile("B", "B")
	f.assertState("channel:0 B:", "channel:1 B: b", retiredKey("A")+" A: a")

	f.reconcile("B", "A")
	f.assertState("channel:0 B: b", "channel:1 A: a")
}

func TestChannelRepoReconcileKeepsStrayInTargetSlot(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A")
	f.incoming("channel:0", "a")
	f.incoming("channel:1", "stray")

	f.reconcile("", "A")

	f.assertState("channel:1 A: a,stray")
}

func TestChannelRepoReconcileOrphanMessages(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A", "B")
	if _, err := NewMessageRepo(f.db).Insert(context.Background(), domain.ChatMessage{ChatKey: "channel:1", Body: "orphan", At: time.UnixMilli(7000)}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := f.db.ExecContext(context.Background(), `DELETE FROM chats WHERE chat_key = 'channel:1'`); err != nil {
		t.Fatalf("delete chat: %v", err)
	}

	f.reconcile("A")

	f.assertState("channel:0 A:", retiredKey("B")+" B: orphan")
}

func TestChannelRepoReconcileUnknownPreset(t *testing.T) {
	f := newChannelFixture(t)
	reconcile := func(preset string, names ...string) {
		t.Helper()
		var configs []domain.ChannelConfig
		for i, name := range names {
			configs = append(configs, domain.ChannelConfig{Index: i, Primary: i == 0, Name: name, Key: []byte{1}})
		}
		if _, err := f.repo.Reconcile(context.Background(), domain.NewChannelSet(configs, preset, "LongFast", "LongSlow")); err != nil {
			t.Fatalf("reconcile %q %v: %v", preset, names, err)
		}
	}
	reconcile("LongFast", "", "Friends")
	f.incoming("channel:0", "a")
	f.incoming("channel:1", "b")
	friends := domain.ChatKeyForRetired(domain.ChannelToken("Friends", domain.EffectiveChannelKey([]byte{1}, false, nil)))

	reconcile("", "", "Friends")
	f.assertState("channel:0 Unknown (channel 0): a", "channel:1 Friends: b")

	reconcile("", "", "Ops")
	f.assertState("channel:0 Unknown (channel 0): a", "channel:1 Ops:", friends+" Friends: b")

	reconcile("", "Ops", "")
	f.assertState("channel:0 Ops:", "channel:1 Unknown (channel 1): a", friends+" Friends: b")

	reconcile("LongSlow", "Ops", "")
	f.assertState("channel:0 Ops:", "channel:1 LongSlow: a", friends+" Friends: b")
}

func TestChannelRepoReconcileUnnamedKeepsItsSlot(t *testing.T) {
	f := newChannelFixture(t)
	reconcile := func(preset string, configs ...domain.ChannelConfig) {
		t.Helper()
		for i := range configs {
			configs[i].Index, configs[i].Primary = i, i == 0
		}
		if _, err := f.repo.Reconcile(context.Background(), domain.NewChannelSet(configs, preset, "LongFast", "LongSlow")); err != nil {
			t.Fatalf("reconcile %q: %v", preset, err)
		}
	}
	home := domain.ChannelConfig{Name: "Home", Key: []byte{2}}
	bare := domain.ChannelConfig{Key: []byte{1}}
	reconcile("LongFast", home, domain.ChannelConfig{Name: "LongSlow", Key: []byte{1}}, bare)
	f.incoming("channel:1", "slow")
	f.incoming("channel:2", "own")

	reconcile("", home, domain.ChannelConfig{Name: "Ops", Key: []byte{1}}, bare)

	slow := domain.ChatKeyForRetired(domain.ChannelToken("LongSlow", domain.EffectiveChannelKey([]byte{1}, false, nil)))
	f.assertState("channel:0 Home:", "channel:1 Ops:", "channel:2 Unknown (channel 2): own", slow+" LongSlow: slow")
}

func TestChannelRepoReconcileUnknownPresetWithNamedChannels(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A", "B")
	f.incoming("channel:1", "b")

	named := domain.NewChannelSet([]domain.ChannelConfig{{Index: 0, Primary: true, Name: "B"}, {Index: 1, Name: "A"}}, "")
	if _, err := f.repo.Reconcile(context.Background(), named); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	f.assertState("channel:0 B: b", "channel:1 A:")
}

func TestChannelRepoReconcileAfterClearDatabase(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A", "B")
	if err := ClearDatabase(context.Background(), f.db); err != nil {
		t.Fatalf("clear: %v", err)
	}
	// Received before the channels were downloaded again.
	f.incoming("channel:1", "b")

	f.reconcile("B", "A")

	f.assertState("channel:0 B: b", "channel:1 A:")
}

func TestChannelRepoReconcileRollback(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A", "B")
	f.incoming("channel:0", "a")
	f.incoming("channel:1", "b")
	before := f.state()
	// Fails the very last step, after the history has moved.
	if _, err := f.db.ExecContext(context.Background(), `
		CREATE TRIGGER fail_save BEFORE INSERT ON known_channels BEGIN SELECT RAISE(ABORT, 'boom'); END
	`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	if _, err := f.repo.Reconcile(context.Background(), testChannelSet("B", "A")); err == nil {
		t.Fatalf("expected an error")
	}
	if got := f.state(); !slices.Equal(got, before) {
		t.Fatalf("partial apply: %q", got)
	}

	if _, err := f.db.ExecContext(context.Background(), `DROP TRIGGER fail_save`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	f.reconcile("B", "A")
	f.assertState("channel:0 B: b", "channel:1 A: a")
}

func TestChannelRepoReconcileDoesNotPassHistoryToAnotherChannel(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A")
	unknown := domain.NewChannelSet([]domain.ChannelConfig{{Index: 0, Primary: true}, {Index: 1, Name: "X"}}, "")
	if _, err := f.repo.Reconcile(context.Background(), unknown); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	f.incoming("channel:1", "x")

	plan := f.reconcile("A", "Y")

	// The unnamed channel had no messages, so only X stays.
	if len(plan.Moves) != 2 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	f.assertState("channel:0 A:", "channel:1 Y:", plan.Moves[1].To+" X: x")
}

func TestChannelRepoReconcileUnknownPresetNamesPlaceholderChats(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A")
	f.incoming("channel:1", "early")
	unknown := domain.NewChannelSet([]domain.ChannelConfig{{Index: 0, Primary: true}, {Index: 1, Name: "X"}}, "")

	if _, err := f.repo.Reconcile(context.Background(), unknown); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	f.assertState("channel:0 Unknown (channel 0):", "channel:1 X: early")
}

// A message that was still on its way while the channels moved is stored by a
// later command of the writer queue, which resolves its key first.
func TestChannelRepoLateMessageAfterReconcile(t *testing.T) {
	f := newChannelFixture(t)
	f.reconcile("A", "Quiet")
	store := domain.NewChatStore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue := newTestWriterQueue(4)
	queue.Start(ctx)

	err := queue.EnqueueAndWait(ctx, "reconcile", func(c context.Context) error {
		plan, err := f.repo.Reconcile(c, testChannelSet("B", "A"))
		if err != nil {
			return err
		}
		store.ApplyChannelPlan(plan)

		return nil
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	err = queue.EnqueueAndWait(ctx, "insert", func(c context.Context) error {
		for _, old := range []string{"channel:0", "channel:1"} {
			key, title := store.ResolveChatKey(old, 0)
			if _, err := NewMessageRepo(f.db).Insert(c, domain.ChatMessage{ChatKey: key, Body: "late " + old, At: time.UnixMilli(1)}); err != nil {
				return err
			}
			if err := NewChatRepo(f.db).Upsert(c, domain.Chat{Key: key, Title: title, Type: domain.ChatTypeChannel}); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}

	f.assertState("channel:0 B:", "channel:1 A: late channel:0", retiredKey("Quiet")+" Quiet: late channel:1")
}

func TestOpenMigratesV14ThenReconcilesExistingHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "app.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	old := channelFixture{t: t, db: db, repo: NewChannelRepo(db)}
	old.incoming("channel:0", "a")
	old.incoming("channel:1", "b")
	// Undo everything which came after version 14.
	for _, stmt := range []string{
		`DROP TABLE known_channels`,
		`ALTER TABLE nodes DROP COLUMN has_xeddsa_signed`,
		`PRAGMA user_version = 14`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("downgrade: %v", err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	migrated, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { _ = migrated.Close() })
	f := channelFixture{t: t, db: migrated, repo: NewChannelRepo(migrated)}

	f.reconcile("A", "B")
	f.assertState("channel:0 A: a", "channel:1 B: b")
	f.reconcile("B", "A")
	f.assertState("channel:0 B: b", "channel:1 A: a")
}
