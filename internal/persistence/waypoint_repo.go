package persistence

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/skobkin/meshgo/internal/domain"
)

// WaypointRepo implements domain.WaypointRepository using SQLite.
type WaypointRepo struct {
	db *sql.DB
}

func NewWaypointRepo(db *sql.DB) *WaypointRepo {
	return &WaypointRepo{db: db}
}

func (r *WaypointRepo) Upsert(ctx context.Context, w domain.Waypoint) error {
	if _, err := r.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO waypoints(
			id, chat_key, from_node_id, locked_to_node_id, latitude, longitude, name, description, icon, expire_at, updated_at, payload
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, int64(w.ID), w.ChatKey, w.From, w.LockedTo, w.Latitude, w.Longitude, w.Name, w.Description,
		int64(w.Icon), timeToUnixMillis(w.Expire), timeToUnixMillis(w.UpdatedAt), w.Payload); err != nil {
		return fmt.Errorf("upsert waypoint: %w", err)
	}

	return nil
}

func (r *WaypointRepo) Delete(ctx context.Context, id uint32) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM waypoints WHERE id = ?`, int64(id)); err != nil {
		return fmt.Errorf("delete waypoint: %w", err)
	}

	return nil
}

func (r *WaypointRepo) List(ctx context.Context) ([]domain.Waypoint, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, chat_key, from_node_id, locked_to_node_id, latitude, longitude, name, description, icon, expire_at, updated_at, payload
		FROM waypoints
	`)
	if err != nil {
		return nil, fmt.Errorf("list waypoints: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var out []domain.Waypoint
	for rows.Next() {
		var (
			w                   domain.Waypoint
			id, icon            int64
			expireMs, updatedMs int64
		)
		if err := rows.Scan(&id, &w.ChatKey, &w.From, &w.LockedTo, &w.Latitude, &w.Longitude, &w.Name, &w.Description,
			&icon, &expireMs, &updatedMs, &w.Payload); err != nil {
			return nil, fmt.Errorf("scan waypoint: %w", err)
		}
		w.ID, w.Icon = uint32(id), uint32(icon) // #nosec G115 -- written from uint32 values.
		w.Expire, w.UpdatedAt = unixMillisToTime(expireMs), unixMillisToTime(updatedMs)
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate waypoints: %w", err)
	}

	return out, nil
}
