package persistence

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestNodeReposRoundTrip_CorePositionTelemetryAndIdentityHistory(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	coreRepo := NewNodeCoreRepo(db)
	positionRepo := NewNodePositionRepo(db)
	telemetryRepo := NewNodeTelemetryRepo(db)
	identityRepo := NewNodeIdentityHistoryRepo(db)

	now := time.Now().UTC()
	nodeID := "!abcd1234"
	channel := uint32(2)
	pubKey := []byte{1, 2, 3, 4}
	isFavorite := true
	if err := coreRepo.Upsert(ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{
			NodeID:          nodeID,
			LongName:        "Alpha",
			ShortName:       "ALPH",
			PublicKey:       pubKey,
			Channel:         &channel,
			BoardModel:      "T-Echo",
			FirmwareVersion: "2.5.1",
			IsFavorite:      &isFavorite,
			LastHeardAt:     now,
			UpdatedAt:       now,
		},
		FromPacket: false,
		Type:       domain.NodeUpdateTypeNodeInfoSnapshot,
	}, 50); err != nil {
		t.Fatalf("upsert node core: %v", err)
	}

	lat := 37.7749
	lon := -122.4194
	alt := int32(123)
	precision := uint32(15)
	if err := positionRepo.Upsert(ctx, domain.NodePositionUpdate{
		Position: domain.NodePosition{
			NodeID:                nodeID,
			Channel:               &channel,
			Latitude:              &lat,
			Longitude:             &lon,
			Altitude:              &alt,
			PositionPrecisionBits: &precision,
			PositionUpdatedAt:     now.Add(-2 * time.Minute),
			ObservedAt:            now,
			UpdatedAt:             now,
		},
		FromPacket: true,
		Type:       domain.NodeUpdateTypePositionPacket,
	}, 100); err != nil {
		t.Fatalf("upsert node position: %v", err)
	}

	battery := uint32(88)
	voltage := 4.2
	uptime := uint32(3600)
	channelUtil := 17.5
	airUtilTx := 2.3
	temp := 23.1
	if err := telemetryRepo.Upsert(ctx, domain.NodeTelemetryUpdate{
		Telemetry: domain.NodeTelemetry{
			NodeID:             nodeID,
			Channel:            &channel,
			BatteryLevel:       &battery,
			Voltage:            &voltage,
			UptimeSeconds:      &uptime,
			ChannelUtilization: &channelUtil,
			AirUtilTx:          &airUtilTx,
			Temperature:        &temp,
			ObservedAt:         now,
			UpdatedAt:          now,
		},
		FromPacket: true,
		Type:       domain.NodeUpdateTypeTelemetryPacket,
	}, 250); err != nil {
		t.Fatalf("upsert node telemetry: %v", err)
	}

	coreList, err := coreRepo.ListSortedByLastHeard(ctx)
	if err != nil {
		t.Fatalf("list node core: %v", err)
	}
	if len(coreList) != 1 {
		t.Fatalf("expected one core row, got %d", len(coreList))
	}
	if !bytes.Equal(coreList[0].PublicKey, pubKey) {
		t.Fatalf("expected public key to roundtrip, got %v", coreList[0].PublicKey)
	}
	if coreList[0].IsFavorite == nil || !*coreList[0].IsFavorite {
		t.Fatalf("expected favorite flag to roundtrip, got %v", coreList[0].IsFavorite)
	}

	positionList, err := positionRepo.ListLatest(ctx)
	if err != nil {
		t.Fatalf("list node position latest: %v", err)
	}
	if len(positionList) != 1 {
		t.Fatalf("expected one position latest row, got %d", len(positionList))
	}
	if positionList[0].Latitude == nil || *positionList[0].Latitude != lat {
		t.Fatalf("expected latitude to roundtrip, got %v", positionList[0].Latitude)
	}

	telemetryList, err := telemetryRepo.ListLatest(ctx)
	if err != nil {
		t.Fatalf("list node telemetry latest: %v", err)
	}
	if len(telemetryList) != 1 {
		t.Fatalf("expected one telemetry latest row, got %d", len(telemetryList))
	}
	if telemetryList[0].BatteryLevel == nil || *telemetryList[0].BatteryLevel != battery {
		t.Fatalf("expected battery to roundtrip, got %v", telemetryList[0].BatteryLevel)
	}

	history, err := identityRepo.ListHistoryByNodeID(ctx, domain.NodeHistoryQuery{
		NodeID: nodeID,
		Limit:  10,
		Order:  domain.SortDescending,
	})
	if err != nil {
		t.Fatalf("list identity history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("expected one identity history row, got %d", len(history))
	}

	// Repeating the same identity values should not add duplicate history entries.
	if err := coreRepo.Upsert(ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{
			NodeID:      nodeID,
			LongName:    "Alpha",
			ShortName:   "ALPH",
			PublicKey:   pubKey,
			LastHeardAt: now.Add(time.Second),
			UpdatedAt:   now.Add(time.Second),
		},
		FromPacket: true,
		Type:       domain.NodeUpdateTypeNodeInfoPacket,
	}, 50); err != nil {
		t.Fatalf("repeat upsert node core: %v", err)
	}
	history, err = identityRepo.ListHistoryByNodeID(ctx, domain.NodeHistoryQuery{
		NodeID: nodeID,
		Limit:  10,
		Order:  domain.SortDescending,
	})
	if err != nil {
		t.Fatalf("list identity history after duplicate upsert: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("expected duplicate identity update to be skipped, got %d rows", len(history))
	}
}

