package migrations

import (
	"context"
	"database/sql"
)

func migrateV15AddKnownChannels(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS known_channels (
			slot INTEGER PRIMARY KEY,
			token TEXT NOT NULL,
			title TEXT NOT NULL
		);`,
	}

	return applyStatements(ctx, tx, "v15 add known channels", statements)
}
