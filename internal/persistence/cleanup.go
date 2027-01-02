package persistence

import (
	"context"
	"database/sql"
	"fmt"
)

// known_channels stays: without the last channel list the next reorder on the
// node would go unnoticed.
//
//goland:noinspection SqlWithoutWhere
var clearDatabaseStatements = []string{
	`DELETE FROM messages;`,
	`DELETE FROM chats;`,
	`DELETE FROM node_identity_history;`,
	`DELETE FROM node_telemetry_history;`,
	`DELETE FROM node_telemetry_latest;`,
	`DELETE FROM node_position_history;`,
	`DELETE FROM node_position_latest;`,
	`DELETE FROM nodes;`,
	`DELETE FROM traceroutes;`,
	`DELETE FROM waypoints;`,
	`DELETE FROM node_links;`,
}

func ClearDatabase(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return fmt.Errorf("database is not initialized")
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin clear database tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	for _, stmt := range clearDatabaseStatements {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("clear database tables: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit clear database tx: %w", err)
	}

	return nil
}