func TestNodeCoreRepo_Upsert_DoesNotPersistFavoriteFromNodeInfoPacket(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	repo := NewNodeCoreRepo(db)
	now := time.Now().UTC()
	nodeID := "!abcd1234"
	initialFavorite := true

	if err := repo.Upsert(ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{
			NodeID:      nodeID,
			IsFavorite:  &initialFavorite,
			LastHeardAt: now,
			UpdatedAt:   now,
		},
		FromPacket: false,
		Type:       domain.NodeUpdateTypeUnknown,
	}, 0); err != nil {
		t.Fatalf("seed node favorite: %v", err)
	}

	packetFavorite := false
	if err := repo.Upsert(ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{
			NodeID:      nodeID,
			IsFavorite:  &packetFavorite,
			LastHeardAt: now.Add(time.Second),
			UpdatedAt:   now.Add(time.Second),
		},
		FromPacket: true,
		Type:       domain.NodeUpdateTypeNodeInfoPacket,
	}, 0); err != nil {
		t.Fatalf("packet upsert node favorite: %v", err)
	}

	item, ok, err := repo.GetByNodeID(ctx, nodeID)
	if err != nil {
		t.Fatalf("get node by id: %v", err)
	}
	if !ok {
		t.Fatalf("expected node row")
	}
	if item.IsFavorite == nil || !*item.IsFavorite {
		t.Fatalf("expected favorite=true to be preserved, got %v", item.IsFavorite)
	}
}

func TestNodeCoreRepo_Upsert_PersistsFavoriteFromSnapshot(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	repo := NewNodeCoreRepo(db)
	now := time.Now().UTC()
	nodeID := "!abcd1234"
	initialFavorite := false

	if err := repo.Upsert(ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{
			NodeID:      nodeID,
			IsFavorite:  &initialFavorite,
			LastHeardAt: now,
			UpdatedAt:   now,
		},
		FromPacket: false,
		Type:       domain.NodeUpdateTypeUnknown,
	}, 0); err != nil {
		t.Fatalf("seed node favorite: %v", err)
	}

	snapshotFavorite := true
	if err := repo.Upsert(ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{
			NodeID:      nodeID,
			IsFavorite:  &snapshotFavorite,
			LastHeardAt: now.Add(time.Second),
			UpdatedAt:   now.Add(time.Second),
		},
		FromPacket: true,
		Type:       domain.NodeUpdateTypeNodeInfoSnapshot,
	}, 0); err != nil {
		t.Fatalf("snapshot upsert node favorite: %v", err)
	}

	item, ok, err := repo.GetByNodeID(ctx, nodeID)
	if err != nil {
		t.Fatalf("get node by id: %v", err)
	}
	if !ok {
		t.Fatalf("expected node row")
	}
	if item.IsFavorite == nil || !*item.IsFavorite {
		t.Fatalf("expected favorite=true from snapshot, got %v", item.IsFavorite)
	}
}

