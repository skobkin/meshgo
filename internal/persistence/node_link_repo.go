package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

// NodeLinkRepo implements domain.NodeLinkRepository using SQLite.
type NodeLinkRepo struct {
	db *sql.DB
}

func NewNodeLinkRepo(db *sql.DB) *NodeLinkRepo {
	return &NodeLinkRepo{db: db}
}

// UpsertAll writes the links in one transaction. Each replaces the stored one of
// its direction.
func (r *NodeLinkRepo) UpsertAll(ctx context.Context, links []domain.NodeLink) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin node links tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR REPLACE INTO node_links(from_node_id, to_node_id, snr, snr_at, source, heard_at)
		VALUES(?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare node link upsert: %w", err)
	}
	defer func() {
		_ = stmt.Close()
	}()
	for _, link := range links {
		if _, err := stmt.ExecContext(ctx, link.From, link.To, link.SNR, timeToUnixMillis(link.SNRAt),
			string(link.Source), timeToUnixMillis(link.HeardAt)); err != nil {
			return fmt.Errorf("upsert node link: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit node links: %w", err)
	}

	return nil
}

func (r *NodeLinkRepo) List(ctx context.Context) ([]domain.NodeLink, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT from_node_id, to_node_id, snr, snr_at, source, heard_at FROM node_links
	`)
	if err != nil {
		return nil, fmt.Errorf("list node links: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var out []domain.NodeLink
	for rows.Next() {
		var (
			link             domain.NodeLink
			snr              sql.NullFloat64
			snrAtMs, heardMs int64
		)
		if err := rows.Scan(&link.From, &link.To, &snr, &snrAtMs, &link.Source, &heardMs); err != nil {
			return nil, fmt.Errorf("scan node link: %w", err)
		}
		if snr.Valid {
			link.SNR = &snr.Float64
		}
		link.SNRAt, link.HeardAt = unixMillisToTime(snrAtMs), unixMillisToTime(heardMs)
		out = append(out, link)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate node links: %w", err)
	}

	return out, nil
}

func (r *NodeLinkRepo) DeleteOutside(ctx context.Context, oldest, newest time.Time) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM node_links WHERE heard_at < ? OR heard_at > ?`,
		timeToUnixMillis(oldest), timeToUnixMillis(newest)); err != nil {
		return fmt.Errorf("delete old node links: %w", err)
	}

	return nil
}
