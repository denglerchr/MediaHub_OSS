// implements GetDatabase, GetDatabases, GetDatabaseStats,DeleteDatabase, CreateDatabase,
// UpdateDatabase, UpdateDatabaseLastHkRun

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
	"mediahub_oss/internal/shared/customerrors"
	"mediahub_oss/internal/shared/ulid"
	"strings"

	"github.com/Masterminds/squirrel"
)

// CreateDatabase inserts the database metadata and dynamically provisions its dedicated entry table.
func (r *SQLiteRepository) CreateDatabase(ctx context.Context, db repo.Database) (repo.Database, error) {
	// Validation and assigning default values
	if !safeNameRegex.MatchString(db.Name) {
		return repo.Database{}, fmt.Errorf("%w: database name contains invalid characters", customerrors.ErrInvalidName)
	}

	// Generate ULID if not provided by the handler
	if db.ID.IsZero() {
		db.ID = ulid.New()
	}

	var hkLastRunMs int64 = 0
	if !db.Housekeeping.LastHkRun.IsZero() {
		hkLastRunMs = db.Housekeeping.LastHkRun.UnixMilli()
	}

	// Assign sequential IDs for custom fields if not set or just force sequential
	for i := range db.CustomFields {
		if repo.IsReservedCustomFieldName(db.CustomFields[i].Name) {
			return repo.Database{}, fmt.Errorf("%w: custom field name %q is reserved", customerrors.ErrValidation, db.CustomFields[i].Name)
		}
		db.CustomFields[i].ID = i
	}

	// 1. Generate the dynamic schema and index queries using the ID instead of Name
	createTableSQL, err := r.BuildDynamicTableSchema(db.ID, db.CustomFields)
	if err != nil {
		return repo.Database{}, fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
	}
	indexSQLs := BuildIndexesSQL(db.ID, db.CustomFields)

	// 2. Execute within a transaction
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.Database{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Insert metadata into the main databases table (without custom_fields column)
	query, args, err := r.Builder.Insert("databases").
		Columns(
			"id", "name",
			"hk_interval", "hk_disk_space", "hk_max_age",
			"image_allowed", "image_create_preview", "image_auto_conversion",
			"audio_allowed", "audio_create_preview", "audio_auto_conversion",
			"video_allowed", "video_create_preview", "video_auto_conversion",
			"generic_allowed",
			"n_max_queued", "hk_last_run",
		).
		Values(
			db.ID,
			db.Name,
			db.Housekeeping.Interval.Milliseconds(), // Converted to ms
			db.Housekeeping.DiskSpace,
			db.Housekeeping.MaxAge.Milliseconds(), // Converted to ms
			db.Config.Image.Allowed,
			db.Config.Image.CreatePreview,
			db.Config.Image.AutoConversion,
			db.Config.Audio.Allowed,
			db.Config.Audio.CreatePreview,
			db.Config.Audio.AutoConversion,
			db.Config.Video.Allowed,
			db.Config.Video.CreatePreview,
			db.Config.Video.AutoConversion,
			db.Config.Generic.Allowed,
			db.NMaxQueued,
			hkLastRunMs,
		).
		ToSql()
	if err != nil {
		return repo.Database{}, fmt.Errorf("failed to build insert query: %w", err)
	}

	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		// SQLite error 19 is UNIQUE constraint failed, meaning database name already exists
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return repo.Database{}, customerrors.ErrDatabaseExists
		}
		return repo.Database{}, fmt.Errorf("failed to insert database record: %w", err)
	}

	// Insert custom fields
	for _, cf := range db.CustomFields {
		datatype := cf.Type.String()
		cfQuery, cfArgs, err := r.Builder.Insert("database_custom_fields").
			Columns("database_id", "field_id", "name", "type", "is_indexed").
			Values(db.ID, cf.ID, cf.Name, datatype, cf.IsIndexed).
			ToSql()
		if err != nil {
			return repo.Database{}, fmt.Errorf("failed to build custom field insert query: %w", err)
		}
		if _, err := tx.ExecContext(ctx, cfQuery, cfArgs...); err != nil {
			return repo.Database{}, fmt.Errorf("failed to insert custom field: %w", err)
		}
	}

	// Provision the dynamic entry table
	if _, err := tx.ExecContext(ctx, createTableSQL); err != nil {
		return repo.Database{}, fmt.Errorf("failed to create dynamic table: %w", err)
	}

	// Create supporting indexes
	for _, idxSQL := range indexSQLs {
		if _, err := tx.ExecContext(ctx, idxSQL); err != nil {
			return repo.Database{}, fmt.Errorf("failed to create index: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return repo.Database{}, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return db, nil
}

// GetDatabase retrieves a single database configuration by its ULID.
func (r *SQLiteRepository) GetDatabase(ctx context.Context, dbID repo.ULID) (repo.Database, error) {
	query, args, err := r.Builder.Select(sqlutil.DatabaseSelectColumns...).
		From("databases").
		Where(squirrel.Eq{"id": dbID}).
		ToSql()
	if err != nil {
		return repo.Database{}, fmt.Errorf("failed to build select query: %w", err)
	}

	row := r.DB.QueryRowContext(ctx, query, args...)
	db, err := sqlutil.ScanDatabaseRow(row)
	if err != nil {
		return repo.Database{}, err
	}

	// Load custom fields
	cfs, err := r.getCustomFields(ctx, db.ID)
	if err != nil {
		return repo.Database{}, err
	}
	db.CustomFields = cfs

	return db, nil
}

// GetDatabases retrieves all available database configurations.
func (r *SQLiteRepository) GetDatabases(ctx context.Context) ([]repo.Database, error) {
	query, args, err := r.Builder.Select(sqlutil.DatabaseSelectColumns...).
		From("databases").
		OrderBy("LOWER(name) ASC", "name ASC", "id ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build select query: %w", err)
	}

	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}
	defer rows.Close()

	var databases []repo.Database
	for rows.Next() {
		db, err := sqlutil.ScanDatabaseRow(rows)
		if err != nil {
			return nil, err
		}
		databases = append(databases, db)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error: %w", err)
	}
	rows.Close()

	if len(databases) == 0 {
		return databases, nil
	}

	// Fetch all custom fields and group them by database ID
	cfQuery, cfArgs, err := r.Builder.Select("database_id", "field_id", "name", "type", "is_indexed").
		From("database_custom_fields").
		OrderBy("database_id", "field_id").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build custom fields select: %w", err)
	}

	cfRows, err := r.DB.QueryContext(ctx, cfQuery, cfArgs...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute custom fields query: %w", err)
	}
	defer cfRows.Close()

	cfMap := make(map[repo.ULID][]repo.CustomFieldDef)
	for cfRows.Next() {
		var dbID repo.ULID
		var cf repo.CustomFieldDef
		if err := cfRows.Scan(&dbID, &cf.ID, &cf.Name, &cf.Type, &cf.IsIndexed); err != nil {
			return nil, fmt.Errorf("failed to scan custom field: %w", err)
		}
		cfMap[dbID] = append(cfMap[dbID], cf)
	}
	if err := cfRows.Err(); err != nil {
		return nil, fmt.Errorf("custom fields row iteration error: %w", err)
	}

	for i := range databases {
		if cfs, ok := cfMap[databases[i].ID]; ok {
			databases[i].CustomFields = cfs
		} else {
			databases[i].CustomFields = []repo.CustomFieldDef{}
		}
	}

	return databases, nil
}

