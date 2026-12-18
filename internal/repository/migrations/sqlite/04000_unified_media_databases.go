package sqlitemigrations

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

type legacyDatabaseRow04000 struct {
	id             string
	contentType    string
	createPreview  bool
	autoConversion string
}

type legacyCustomField04000 struct {
	id        int
	fieldType string
	isIndexed bool
}

func up04000(ctx context.Context, tx *sql.Tx) error {
	// 1. Reject upgrade if any database defines a custom field colliding with new unified standard/media columns.
	var collisionCount int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM database_custom_fields
		WHERE LOWER(TRIM(name)) IN ('media_type', 'width', 'height', 'duration', 'channels')
	`).Scan(&collisionCount); err != nil {
		return fmt.Errorf("failed to check custom field collisions for unified media columns: %w", err)
	}
	if collisionCount > 0 {
		return fmt.Errorf("cannot migrate to unified schema: %d database(s) have a custom field named media_type/width/height/duration/channels, which are reserved standard columns; please rename or remove them before upgrading", collisionCount)
	}

	// 2. Snapshot all existing databases and their legacy content_type/config settings.
	dbs, err := loadLegacyDatabases04000(ctx, tx)
	if err != nil {
		return err
	}

	// 3. Rebuild every existing dynamic entries_<id> table to the unified schema.
	for _, db := range dbs {
		if err := migrateDynamicEntryTable04000(ctx, tx, db); err != nil {
			return err
		}
	}

	// 4. Add the 10 typed per-media-type config columns to databases, backfill, and drop legacy columns.
	if err := migrateDatabasesTable04000(ctx, tx, dbs); err != nil {
		return err
	}

	return verifyForeignKeys03006(ctx, tx)
}

func down04000(ctx context.Context, tx *sql.Tx) error {
	var dbCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM databases`).Scan(&dbCount); err != nil {
		return fmt.Errorf("failed to count databases for 04000 downgrade check: %w", err)
	}
	if dbCount > 0 {
		return fmt.Errorf("irreversible migration: 04000 cannot be downgraded while %d database(s) exist", dbCount)
	}

	stmts := []string{
		`ALTER TABLE databases ADD COLUMN content_type TEXT NOT NULL DEFAULT 'image';`,
		`ALTER TABLE databases ADD COLUMN create_preview BOOLEAN NOT NULL DEFAULT 0;`,
		`ALTER TABLE databases ADD COLUMN auto_conversion TEXT NOT NULL DEFAULT 'none';`,
		`ALTER TABLE databases DROP COLUMN image_allowed;`,
		`ALTER TABLE databases DROP COLUMN image_create_preview;`,
		`ALTER TABLE databases DROP COLUMN image_auto_conversion;`,
		`ALTER TABLE databases DROP COLUMN audio_allowed;`,
		`ALTER TABLE databases DROP COLUMN audio_create_preview;`,
		`ALTER TABLE databases DROP COLUMN audio_auto_conversion;`,
		`ALTER TABLE databases DROP COLUMN video_allowed;`,
		`ALTER TABLE databases DROP COLUMN video_create_preview;`,
		`ALTER TABLE databases DROP COLUMN video_auto_conversion;`,
		`ALTER TABLE databases DROP COLUMN generic_allowed;`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("failed to downgrade 04000 (%s): %w", stmt, err)
		}
	}
	return nil
}