func TestNodeCoreRepo_ListSortedByLastHeard_IgnoresOutOfRangeRSSI(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	const outOfRangeRSSI = int64(1 << 40)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO nodes(node_id, long_name, short_name, last_heard_at, rssi, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)
	`, "!deadbeef", "Node", "NODE", now.UnixMilli(), outOfRangeRSSI, now.UnixMilli()); err != nil {
		t.Fatalf("seed node row: %v", err)
	}

	repo := NewNodeCoreRepo(db)
	items, err := repo.ListSortedByLastHeard(ctx)
	if err != nil {
		t.Fatalf("list node core: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected one core row, got %d", len(items))
	}
	if items[0].RSSI != nil {
		t.Fatalf("expected out-of-range rssi to be ignored, got %d", *items[0].RSSI)
	}
}

func TestNodeCoreRepo_ListSortedByLastHeard_AllowsNullIdentityColumns(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO nodes(node_id, long_name, short_name, last_heard_at, updated_at)
		VALUES(?, ?, ?, ?, ?)
	`, "!nullid", nil, nil, now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatalf("seed node row: %v", err)
	}

	repo := NewNodeCoreRepo(db)
	items, err := repo.ListSortedByLastHeard(ctx)
	if err != nil {
		t.Fatalf("list node core: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected one core row, got %d", len(items))
	}
	if items[0].LongName != "" {
		t.Fatalf("expected empty long name from NULL, got %q", items[0].LongName)
	}
	if items[0].ShortName != "" {
		t.Fatalf("expected empty short name from NULL, got %q", items[0].ShortName)
	}

	if err := repo.Upsert(ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{
			NodeID:      "!nullid",
			LastHeardAt: now.Add(time.Second),
			UpdatedAt:   now.Add(time.Second),
		},
		Type: domain.NodeUpdateTypeNodeInfoSnapshot,
	}, 10); err != nil {
		t.Fatalf("upsert node core with null identity snapshot: %v", err)
	}
}