// UpdateDatabase updates the mutable configuration fields of a database, including its name.
func (r *SQLiteRepository) UpdateDatabase(ctx context.Context, db repo.Database) (repo.Database, error) {
	if !safeNameRegex.MatchString(db.Name) {
		return repo.Database{}, fmt.Errorf("%w: database name contains invalid characters", customerrors.ErrInvalidName)
	}

	var hkLastRunMs int64 = 0
	if !db.Housekeeping.LastHkRun.IsZero() {
		hkLastRunMs = db.Housekeeping.LastHkRun.UnixMilli()
	}

	query, args, err := r.Builder.Update("databases").
		Set("name", db.Name).                                        // We can now safely update the name!
		Set("hk_interval", db.Housekeeping.Interval.Milliseconds()). // Converted to ms
		Set("hk_disk_space", db.Housekeeping.DiskSpace).
		Set("hk_max_age", db.Housekeeping.MaxAge.Milliseconds()). // Converted to ms
		Set("hk_last_run", hkLastRunMs).
		Set("image_allowed", db.Config.Image.Allowed).
		Set("image_create_preview", db.Config.Image.CreatePreview).
		Set("image_auto_conversion", db.Config.Image.AutoConversion).
		Set("audio_allowed", db.Config.Audio.Allowed).
		Set("audio_create_preview", db.Config.Audio.CreatePreview).
		Set("audio_auto_conversion", db.Config.Audio.AutoConversion).
		Set("video_allowed", db.Config.Video.Allowed).
		Set("video_create_preview", db.Config.Video.CreatePreview).
		Set("video_auto_conversion", db.Config.Video.AutoConversion).
		Set("generic_allowed", db.Config.Generic.Allowed).
		Set("n_max_queued", db.NMaxQueued).
		Where(squirrel.Eq{"id": db.ID}).
		ToSql()
	if err != nil {
		return repo.Database{}, fmt.Errorf("failed to build update query: %w", err)
	}

	res, err := r.DB.ExecContext(ctx, query, args...)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return repo.Database{}, customerrors.ErrDatabaseExists
		}
		return repo.Database{}, fmt.Errorf("failed to execute update: %w", err)
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return repo.Database{}, customerrors.ErrNotFound
	}

	return r.GetDatabase(ctx, db.ID)
}