func loadLegacyDatabases04000(ctx context.Context, tx *sql.Tx) ([]legacyDatabaseRow04000, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, content_type, create_preview, auto_conversion FROM databases`)
	if err != nil {
		return nil, fmt.Errorf("failed to query legacy databases: %w", err)
	}
	defer rows.Close()

	var dbs []legacyDatabaseRow04000
	for rows.Next() {
		var d legacyDatabaseRow04000
		if err := rows.Scan(&d.id, &d.contentType, &d.createPreview, &d.autoConversion); err != nil {
			return nil, fmt.Errorf("failed to scan legacy database row: %w", err)
		}
		dbs = append(dbs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("legacy databases iteration error: %w", err)
	}
	return dbs, nil
}

func mapLegacyContentTypeCode04000(contentType string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image":
		return 1, nil
	case "audio":
		return 2, nil
	case "video":
		return 3, nil
	case "file":
		return 4, nil
	default:
		return 0, fmt.Errorf("unsupported legacy content_type %q during 04000 migration", contentType)
	}
}

func migrateDynamicEntryTable04000(ctx context.Context, tx *sql.Tx, db legacyDatabaseRow04000) error {
	tableName := "entries_" + db.id
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)`, tableName).Scan(&exists); err != nil {
		return fmt.Errorf("failed to check table %s: %w", tableName, err)
	}
	if !exists {
		return nil
	}

	mtCode, err := mapLegacyContentTypeCode04000(db.contentType)
	if err != nil {
		return fmt.Errorf("database %s: %w", db.id, err)
	}

	existingCols, err := readTableColumns04000(ctx, tx, tableName)
	if err != nil {
		return err
	}
	cfs, err := loadCustomFields04000(ctx, tx, db.id)
	if err != nil {
		return err
	}

	newTableName := tableName + "_new"
	var ddl strings.Builder
	ddl.WriteString(fmt.Sprintf(`CREATE TABLE "%s" (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	timestamp BIGINT NOT NULL,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL,
	filesize INTEGER NOT NULL,
	preview_filesize INTEGER NOT NULL,
	filename TEXT NOT NULL DEFAULT '',
	status INTEGER NOT NULL DEFAULT 0 CHECK(status IN (0, 1, 2, 3, 4)),
	mime_type TEXT NOT NULL,
	media_type INTEGER NOT NULL CHECK(media_type IN (1, 2, 3, 4)),
	width INTEGER,
	height INTEGER,
	duration REAL,
	channels INTEGER`, newTableName))

	destCols := []string{
		"id", "timestamp", "created_at", "updated_at",
		"filesize", "preview_filesize", "filename", "status",
		"mime_type", "media_type", "width", "height", "duration", "channels",
	}
	srcExprs := []string{
		"id", "timestamp", "created_at", "updated_at",
		"filesize", "preview_filesize", "filename", "status",
		"mime_type",
		fmt.Sprintf("%d", mtCode),
		nullableColExpr04000(existingCols, "width"),
		nullableColExpr04000(existingCols, "height"),
		nullableColExpr04000(existingCols, "duration"),
		nullableColExpr04000(existingCols, "channels"),
	}

	for _, cf := range cfs {
		switch cf.fieldType {
		case "TEXT", "INTEGER", "REAL", "BOOLEAN":
			col := fmt.Sprintf("cf_%d", cf.id)
			ddl.WriteString(fmt.Sprintf(",\n\t\"%s\" %s", col, cf.fieldType))
			destCols = append(destCols, fmt.Sprintf(`"%s"`, col))
			srcExprs = append(srcExprs, nullableColExpr04000(existingCols, col))
		case "COORDINATE":
			latCol := fmt.Sprintf("cf_%d_lat", cf.id)
			lngCol := fmt.Sprintf("cf_%d_lng", cf.id)
			ddl.WriteString(fmt.Sprintf(",\n\t\"%s\" REAL,\n\t\"%s\" REAL", latCol, lngCol))
			destCols = append(destCols, fmt.Sprintf(`"%s"`, latCol), fmt.Sprintf(`"%s"`, lngCol))
			srcExprs = append(srcExprs, nullableColExpr04000(existingCols, latCol), nullableColExpr04000(existingCols, lngCol))
		default:
			return fmt.Errorf("unsupported custom field type %q in database %s", cf.fieldType, db.id)
		}
	}
	ddl.WriteString("\n);")

	if _, err := tx.ExecContext(ctx, ddl.String()); err != nil {
		return fmt.Errorf("failed to create unified table %s: %w", newTableName, err)
	}

	copySQL := fmt.Sprintf(
		`INSERT INTO "%s" (%s) SELECT %s FROM "%s";`,
		newTableName,
		strings.Join(destCols, ", "),
		strings.Join(srcExprs, ", "),
		tableName,
	)
	if _, err := tx.ExecContext(ctx, copySQL); err != nil {
		return fmt.Errorf("failed to copy entries into %s: %w", newTableName, err)
	}

	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`DROP TABLE "%s";`, tableName)); err != nil {
		return fmt.Errorf("failed to drop old table %s: %w", tableName, err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE "%s" RENAME TO "%s";`, newTableName, tableName)); err != nil {
		return fmt.Errorf("failed to rename %s: %w", newTableName, err)
	}

	indexSQLs := []string{
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_time" ON "%s"(timestamp);`, db.id, tableName),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_status" ON "%s"(status);`, db.id, tableName),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_created" ON "%s"(created_at);`, db.id, tableName),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_updated" ON "%s"(updated_at);`, db.id, tableName),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_media_type_time" ON "%s"(media_type, timestamp);`, db.id, tableName),
	}
	for _, cf := range cfs {
		if !cf.isIndexed {
			continue
		}
		if cf.fieldType == "COORDINATE" {
			indexSQLs = append(indexSQLs, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_cf_%d" ON "%s"("cf_%d_lat", "cf_%d_lng");`, db.id, cf.id, tableName, cf.id, cf.id))
		} else {
			indexSQLs = append(indexSQLs, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_cf_%d" ON "%s"("cf_%d");`, db.id, cf.id, tableName, cf.id))
		}
	}

	for _, idxSQL := range indexSQLs {
		if _, err := tx.ExecContext(ctx, idxSQL); err != nil {
			return fmt.Errorf("failed to recreate index on %s: %w", tableName, err)
		}
	}

	return nil
}

func readTableColumns04000(ctx context.Context, tx *sql.Tx, tableName string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info("%s");`, tableName))
	if err != nil {
		return nil, fmt.Errorf("failed to read table_info for %s: %w", tableName, err)
	}
	defer rows.Close()

	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return nil, fmt.Errorf("failed to scan table_info for %s: %w", tableName, err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("table_info iteration error for %s: %w", tableName, err)
	}
	return cols, nil
}

func loadCustomFields04000(ctx context.Context, tx *sql.Tx, dbID string) ([]legacyCustomField04000, error) {
	rows, err := tx.QueryContext(ctx, `SELECT field_id, type, is_indexed FROM database_custom_fields WHERE database_id = ? ORDER BY field_id ASC`, dbID)
	if err != nil {
		return nil, fmt.Errorf("failed to load custom fields for %s: %w", dbID, err)
	}
	defer rows.Close()

	var cfs []legacyCustomField04000
	for rows.Next() {
		var cf legacyCustomField04000
		if err := rows.Scan(&cf.id, &cf.fieldType, &cf.isIndexed); err != nil {
			return nil, fmt.Errorf("failed to scan custom field for %s: %w", dbID, err)
		}
		cfs = append(cfs, cf)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("custom fields iteration error for %s: %w", dbID, err)
	}
	return cfs, nil
}

func nullableColExpr04000(existingCols map[string]bool, col string) string {
	if existingCols[col] {
		return fmt.Sprintf(`"%s"`, col)
	}
	return "NULL"
}

func migrateDatabasesTable04000(ctx context.Context, tx *sql.Tx, dbs []legacyDatabaseRow04000) error {
	addCols := []string{
		`ALTER TABLE databases ADD COLUMN image_allowed BOOLEAN NOT NULL DEFAULT 1;`,
		`ALTER TABLE databases ADD COLUMN image_create_preview BOOLEAN NOT NULL DEFAULT 1;`,
		`ALTER TABLE databases ADD COLUMN image_auto_conversion VARCHAR(32) NOT NULL DEFAULT '';`,
		`ALTER TABLE databases ADD COLUMN audio_allowed BOOLEAN NOT NULL DEFAULT 1;`,
		`ALTER TABLE databases ADD COLUMN audio_create_preview BOOLEAN NOT NULL DEFAULT 1;`,
		`ALTER TABLE databases ADD COLUMN audio_auto_conversion VARCHAR(32) NOT NULL DEFAULT '';`,
		`ALTER TABLE databases ADD COLUMN video_allowed BOOLEAN NOT NULL DEFAULT 1;`,
		`ALTER TABLE databases ADD COLUMN video_create_preview BOOLEAN NOT NULL DEFAULT 1;`,
		`ALTER TABLE databases ADD COLUMN video_auto_conversion VARCHAR(32) NOT NULL DEFAULT '';`,
		`ALTER TABLE databases ADD COLUMN generic_allowed BOOLEAN NOT NULL DEFAULT 1;`,
	}
	for _, stmt := range addCols {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("failed to add column to databases (%s): %w", stmt, err)
		}
	}

	for _, db := range dbs {
		autoConv := strings.TrimSpace(db.autoConversion)
		if strings.EqualFold(autoConv, "none") {
			autoConv = ""
		}

		var imgAllow, imgPrev bool
		var imgConv string
		var audAllow, audPrev bool
		var audConv string
		var vidAllow, vidPrev bool
		var vidConv string
		var genAllow bool

		switch strings.ToLower(strings.TrimSpace(db.contentType)) {
		case "image":
			imgAllow, imgPrev, imgConv = true, db.createPreview, autoConv
		case "audio":
			audAllow, audPrev, audConv = true, db.createPreview, autoConv
		case "video":
			vidAllow, vidPrev, vidConv = true, db.createPreview, autoConv
		case "file":
			genAllow = true
		default:
			return fmt.Errorf("unsupported legacy content_type %q for database %s", db.contentType, db.id)
		}

		_, err := tx.ExecContext(ctx, `
			UPDATE databases SET
				image_allowed = ?, image_create_preview = ?, image_auto_conversion = ?,
				audio_allowed = ?, audio_create_preview = ?, audio_auto_conversion = ?,
				video_allowed = ?, video_create_preview = ?, video_auto_conversion = ?,
				generic_allowed = ?
			WHERE id = ?`,
			imgAllow, imgPrev, imgConv,
			audAllow, audPrev, audConv,
			vidAllow, vidPrev, vidConv,
			genAllow,
			db.id,
		)
		if err != nil {
			return fmt.Errorf("failed to backfill database %s config: %w", db.id, err)
		}
	}

	dropCols := []string{
		`ALTER TABLE databases DROP COLUMN content_type;`,
		`ALTER TABLE databases DROP COLUMN create_preview;`,
		`ALTER TABLE databases DROP COLUMN auto_conversion;`,
	}
	for _, stmt := range dropCols {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("failed to drop legacy column from databases (%s): %w", stmt, err)
		}
	}

	return nil
}
