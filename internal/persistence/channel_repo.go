package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

// ChannelRepo keeps chat history with its channel.
type ChannelRepo struct {
	db *sql.DB
}

func NewChannelRepo(db *sql.DB) *ChannelRepo {
	return &ChannelRepo{db: db}
}

// Reconcile compares set with the last known channel list, moves chat history to
// match and remembers the new list, all in one transaction. It returns the
// applied plan for the in-memory state to follow.
func (r *ChannelRepo) Reconcile(ctx context.Context, set domain.ChannelSet) (domain.ChannelPlan, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ChannelPlan{}, fmt.Errorf("begin channel reconcile tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	known, err := listKnownChannels(ctx, tx)
	if err != nil {
		return domain.ChannelPlan{}, err
	}
	chats, err := listChatTitles(ctx, tx)
	if err != nil {
		return domain.ChannelPlan{}, err
	}
	plan := domain.PlanChannelMoves(known, set, chats)
	if err := applyChatKeyMoves(ctx, tx, plan.Moves); err != nil {
		return domain.ChannelPlan{}, err
	}
	if err := ensureChannelChats(ctx, tx, plan); err != nil {
		return domain.ChannelPlan{}, err
	}
	if err := saveKnownChannels(ctx, tx, plan.Chats); err != nil {
		return domain.ChannelPlan{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ChannelPlan{}, fmt.Errorf("commit channel reconcile tx: %w", err)
	}

	return plan, nil
}

func listKnownChannels(ctx context.Context, tx *sql.Tx) ([]domain.ChannelSlot, error) {
	rows, err := tx.QueryContext(ctx, `SELECT slot, token, title FROM known_channels ORDER BY slot`)
	if err != nil {
		return nil, fmt.Errorf("list known channels: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var out []domain.ChannelSlot
	for rows.Next() {
		var slot domain.ChannelSlot
		if err := rows.Scan(&slot.Index, &slot.Token, &slot.Title); err != nil {
			return nil, fmt.Errorf("scan known channel: %w", err)
		}
		out = append(out, slot)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate known channels: %w", err)
	}

	return out, nil
}

// listChatTitles returns every key that has a chat, messages or waypoints.
func listChatTitles(ctx context.Context, tx *sql.Tx) ([]domain.Chat, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT chat_key, title FROM chats
		UNION ALL
		SELECT DISTINCT chat_key, '' FROM messages WHERE chat_key NOT IN (SELECT chat_key FROM chats)
		UNION
		SELECT chat_key, '' FROM waypoints
		WHERE chat_key NOT IN (SELECT chat_key FROM chats) AND chat_key NOT IN (SELECT chat_key FROM messages)
	`)
	if err != nil {
		return nil, fmt.Errorf("list chat titles: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var out []domain.Chat
	for rows.Next() {
		var chat domain.Chat
		if err := rows.Scan(&chat.Key, &chat.Title); err != nil {
			return nil, fmt.Errorf("scan chat title: %w", err)
		}
		out = append(out, chat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chat titles: %w", err)
	}

	return out, nil
}

func applyChatKeyMoves(ctx context.Context, tx *sql.Tx, moves []domain.ChatKeyMove) error {
	// Everything leaves its old key before anything arrives, so that keys can be swapped.
	temporary := func(i int) string { return "moving:" + strconv.Itoa(i) }
	for i, move := range moves {
		if _, err := tx.ExecContext(ctx, `UPDATE messages SET chat_key = ? WHERE chat_key = ?`, temporary(i), move.From); err != nil {
			return fmt.Errorf("take messages of %s: %w", move.From, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE chats SET chat_key = ? WHERE chat_key = ?`, temporary(i), move.From); err != nil {
			return fmt.Errorf("take chat %s: %w", move.From, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE waypoints SET chat_key = ? WHERE chat_key = ?`, temporary(i), move.From); err != nil {
			return fmt.Errorf("take waypoints of %s: %w", move.From, err)
		}
	}
	for i, move := range moves {
		if err := mergeChatKey(ctx, tx, temporary(i), move); err != nil {
			return fmt.Errorf("move chat %s to %s: %w", move.From, move.To, err)
		}
	}
	for _, move := range moves {
		if !domain.IsRetiredKey(move.To) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM chats
			WHERE chat_key = ? AND NOT EXISTS (SELECT 1 FROM messages WHERE chat_key = ?)
		`, move.To, move.To); err != nil {
			return fmt.Errorf("drop empty removed chat %s: %w", move.To, err)
		}
	}

	return nil
}

func mergeChatKey(ctx context.Context, tx *sql.Tx, from string, move domain.ChatKeyMove) error {
	// A message that the target already has is left behind and deleted.
	if _, err := tx.ExecContext(ctx, `UPDATE OR IGNORE messages SET chat_key = ? WHERE chat_key = ?`, move.To, from); err != nil {
		return fmt.Errorf("move messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE chat_key = ?`, from); err != nil {
		return fmt.Errorf("delete duplicate messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chats(chat_key, type, title, last_sent_by_me_at, updated_at)
		SELECT ?, ?, COALESCE(NULLIF(?, ''), title), last_sent_by_me_at, updated_at
		FROM chats WHERE chat_key = ?
		ON CONFLICT(chat_key) DO UPDATE SET
			type = excluded.type,
			title = excluded.title,
			last_sent_by_me_at = MAX(COALESCE(chats.last_sent_by_me_at, 0), COALESCE(excluded.last_sent_by_me_at, 0)),
			updated_at = MAX(chats.updated_at, excluded.updated_at)
	`, move.To, int(domain.ChatTypeChannel), move.Title, from); err != nil {
		return fmt.Errorf("move chat: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM chats WHERE chat_key = ?`, from); err != nil {
		return fmt.Errorf("delete moved chat: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE waypoints SET chat_key = ? WHERE chat_key = ?`, move.To, from); err != nil {
		return fmt.Errorf("move waypoints: %w", err)
	}
	// Messages can be stored without their chat, which would hide them.
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO chats(chat_key, type, title, last_sent_by_me_at, updated_at)
		SELECT ?, ?, COALESCE(NULLIF(?, ''), ?), 0, MAX(at)
		FROM messages WHERE chat_key = ?
		HAVING COUNT(*) > 0
	`, move.To, int(domain.ChatTypeChannel), move.Title, move.To, move.To); err != nil {
		return fmt.Errorf("add missing chat: %w", err)
	}

	return nil
}

func ensureChannelChats(ctx context.Context, tx *sql.Tx, plan domain.ChannelPlan) error {
	const query = `
		INSERT INTO chats(chat_key, type, title, last_sent_by_me_at, updated_at)
		VALUES(?, ?, ?, 0, ?)
		ON CONFLICT(chat_key) DO UPDATE SET type = excluded.type, title = excluded.title`
	now := timeToUnixMillis(time.Now())
	for _, slot := range plan.Chats {
		key := domain.ChatKeyForChannel(slot.Index)
		title := slot.Title
		if title == "" {
			title = key
		}
		if _, err := tx.ExecContext(ctx, query, key, int(domain.ChatTypeChannel), title, now); err != nil {
			return fmt.Errorf("add channel chat %s: %w", key, err)
		}
	}

	return nil
}

func saveKnownChannels(ctx context.Context, tx *sql.Tx, slots []domain.ChannelSlot) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM known_channels`); err != nil {
		return fmt.Errorf("clear known channels: %w", err)
	}
	for _, slot := range slots {
		if _, err := tx.ExecContext(ctx, `INSERT INTO known_channels(slot, token, title) VALUES(?, ?, ?)`, slot.Index, slot.Token, slot.Title); err != nil {
			return fmt.Errorf("save known channel %d: %w", slot.Index, err)
		}
	}

	return nil
}