func TestOpenMigratesV11ToV12AndBackfillsSplitTables(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "app.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	now := time.Now().UnixMilli()
	stmts := []string{
		`CREATE TABLE nodes (
			node_id TEXT PRIMARY KEY,
			long_name TEXT,
			short_name TEXT,
			public_key BLOB NULL,
			channel INTEGER NULL,
			latitude REAL NULL,
			longitude REAL NULL,
			altitude INTEGER NULL,
			precision_bits INTEGER NULL,
			battery_level INTEGER NULL,
			voltage REAL NULL,
			uptime_seconds INTEGER NULL,
			channel_utilization REAL NULL,
			air_util_tx REAL NULL,
			temperature REAL NULL,
			humidity REAL NULL,
			pressure REAL NULL,
			air_quality_index REAL NULL,
			power_voltage REAL NULL,
			power_current REAL NULL,
			board_model TEXT NULL,
			firmware_version TEXT NULL,
			device_role TEXT NULL,
			is_unmessageable INTEGER NULL,
			position_updated_at INTEGER NULL,
			last_heard_at INTEGER,
			rssi INTEGER NULL,
			snr REAL NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX nodes_last_heard_at_idx ON nodes(last_heard_at DESC);`,
		`INSERT INTO nodes(node_id, long_name, short_name, public_key, channel, latitude, longitude, altitude, precision_bits, battery_level, voltage, uptime_seconds, channel_utilization, air_util_tx, temperature, humidity, pressure, air_quality_index, power_voltage, power_current, board_model, firmware_version, device_role, is_unmessageable, position_updated_at, last_heard_at, rssi, snr, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		`PRAGMA user_version = 11;`,
	}
	for i, stmt := range stmts {
		if i == 2 {
			if _, err := db.ExecContext(ctx, stmt,
				"!00000001", "Alpha", "ALPH", []byte{9, 8, 7, 6}, 1,
				37.7, -122.4, 120, 14, 87, 4.2, 3600, 17.2, 2.1, 22.3, 44.1, 1002.3, 12.4, 5.1, 0.3,
				"T-Echo", "2.5.1", "ROUTER", 0, now-1000, now-500, -91, 6.2, now,
			); err != nil {
				_ = db.Close()
				t.Fatalf("seed v11 node row: %v", err)
			}

			continue
		}
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			t.Fatalf("seed v11 schema statement %d: %v", i, err)
		}
	}
	_ = db.Close()

	migrated, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open migrated db: %v", err)
	}
	defer func() { _ = migrated.Close() }()

	var version int
	if err := migrated.QueryRowContext(ctx, `PRAGMA user_version;`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version != 16 {
		t.Fatalf("expected schema version 16, got %d", version)
	}

	if hasColumn(t, migrated, "nodes", "latitude") {
		t.Fatalf("nodes table should not include latitude after split migration")
	}
	if !hasColumn(t, migrated, "nodes", "channel") {
		t.Fatalf("nodes table should keep channel after split migration")
	}
	if !hasColumn(t, migrated, "nodes", "is_favorite") {
		t.Fatalf("nodes table should include is_favorite after migration")
	}

	for _, table := range []string{
		"node_position_latest",
		"node_position_history",
		"node_telemetry_latest",
		"node_telemetry_history",
		"node_identity_history",
	} {
		if !hasTable(t, migrated, table) {
			t.Fatalf("expected table %s after migration", table)
		}
	}
	for _, column := range []string{"gas_resistance", "lux", "soil_temperature", "soil_moisture", "uv_lux", "radiation"} {
		if !hasColumn(t, migrated, "node_telemetry_latest", column) {
			t.Fatalf("node_telemetry_latest should include %s after migration", column)
		}
		if !hasColumn(t, migrated, "node_telemetry_history", column) {
			t.Fatalf("node_telemetry_history should include %s after migration", column)
		}
	}

	assertSingleTableRow(t, migrated, "node_position_latest")
	assertSingleTableRow(t, migrated, "node_position_history")
	assertSingleTableRow(t, migrated, "node_telemetry_latest")
	assertSingleTableRow(t, migrated, "node_telemetry_history")
	assertSingleTableRow(t, migrated, "node_identity_history")
}

func TestOpenMigratesV11ToV12_DoesNotBackfillPositionWithoutCoordinates(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "app.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	now := time.Now().UnixMilli()
	stmts := []string{
		`CREATE TABLE nodes (
			node_id TEXT PRIMARY KEY,
			long_name TEXT,
			short_name TEXT,
			public_key BLOB NULL,
			channel INTEGER NULL,
			latitude REAL NULL,
			longitude REAL NULL,
			altitude INTEGER NULL,
			precision_bits INTEGER NULL,
			battery_level INTEGER NULL,
			voltage REAL NULL,
			uptime_seconds INTEGER NULL,
			channel_utilization REAL NULL,
			air_util_tx REAL NULL,
			temperature REAL NULL,
			humidity REAL NULL,
			pressure REAL NULL,
			air_quality_index REAL NULL,
			power_voltage REAL NULL,
			power_current REAL NULL,
			board_model TEXT NULL,
			firmware_version TEXT NULL,
			device_role TEXT NULL,
			is_unmessageable INTEGER NULL,
			position_updated_at INTEGER NULL,
			last_heard_at INTEGER,
			rssi INTEGER NULL,
			snr REAL NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX nodes_last_heard_at_idx ON nodes(last_heard_at DESC);`,
		`INSERT INTO nodes(node_id, long_name, short_name, channel, altitude, precision_bits, position_updated_at, last_heard_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		`PRAGMA user_version = 11;`,
	}
	for i, stmt := range stmts {
		if i == 2 {
			if _, err := db.ExecContext(ctx, stmt,
				"!00000002", "Bravo", "BRAV", 2, 150, 12, now-2_000, now-1_000, now,
			); err != nil {
				_ = db.Close()
				t.Fatalf("seed v11 node row without coordinates: %v", err)
			}

			continue
		}
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			t.Fatalf("seed v11 schema statement %d: %v", i, err)
		}
	}
	_ = db.Close()

	migrated, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open migrated db: %v", err)
	}
	defer func() { _ = migrated.Close() }()

	var latestCount int
	if err := migrated.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_position_latest;`).Scan(&latestCount); err != nil {
		t.Fatalf("count node_position_latest: %v", err)
	}
	if latestCount != 0 {
		t.Fatalf("expected no node_position_latest rows without coordinates, got %d", latestCount)
	}

	var historyCount int
	if err := migrated.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_position_history;`).Scan(&historyCount); err != nil {
		t.Fatalf("count node_position_history: %v", err)
	}
	if historyCount != 0 {
		t.Fatalf("expected no node_position_history rows without coordinates, got %d", historyCount)
	}
}

