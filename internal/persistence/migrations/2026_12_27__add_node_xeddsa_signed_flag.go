package migrations

import (
	"context"
	"database/sql"
)

func migrateV16AddNodeXeddsaSignedFlag(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`ALTER TABLE nodes ADD COLUMN has_xeddsa_signed INTEGER NULL;`,
	}

	return applyStatements(ctx, tx, "v16 add node xeddsa signed flag", statements)
}
