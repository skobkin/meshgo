package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
)

// MessageRepo implements domain.MessageRepository using SQLite.
type MessageRepo struct {
	db *sql.DB
}

func NewMessageRepo(db *sql.DB) *MessageRepo {
	return &MessageRepo{db: db}
}

func (r *MessageRepo) DeleteByChat(ctx context.Context, chatKey string) error {
	chatKey = strings.TrimSpace(chatKey)
	if chatKey == "" {
		return nil
	}

	if _, err := r.db.ExecContext(ctx, `DELETE FROM messages WHERE chat_key = ?`, chatKey); err != nil {
		return fmt.Errorf("delete messages by chat: %w", err)
	}

	return nil
}

func (r *MessageRepo) Insert(ctx context.Context, m domain.ChatMessage) (int64, error) {
	res, err := r.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO messages(chat_key, device_message_id, reply_to_device_message_id, emoji, direction, body, status, at, meta_json)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, m.ChatKey, nullableString(m.DeviceMessageID), nullableString(m.ReplyToDeviceMessageID), int(m.Emoji), int(m.Direction), m.Body, int(m.Status), timeToUnixMillis(m.At), nullableString(m.MetaJSON))
	if err != nil {
		return 0, fmt.Errorf("insert message: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err == nil && rowsAffected == 0 {
		return 0, nil
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("get message local id: %w", err)
	}

	return id, nil
}

func (r *MessageRepo) ListRecentByChat(ctx context.Context, chatKey string, limit int) ([]domain.ChatMessage, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT local_id, chat_key, device_message_id, reply_to_device_message_id, emoji, direction, body, status, at, meta_json
		FROM messages
		WHERE chat_key = ?
		ORDER BY at DESC, local_id DESC
		LIMIT ?
	`, chatKey, limit)
	if err != nil {
		return nil, fmt.Errorf("list messages by chat: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var out []domain.ChatMessage
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages by chat: %w", err)
	}

	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}

	return out, nil
}

func (r *MessageRepo) LoadRecentPerChat(ctx context.Context, limit int) (map[string][]domain.ChatMessage, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT chat_key FROM chats`)
	if err != nil {
		return nil, fmt.Errorf("list chat keys: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	result := make(map[string][]domain.ChatMessage)
	for rows.Next() {
		var chatKey string
		if err := rows.Scan(&chatKey); err != nil {
			return nil, fmt.Errorf("scan chat key: %w", err)
		}
		msgs, err := r.ListRecentByChat(ctx, chatKey, limit)
		if err != nil {
			return nil, err
		}
		if len(msgs) > 0 {
			result[chatKey] = msgs
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chat keys: %w", err)
	}

	return result, nil
}

// ReplaceFailed keeps the row with its time and moves the replies and reactions
// to it over to the new packet ID. Without a failed message to replace, or if
// the chat has the new ID already, it changes nothing.
func (r *MessageRepo) ReplaceFailed(ctx context.Context, m domain.ChatMessage) (bool, error) {
	if m.ReplacesDeviceMessageID == "" || m.DeviceMessageID == "" {
		return false, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin message replacement: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Ignored if the chat has the new ID, which the unique index refuses.
	res, err := tx.ExecContext(ctx, `
		UPDATE OR IGNORE messages
		SET device_message_id = ?, status = ?, body = ?, meta_json = ?
		WHERE chat_key = ? AND device_message_id = ? AND direction = ? AND status = ?
	`, m.DeviceMessageID, int(m.Status), m.Body, nullableString(m.MetaJSON),
		m.ChatKey, m.ReplacesDeviceMessageID, int(domain.MessageDirectionOut), int(domain.MessageStatusFailed))
	if err != nil {
		return false, fmt.Errorf("replace failed message: %w", err)
	}
	replaced, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count replaced messages: %w", err)
	}
	if replaced == 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE messages
		SET reply_to_device_message_id = ?
		WHERE chat_key = ? AND reply_to_device_message_id = ?
	`, m.DeviceMessageID, m.ChatKey, m.ReplacesDeviceMessageID); err != nil {
		return false, fmt.Errorf("move replies of replaced message: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit message replacement: %w", err)
	}

	return true, nil
}

func (r *MessageRepo) UpdateStatusByDeviceMessageID(ctx context.Context, deviceMessageID string, status domain.MessageStatus) (bool, error) {
	deviceMessageID = strings.TrimSpace(deviceMessageID)
	if deviceMessageID == "" || status == 0 {
		return false, nil
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT local_id, status
		FROM messages
		WHERE device_message_id = ?
	`, deviceMessageID)
	if err != nil {
		return false, fmt.Errorf("query messages by device id: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	type rowState struct {
		id     int64
		status domain.MessageStatus
	}
	toUpdate := make([]rowState, 0, 1)
	found := false
	for rows.Next() {
		var (
			id        int64
			statusRaw int
		)
		if err := rows.Scan(&id, &statusRaw); err != nil {
			return false, fmt.Errorf("scan message status row: %w", err)
		}
		found = true
		current := domain.MessageStatus(statusRaw)
		if !domain.ShouldTransitionMessageStatus(current, status) {
			continue
		}
		toUpdate = append(toUpdate, rowState{id: id, status: status})
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate message status rows: %w", err)
	}
	if len(toUpdate) == 0 {
		return found, nil
	}

	for _, item := range toUpdate {
		if _, err := r.db.ExecContext(ctx, `
			UPDATE messages
			SET status = ?
			WHERE local_id = ?
		`, int(item.status), item.id); err != nil {
			return false, fmt.Errorf("update message status: %w", err)
		}
	}

	return found, nil
}

func scanMessage(scanner interface {
	Scan(dest ...any) error
}) (domain.ChatMessage, error) {
	var (
		m           domain.ChatMessage
		atMs        int64
		direction   int
		status      int
		deviceIDRaw sql.NullString
		replyIDRaw  sql.NullString
		emojiRaw    uint32
		metaRaw     sql.NullString
	)
	if err := scanner.Scan(&m.LocalID, &m.ChatKey, &deviceIDRaw, &replyIDRaw, &emojiRaw, &direction, &m.Body, &status, &atMs, &metaRaw); err != nil {
		return domain.ChatMessage{}, fmt.Errorf("scan message: %w", err)
	}
	m.Direction = domain.MessageDirection(direction)
	m.Status = domain.MessageStatus(status)
	m.Emoji = emojiRaw
	m.At = unixMillisToTime(atMs)
	if deviceIDRaw.Valid {
		m.DeviceMessageID = deviceIDRaw.String
	}
	if replyIDRaw.Valid {
		m.ReplyToDeviceMessageID = replyIDRaw.String
	}
	if metaRaw.Valid {
		m.MetaJSON = metaRaw.String
	}

	return m, nil
}

func nullableString(v string) any {
	if v == "" {
		return nil
	}

	return v
}
