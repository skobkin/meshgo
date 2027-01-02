package migrations

import (
	"context"
	"database/sql"
)

func migrateV17AddWaypoints(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS waypoints (
			id INTEGER PRIMARY KEY,
			chat_key TEXT NOT NULL,
			from_node_id TEXT NOT NULL,
			locked_to_node_id TEXT NOT NULL,
			latitude REAL NOT NULL,
			longitude REAL NOT NULL,
			name TEXT NOT NULL,
			description TEXT NOT NULL,
			icon INTEGER NOT NULL,
			expire_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			payload BLOB NULL
		);`,
	}

	return applyStatements(ctx, tx, "v17 add waypoints", statements)
}