// UpdateDatabaseStats overwrites the denormalized statistics of a database.
// It is intended for reconciliation tooling (e.g. 'mediahub recovery') that has
// recomputed the true values; regular configuration updates must not use it or
// concurrent entry operations would lose their statistics deltas.
func (r *SQLiteRepository) UpdateDatabaseStats(ctx context.Context, dbID repo.ULID, stats repo.DatabaseStats) error {
	query, args, err := r.Builder.Update("databases").
		Set("entry_count", stats.EntryCount).
		Set("total_disk_space_bytes", stats.TotalDiskSpaceBytes).
		Set("queued_count", stats.QueuedCount).
		Where(squirrel.Eq{"id": dbID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build stats update query: %w", err)
	}

	res, err := r.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to update database stats: %w", err)
	}
	if rowsAffected, _ := res.RowsAffected(); rowsAffected == 0 {
		return customerrors.ErrNotFound
	}
	return nil
}

// DeleteDatabase permanently removes a database, its entries table, and cascades to permissions.
func (r *SQLiteRepository) DeleteDatabase(ctx context.Context, dbID repo.ULID) error {
	r.cfMu.Lock()
	defer r.cfMu.Unlock()

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Drop the dynamic entry table using the ULID
	dropTableSQL := fmt.Sprintf(`DROP TABLE IF EXISTS "entries_%s"`, dbID.String())
	if _, err := tx.ExecContext(ctx, dropTableSQL); err != nil {
		return fmt.Errorf("failed to drop dynamic table: %w", err)
	}

	// Delete from the main metadata table (permissions cascade automatically)
	query, args, err := r.Builder.Delete("databases").Where(squirrel.Eq{"id": dbID}).ToSql()
	if err != nil {
		return fmt.Errorf("failed to build delete query: %w", err)
	}

	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to delete database record: %w", err)
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return customerrors.ErrNotFound
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	// Invalidate custom fields cache for the deleted database under cfMu
	r.Cache.Delete(customFieldsCacheKey(dbID))

	return nil
}

// GetDatabaseStats retrieves live statistics for a specific database by its ID.
func (r *SQLiteRepository) GetDatabaseStats(ctx context.Context, dbID repo.ULID) (repo.DatabaseStats, error) {
	query, args, err := r.Builder.Select("entry_count", "total_disk_space_bytes", "queued_count").
		From("databases").
		Where(squirrel.Eq{"id": dbID}).
		ToSql()
	if err != nil {
		return repo.DatabaseStats{}, fmt.Errorf("failed to build select query: %w", err)
	}

	var stats repo.DatabaseStats
	err = r.DB.QueryRowContext(ctx, query, args...).Scan(&stats.EntryCount, &stats.TotalDiskSpaceBytes, &stats.QueuedCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseStats{}, customerrors.ErrNotFound
		}
		return repo.DatabaseStats{}, fmt.Errorf("failed to query database stats: %w", err)
	}

	return stats, nil
}

// GetDatabaseULIDsWithQueuedEntries retrieves all database ULIDs that currently have queued_count > 0.
func (r *SQLiteRepository) GetDatabaseULIDsWithQueuedEntries(ctx context.Context) ([]repo.ULID, error) {
	query, args, err := r.Builder.Select("id").
		From("databases").
		Where(squirrel.Gt{"queued_count": 0}).
		OrderBy("id ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build select query: %w", err)
	}

	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}
	defer rows.Close()

	var ulids []repo.ULID
	for rows.Next() {
		var id repo.ULID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan database id: %w", err)
		}
		ulids = append(ulids, id)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error: %w", err)
	}

	return ulids, nil
}