func TestOpenMigratesV4ToV12(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "app.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	stmts := []string{
		`CREATE TABLE nodes (
			node_id TEXT PRIMARY KEY,
			long_name TEXT,
			short_name TEXT,
			battery_level INTEGER NULL,
			voltage REAL NULL,
			temperature REAL NULL,
			humidity REAL NULL,
			pressure REAL NULL,
			air_quality_index REAL NULL,
			power_voltage REAL NULL,
			power_current REAL NULL,
			board_model TEXT NULL,
			device_role TEXT NULL,
			is_unmessageable INTEGER NULL,
			last_heard_at INTEGER,
			rssi INTEGER NULL,
			snr REAL NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX nodes_last_heard_at_idx ON nodes(last_heard_at DESC);`,
		`CREATE TABLE messages (
			local_id INTEGER PRIMARY KEY AUTOINCREMENT,
			chat_key TEXT NOT NULL,
			device_message_id TEXT NULL,
			direction INTEGER NOT NULL,
			body TEXT NOT NULL,
			status INTEGER NOT NULL,
			at INTEGER NOT NULL,
			meta_json TEXT NULL
		);`,
		`PRAGMA user_version = 4;`,
	}
	for _, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			t.Fatalf("seed v4 schema: %v", err)
		}
	}
	_ = db.Close()

	migrated, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open migrated db: %v", err)
	}
	defer func() { _ = migrated.Close() }()

	var version int
	if err := migrated.QueryRowContext(ctx, `PRAGMA user_version;`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version != 16 {
		t.Fatalf("expected schema version 16, got %d", version)
	}
}

func hasTable(t *testing.T, db *sql.DB, tableName string) bool {
	t.Helper()
	var found string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, tableName).Scan(&found)

	return err == nil && found == tableName
}

func hasColumn(t *testing.T, db *sql.DB, tableName, columnName string) bool {
	t.Helper()
	rows, err := db.Query(`PRAGMA table_info(` + tableName + `);`)
	if err != nil {
		t.Fatalf("read table info for %s: %v", tableName, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			cid       int
			name      string
			typ       string
			notNull   int
			defaultV  sql.NullString
			primaryID int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultV, &primaryID); err != nil {
			t.Fatalf("scan table info for %s: %v", tableName, err)
		}
		if name == columnName {
			return true
		}
	}

	return false
}

func assertSingleTableRow(t *testing.T, db *sql.DB, tableName string) {
	t.Helper()
	const want = 1

	var got int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + tableName + `;`).Scan(&got); err != nil {
		t.Fatalf("count rows in %s: %v", tableName, err)
	}
	if got != want {
		t.Fatalf("unexpected %s row count: got %d want %d", tableName, got, want)
	}
}

func TestNodeCoreRepoUpsert_KeepsSignedFlag(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "app.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	repo := NewNodeCoreRepo(db)
	upsert := func(nodeID string, signed *bool) {
		t.Helper()
		update := domain.NodeCoreUpdate{
			Core: domain.NodeCore{NodeID: nodeID, HasXeddsaSigned: signed},
			Type: domain.NodeUpdateTypeNodeInfoSnapshot,
		}
		if err := repo.Upsert(ctx, update, 10); err != nil {
			t.Fatalf("upsert node: %v", err)
		}
	}
	yes, no := true, false
	upsert("!00000001", &yes)
	upsert("!00000001", &no)
	upsert("!00000001", nil)
	// False is not worth storing: it can't be told from unknown.
	upsert("!00000002", &no)
	_ = db.Close()

	db, err = Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer func() { _ = db.Close() }()
	repo = NewNodeCoreRepo(db)

	signed, _, err := repo.GetByNodeID(ctx, "!00000001")
	if err != nil || signed.HasXeddsaSigned == nil || !*signed.HasXeddsaSigned {
		t.Fatalf("flag lost: %v %v", signed.HasXeddsaSigned, err)
	}
	other, _, err := repo.GetByNodeID(ctx, "!00000002")
	if err != nil || other.HasXeddsaSigned != nil {
		t.Fatalf("unexpected flag: %v %v", other.HasXeddsaSigned, err)
	}
}

