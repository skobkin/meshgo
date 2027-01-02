package migrations

import (
	"context"
	"database/sql"
)

func migrateV18AddNodeLinks(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS node_links (
			from_node_id TEXT NOT NULL,
			to_node_id TEXT NOT NULL,
			snr REAL NULL,
			snr_at INTEGER NOT NULL,
			source TEXT NOT NULL,
			heard_at INTEGER NOT NULL,
			PRIMARY KEY (from_node_id, to_node_id)
		);`,
	}

	return applyStatements(ctx, tx, "v18 add node links", statements)
}