func TestOpenMigratesV15ToV16(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "app.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	stmts := []string{
		`CREATE TABLE nodes (
			node_id TEXT PRIMARY KEY,
			long_name TEXT,
			short_name TEXT,
			public_key BLOB NULL,
			channel INTEGER NULL,
			board_model TEXT NULL,
			firmware_version TEXT NULL,
			device_role TEXT NULL,
			is_unmessageable INTEGER NULL,
			is_favorite INTEGER NULL,
			last_heard_at INTEGER,
			rssi INTEGER NULL,
			snr REAL NULL,
			updated_at INTEGER NOT NULL
		);`,
		`INSERT INTO nodes(node_id, long_name, is_favorite, last_heard_at, updated_at) VALUES('!00000001', 'Alpha', 1, 1000, 1000);`,
		`PRAGMA user_version = 15;`,
	}
	for _, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			t.Fatalf("seed v15 schema: %v", err)
		}
	}
	_ = db.Close()

	migrated, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open migrated db: %v", err)
	}
	defer func() { _ = migrated.Close() }()

	var version int
	if err := migrated.QueryRowContext(ctx, `PRAGMA user_version;`).Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version != 16 {
		t.Fatalf("expected schema version 16, got %d", version)
	}
	node, found, err := NewNodeCoreRepo(migrated).GetByNodeID(ctx, "!00000001")
	if err != nil || !found {
		t.Fatalf("load old node: %v %v", found, err)
	}
	if node.LongName != "Alpha" || node.IsFavorite == nil || !*node.IsFavorite || node.HasXeddsaSigned != nil {
		t.Fatalf("unexpected old node: %+v", node)
	}
}

func TestNodeCoreRepoUpsert_SignedFlagFollowsPublicKey(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	repo := NewNodeCoreRepo(db)
	yes, no := true, false

	for i, c := range []struct {
		name   string
		key    []byte
		signed *bool
		want   bool
	}{
		{"same key", []byte("old"), nil, true},
		{"no key", nil, nil, true},
		{"other key", []byte("new"), nil, false},
		{"other key, false", []byte("new"), &no, false},
		{"other key with signed", []byte("new"), &yes, true},
	} {
		nodeID := fmt.Sprintf("!%08x", i+1)
		for _, core := range []domain.NodeCore{
			{NodeID: nodeID, PublicKey: []byte("old"), HasXeddsaSigned: &yes},
			{NodeID: nodeID, PublicKey: c.key, HasXeddsaSigned: c.signed},
		} {
			update := domain.NodeCoreUpdate{Core: core, Type: domain.NodeUpdateTypeNodeInfoSnapshot}
			if err := repo.Upsert(ctx, update, 10); err != nil {
				t.Fatalf("%s: upsert: %v", c.name, err)
			}
		}
		node, _, err := repo.GetByNodeID(ctx, nodeID)
		if err != nil {
			t.Fatalf("%s: load: %v", c.name, err)
		}
		got := node.HasXeddsaSigned
		if c.want && (got == nil || !*got) || !c.want && got != nil {
			t.Errorf("%s: flag %v", c.name, got)
		}
	}
}

func TestNodeCoreRepoUpsert_SignedPacketOnlySetsFlag(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()
	repo := NewNodeCoreRepo(db)
	heard := time.UnixMilli(1000)
	if err := repo.Upsert(ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{NodeID: "!00000001", LongName: "Alpha", LastHeardAt: heard, UpdatedAt: heard},
		Type: domain.NodeUpdateTypeNodeInfoSnapshot,
	}, 10); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	yes := true
	for _, nodeID := range []string{"!00000001", "!00000002"} {
		if err := repo.Upsert(ctx, domain.NodeCoreUpdate{
			Core: domain.NodeCore{NodeID: nodeID, HasXeddsaSigned: &yes, UpdatedAt: time.UnixMilli(2000)},
			Type: domain.NodeUpdateTypeSignedPacket,
		}, 10); err != nil {
			t.Fatalf("mark %s: %v", nodeID, err)
		}
	}

	node, _, err := repo.GetByNodeID(ctx, "!00000001")
	if err != nil || node.HasXeddsaSigned == nil || node.LongName != "Alpha" || !node.LastHeardAt.Equal(heard) {
		t.Fatalf("unexpected node: %+v %v", node, err)
	}
	if _, found, err := repo.GetByNodeID(ctx, "!00000002"); err != nil || found {
		t.Fatalf("an unknown node was added: %v %v", found, err)
	}
}
