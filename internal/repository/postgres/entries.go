package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Masterminds/squirrel"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
	"mediahub_oss/internal/shared/customerrors"
)

// CreateEntry inserts a new entry into the database's specific table and updates global stats.
func (r *PostgresRepository) CreateEntry(ctx context.Context, db repo.Database, entry repo.Entry) (repo.Entry, error) {
	mediaType := entry.MediaType
	if !mediaType.IsValid() {
		mediaType = media.ClassifyMimeType(entry.MimeType)
	}
	if !db.Config.IsAllowed(mediaType) {
		return repo.Entry{}, customerrors.ErrBadMimeType
	}
	entry.MediaType = mediaType
	entry.MediaFields = entry.MediaFields.RestrictTo(mediaType)

	dbNowExpr := squirrel.Expr("(EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT")

	insertData := map[string]any{
		"created_at":       dbNowExpr,
		"updated_at":       dbNowExpr,
		"filesize":         entry.Size,
		"preview_filesize": entry.PreviewSize,
		"filename":         entry.FileName,
		"status":           entry.Status,
		"media_type":       uint8(mediaType),
		"mime_type":        entry.MimeType,
	}

	if !entry.Timestamp.IsZero() {
		insertData["timestamp"] = entry.Timestamp.UnixMilli()
	} else {
		insertData["timestamp"] = dbNowExpr
	}

	hasExplicitID := entry.ID > 0
	if hasExplicitID {
		insertData["id"] = entry.ID
	}

	sqlutil.SetMediaFields(insertData, entry.MediaFields)
	if err := mapCustomFieldsToPostgresColumns(db.CustomFields, entry.CustomFields, insertData); err != nil {
		return repo.Entry{}, err
	}

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	tableName := fmt.Sprintf(`"entries_%s"`, db.ID)
	insertQuery, args, err := r.Builder.Insert(tableName).
		SetMap(insertData).
		Suffix("RETURNING id, timestamp, created_at, updated_at").
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build insert query: %w", err)
	}

	var tsMillis, createdMillis, updatedMillis int64
	if err := tx.QueryRowContext(ctx, insertQuery, args...).Scan(&entry.ID, &tsMillis, &createdMillis, &updatedMillis); err != nil {
		if isPQUniqueViolation(err) {
			return repo.Entry{}, customerrors.ErrConflict
		}
		return repo.Entry{}, fmt.Errorf("failed to insert entry and scan returning fields: %w", err)
	}

	entry.Timestamp = time.UnixMilli(tsMillis)
	entry.CreatedAt = time.UnixMilli(createdMillis)
	entry.UpdatedAt = time.UnixMilli(updatedMillis)

	if hasExplicitID {
		// Synchronize the sequence so subsequent auto-generated IDs don't collide
		seqQuery := fmt.Sprintf(
			`SELECT setval(pg_get_serial_sequence('%s', 'id'), GREATEST((SELECT COALESCE(MAX(id), 1) FROM %s), $1))`,
			tableName, tableName,
		)
		if _, err := tx.ExecContext(ctx, seqQuery, entry.ID); err != nil {
			return repo.Entry{}, fmt.Errorf("failed to synchronize sequence: %w", err)
		}
	}

	totalSizeDelta := entry.Size + entry.PreviewSize

	statsBuilder := r.Builder.Update("databases").
		Set("entry_count", squirrel.Expr("entry_count + 1")).
		Set("total_disk_space_bytes", squirrel.Expr("total_disk_space_bytes + ?", totalSizeDelta))
	if entry.Status == repo.EntryStatusQueued {
		statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("queued_count + 1"))
	}
	statsQuery, statsArgs, err := statsBuilder.
		Where(squirrel.Eq{"id": db.ID}).
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build stats update query: %w", err)
	}

	if _, err := tx.ExecContext(ctx, statsQuery, statsArgs...); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to update database stats: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return entry, nil
}

// GetEntry retrieves a single entry by its ID using a dynamic row scanner.
func (r *PostgresRepository) GetEntry(ctx context.Context, dbID repo.ULID, id int64) (repo.Entry, error) {
	customFields, err := r.getCustomFields(ctx, r.DB, dbID)
	if err != nil {
		return repo.Entry{}, err
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	query, args, err := r.Builder.Select("*").From(tableName).Where(squirrel.Eq{"id": id}).ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build query: %w", err)
	}

	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to query entry: %w", err)
	}
	defer rows.Close()

	entry, err := r.scanEntryRow(rows, customFields)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to scan entry: %w", err)
	}

	return entry, nil
}

// GetEntries retrieves a paginated list of entries, optionally filtered by a time range.
func (r *PostgresRepository) GetEntries(ctx context.Context, dbID repo.ULID, opts repo.QueryOptions) ([]repo.Entry, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	builder := r.Builder.Select("*").From(tableName)

	if !opts.TStart.IsZero() {
		builder = builder.Where(squirrel.GtOrEq{opts.TimeField: opts.TStart.UnixMilli()})
	}
	if !opts.TEnd.IsZero() {
		builder = builder.Where(squirrel.LtOrEq{opts.TimeField: opts.TEnd.UnixMilli()})
	}
	if len(opts.Statuses) > 0 {
		builder = builder.Where(squirrel.Eq{"status": opts.Statuses})
	}
	if len(opts.MediaTypes) > 0 {
		builder = builder.Where(squirrel.Eq{"media_type": opts.MediaTypes})
	}
	if opts.IDStart > 0 {
		builder = builder.Where(squirrel.GtOrEq{"id": opts.IDStart})
	}
	if opts.IDEnd > 0 {
		builder = builder.Where(squirrel.LtOrEq{"id": opts.IDEnd})
	}

	builder = builder.OrderBy(fmt.Sprintf("%s %s", opts.SortBy, strings.ToUpper(opts.Order)))

	if opts.Limit > 0 {
		builder = builder.Limit(uint64(opts.Limit))
	}
	if opts.Offset > 0 {
		builder = builder.Offset(uint64(opts.Offset))
	}

	customFields, err := r.getCustomFields(ctx, r.DB, dbID)
	if err != nil {
		return nil, err
	}

	query, args, err := builder.ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build query: %w", err)
	}

	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query entries: %w", err)
	}
	defer rows.Close()

	entries, err := r.scanEntryRows(rows, customFields)
	if err != nil {
		return nil, fmt.Errorf("failed to scan entry: %w", err)
	}

	return entries, nil
}

// UpdateEntry modifies the processing-owned fields of an existing entry (status,
// sizes, mime type, file name, media fields) and safely adjusts the parent
// database's size statistics. It intentionally leaves timestamp and custom
// fields untouched; use UpdateEntryMetadata for those.
func (r *PostgresRepository) UpdateEntry(ctx context.Context, dbID repo.ULID, entry repo.Entry) (repo.Entry, error) {
	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	var oldSize, oldPreviewSize uint64
	var oldStatus repo.EntryStatus
	queryOld, argsOld, err := r.Builder.Select("filesize", "preview_filesize", "status").
		From(tableName).
		Where(squirrel.Eq{"id": entry.ID}).
		Suffix("FOR UPDATE").
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build select old sizes query: %w", err)
	}

	err = tx.QueryRowContext(ctx, queryOld, argsOld...).Scan(&oldSize, &oldPreviewSize, &oldStatus)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.Entry{}, customerrors.ErrNotFound
		}
		return repo.Entry{}, fmt.Errorf("failed to query old sizes and status: %w", err)
	}

	if oldStatus == repo.EntryStatusDeleting {
		return repo.Entry{}, customerrors.ErrNotFound
	}

	mediaType := entry.MediaType
	if !mediaType.IsValid() {
		mediaType = media.ClassifyMimeType(entry.MimeType)
	}
	entry.MediaType = mediaType
	entry.MediaFields = entry.MediaFields.RestrictTo(mediaType)

	updateData := map[string]any{
		"updated_at":       squirrel.Expr("(EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT"),
		"filesize":         entry.Size,
		"preview_filesize": entry.PreviewSize,
		"filename":         entry.FileName,
		"status":           entry.Status,
		"media_type":       uint8(mediaType),
		"mime_type":        entry.MimeType,
	}

	sqlutil.SetMediaFields(updateData, entry.MediaFields)

	updateQuery, argsUpdate, err := r.Builder.Update(tableName).
		SetMap(updateData).
		Where(squirrel.Eq{"id": entry.ID}).
		Suffix("RETURNING updated_at").
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build update query: %w", err)
	}

	var updatedMillis int64
	if err = tx.QueryRowContext(ctx, updateQuery, argsUpdate...).Scan(&updatedMillis); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.Entry{}, customerrors.ErrNotFound
		}
		return repo.Entry{}, fmt.Errorf("failed to update entry: %w", err)
	}

	delta := (int64(entry.Size) + int64(entry.PreviewSize)) - (int64(oldSize) + int64(oldPreviewSize))
	var queuedDelta int64 = 0
	if oldStatus != repo.EntryStatusQueued && entry.Status == repo.EntryStatusQueued {
		queuedDelta = 1
	} else if oldStatus == repo.EntryStatusQueued && entry.Status != repo.EntryStatusQueued {
		queuedDelta = -1
	}

	if delta != 0 || queuedDelta != 0 {
		statsBuilder := r.Builder.Update("databases")
		if delta != 0 {
			statsBuilder = statsBuilder.Set("total_disk_space_bytes", squirrel.Expr("GREATEST(0, total_disk_space_bytes + ?)", delta))
		}
		if queuedDelta == 1 {
			statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("queued_count + 1"))
		} else if queuedDelta == -1 {
			statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("GREATEST(0, queued_count - 1)"))
		}

		statsQuery, statsArgs, err := statsBuilder.
			Where(squirrel.Eq{"id": dbID}).
			ToSql()
		if err != nil {
			return repo.Entry{}, fmt.Errorf("failed to build stats update query: %w", err)
		}

		if _, err := tx.ExecContext(ctx, statsQuery, statsArgs...); err != nil {
			return repo.Entry{}, fmt.Errorf("failed to update database stats: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to commit transaction: %w", err)
	}

	entry.UpdatedAt = time.UnixMilli(updatedMillis)
	return entry, nil
}

// UpdateEntryMetadata modifies only the user-editable metadata of an entry
// (file name, timestamp, custom fields). It never touches the processing-owned
// columns (status, sizes, mime type, media fields), so a metadata edit cannot
// revert a concurrent background processing update (and vice versa).
func (r *PostgresRepository) UpdateEntryMetadata(ctx context.Context, dbID repo.ULID, entry repo.Entry) (repo.Entry, error) {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	customFields, err := r.getCustomFields(ctx, tx, dbID)
	if err != nil {
		return repo.Entry{}, err
	}

	updateData := map[string]any{
		"updated_at": squirrel.Expr("(EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT"),
		"filename":   entry.FileName,
	}
	if !entry.Timestamp.IsZero() {
		updateData["timestamp"] = entry.Timestamp.UnixMilli()
	}
	if err := mapCustomFieldsToPostgresColumns(customFields, entry.CustomFields, updateData); err != nil {
		return repo.Entry{}, err
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	query, args, err := r.Builder.Update(tableName).
		SetMap(updateData).
		Where(squirrel.Eq{"id": entry.ID}).
		Suffix("RETURNING updated_at").
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build metadata update query: %w", err)
	}

	var updatedMillis int64
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&updatedMillis); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.Entry{}, customerrors.ErrNotFound
		}
		return repo.Entry{}, fmt.Errorf("failed to update entry metadata: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to commit transaction: %w", err)
	}

	entry.UpdatedAt = time.UnixMilli(updatedMillis)
	return entry, nil
}

// EnqueueEntry atomically transitions an existing entry to EntryStatusQueued,
// updates its processing-owned fields, and increments the parent database's
// queued_count — but only if queued_count is strictly less than maxQueued.
// In a multi-pod PostgreSQL deployment, UPDATE databases ... WHERE id = $1 AND queued_count < $2
// acquires a row-level write lock on the databases row and under READ COMMITTED re-evaluates
// queued_count < $2 after any concurrent transaction commits, serializing concurrent enqueue
// attempts across all pods.
func (r *PostgresRepository) EnqueueEntry(ctx context.Context, dbID repo.ULID, entry repo.Entry, maxQueued int) (repo.Entry, error) {
	if maxQueued <= 0 {
		return repo.Entry{}, customerrors.ErrUnavailable
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to begin enqueue transaction: %w", err)
	}
	defer tx.Rollback()

	var oldSize, oldPreviewSize uint64
	var oldStatus repo.EntryStatus
	queryOld, argsOld, err := r.Builder.Select("filesize", "preview_filesize", "status").
		From(tableName).
		Where(squirrel.Eq{"id": entry.ID}).
		Suffix("FOR UPDATE").
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build select old sizes query: %w", err)
	}

	err = tx.QueryRowContext(ctx, queryOld, argsOld...).Scan(&oldSize, &oldPreviewSize, &oldStatus)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.Entry{}, customerrors.ErrNotFound
		}
		return repo.Entry{}, fmt.Errorf("failed to query old sizes and status: %w", err)
	}

	if oldStatus == repo.EntryStatusDeleting {
		return repo.Entry{}, customerrors.ErrNotFound
	}

	delta := (int64(entry.Size) + int64(entry.PreviewSize)) - (int64(oldSize) + int64(oldPreviewSize))

	mediaType := entry.MediaType
	if !mediaType.IsValid() {
		mediaType = media.ClassifyMimeType(entry.MimeType)
	}
	entry.MediaType = mediaType
	entry.MediaFields = entry.MediaFields.RestrictTo(mediaType)

	updateData := map[string]any{
		"updated_at":       squirrel.Expr("(EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT"),
		"filesize":         entry.Size,
		"preview_filesize": entry.PreviewSize,
		"filename":         entry.FileName,
		"status":           repo.EntryStatusQueued,
		"media_type":       uint8(mediaType),
		"mime_type":        entry.MimeType,
	}

	sqlutil.SetMediaFields(updateData, entry.MediaFields)

	updateQuery, argsUpdate, err := r.Builder.Update(tableName).
		SetMap(updateData).
		Where(squirrel.Eq{"id": entry.ID}).
		Suffix("RETURNING updated_at").
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build update query: %w", err)
	}

	var updatedMillis int64
	if err = tx.QueryRowContext(ctx, updateQuery, argsUpdate...).Scan(&updatedMillis); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.Entry{}, customerrors.ErrNotFound
		}
		return repo.Entry{}, fmt.Errorf("failed to update entry: %w", err)
	}

	if oldStatus != repo.EntryStatusQueued {
		statsBuilder := r.Builder.Update("databases").
			Set("queued_count", squirrel.Expr("queued_count + 1")).
			Where(squirrel.Eq{"id": dbID}).
			Where(squirrel.Lt{"queued_count": maxQueued})
		if delta != 0 {
			statsBuilder = statsBuilder.Set("total_disk_space_bytes", squirrel.Expr("GREATEST(0, total_disk_space_bytes + ?)", delta))
		}

		statsQuery, statsArgs, err := statsBuilder.ToSql()
		if err != nil {
			return repo.Entry{}, fmt.Errorf("failed to build conditional stats update query: %w", err)
		}

		res, err := tx.ExecContext(ctx, statsQuery, statsArgs...)
		if err != nil {
			return repo.Entry{}, fmt.Errorf("failed to update database stats: %w", err)
		}
		rows, err := res.RowsAffected()
		if err != nil {
			return repo.Entry{}, fmt.Errorf("failed to retrieve rows affected: %w", err)
		}
		if rows == 0 {
			return repo.Entry{}, customerrors.ErrUnavailable
		}
	} else if delta != 0 {
		statsQuery, statsArgs, err := r.Builder.Update("databases").
			Set("total_disk_space_bytes", squirrel.Expr("GREATEST(0, total_disk_space_bytes + ?)", delta)).
			Where(squirrel.Eq{"id": dbID}).
			ToSql()
		if err != nil {
			return repo.Entry{}, fmt.Errorf("failed to build stats update query: %w", err)
		}
		if _, err := tx.ExecContext(ctx, statsQuery, statsArgs...); err != nil {
			return repo.Entry{}, fmt.Errorf("failed to update database stats: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to commit enqueue transaction: %w", err)
	}

	entry.Status = repo.EntryStatusQueued
	entry.UpdatedAt = time.UnixMilli(updatedMillis)
	return entry, nil
}

// UpdateEntriesStatus modifies the status of multiple entries at once using ANY($1).
func (r *PostgresRepository) UpdateEntriesStatus(ctx context.Context, dbID repo.ULID, entryIDs []int64, status repo.EntryStatus) error {
	if len(entryIDs) == 0 {
		return nil
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	foundCount, currentlyQueued, err := r.lockAndCountQueuedEntries(ctx, tx, tableName, entryIDs)
	if err != nil {
		return err
	}

	if foundCount == 0 {
		return customerrors.ErrNotFound
	}

	query, args, err := r.Builder.Update(tableName).
		Set("status", status).
		Set("updated_at", squirrel.Expr("(EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT")).
		Where(squirrel.Eq{"id": entryIDs}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build update status query: %w", err)
	}

	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to update entries status: %w", err)
	}

	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return customerrors.ErrNotFound
	}

	var queuedDelta int64 = 0
	if status == repo.EntryStatusQueued {
		queuedDelta = rowsAffected - currentlyQueued
	} else {
		queuedDelta = -currentlyQueued
	}

	if queuedDelta != 0 {
		statsBuilder := r.Builder.Update("databases")
		if queuedDelta > 0 {
			statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("queued_count + ?", queuedDelta))
		} else {
			statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("GREATEST(0, queued_count - ?)", -queuedDelta))
		}
		statsQuery, statsArgs, err := statsBuilder.
			Where(squirrel.Eq{"id": dbID}).
			ToSql()
		if err != nil {
			return fmt.Errorf("failed to build stats update query: %w", err)
		}
		if _, err := tx.ExecContext(ctx, statsQuery, statsArgs...); err != nil {
			return fmt.Errorf("failed to update database queued_count: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	return nil
}

func (r *PostgresRepository) lockAndCountQueuedEntries(ctx context.Context, tx *sql.Tx, tableName string, entryIDs []int64) (foundCount, currentlyQueued int64, err error) {
	lockQuery, lockArgs, err := r.Builder.Select("id", "status").
		From(tableName).
		Where(squirrel.Eq{"id": entryIDs}).
		Suffix("FOR UPDATE").
		ToSql()
	if err != nil {
		return 0, 0, fmt.Errorf("failed to build lock query: %w", err)
	}

	rows, err := tx.QueryContext(ctx, lockQuery, lockArgs...)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to lock entries: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var s repo.EntryStatus
		if err := rows.Scan(&id, &s); err != nil {
			return 0, 0, fmt.Errorf("failed to scan entry status: %w", err)
		}
		foundCount++
		if s == repo.EntryStatusQueued {
			currentlyQueued++
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, fmt.Errorf("failed to iterate locked entries: %w", err)
	}

	return foundCount, currentlyQueued, nil
}

// DeleteEntry removes a single entry and atomically decrements parent database stats.
func (r *PostgresRepository) DeleteEntry(ctx context.Context, dbID repo.ULID, id int64) (repo.DeletedEntryMeta, error) {
	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	deleteQuery, deleteArgs, err := r.Builder.Delete(tableName).
		Where(squirrel.Eq{"id": id}).
		Suffix("RETURNING id, filesize, preview_filesize, status").
		ToSql()
	if err != nil {
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to build delete query: %w", err)
	}

	var meta repo.DeletedEntryMeta
	var entryStatus repo.EntryStatus
	err = tx.QueryRowContext(ctx, deleteQuery, deleteArgs...).Scan(&meta.ID, &meta.Filesize, &meta.PreviewSize, &entryStatus)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DeletedEntryMeta{}, customerrors.ErrNotFound
		}
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to execute delete: %w", err)
	}

	totalDeletedSize := meta.Filesize + meta.PreviewSize
	statsBuilder := r.Builder.Update("databases").
		Set("entry_count", squirrel.Expr("GREATEST(0, entry_count - 1)")).
		Set("total_disk_space_bytes", squirrel.Expr("GREATEST(0, total_disk_space_bytes - ?)", totalDeletedSize))
	if entryStatus == repo.EntryStatusQueued {
		statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("GREATEST(0, queued_count - 1)"))
	}
	statsQuery, statsArgs, err := statsBuilder.
		Where(squirrel.Eq{"id": dbID}).
		ToSql()
	if err != nil {
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to build stats update query: %w", err)
	}

	if _, err := tx.ExecContext(ctx, statsQuery, statsArgs...); err != nil {
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to update database stats: %w", err)
	}

	metas := []repo.DeletedEntryMeta{meta}
	if err := sqlutil.CleanupEntryOutboundTx(ctx, tx, r.Builder, dbID, metas); err != nil {
		return repo.DeletedEntryMeta{}, err
	}
	meta = metas[0]

	if err := tx.Commit(); err != nil {
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return meta, nil
}

// DeleteEntries removes multiple entries in a single transaction and updates stats once.
func (r *PostgresRepository) DeleteEntries(ctx context.Context, dbID repo.ULID, entryIDs []int64) ([]repo.DeletedEntryMeta, error) {
	if len(entryIDs) == 0 {
		return nil, customerrors.ErrNotFound
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	deleteQuery, deleteArgs, err := r.Builder.Delete(tableName).
		Where(squirrel.Eq{"id": entryIDs}).
		Suffix("RETURNING id, filesize, preview_filesize, status").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build bulk delete query: %w", err)
	}

	rows, err := tx.QueryContext(ctx, deleteQuery, deleteArgs...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute bulk delete: %w", err)
	}
	defer rows.Close()

	var deletedMetas []repo.DeletedEntryMeta
	var totalDeletedSize uint64
	var deletedCount int
	var deletedQueuedCount int

	for rows.Next() {
		var meta repo.DeletedEntryMeta
		var entryStatus repo.EntryStatus
		if err := rows.Scan(&meta.ID, &meta.Filesize, &meta.PreviewSize, &entryStatus); err != nil {
			return nil, fmt.Errorf("failed to scan deleted entry meta: %w", err)
		}
		deletedMetas = append(deletedMetas, meta)
		totalDeletedSize += meta.Filesize + meta.PreviewSize
		deletedCount++
		if entryStatus == repo.EntryStatusQueued {
			deletedQueuedCount++
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error: %w", err)
	}
	rows.Close()

	if deletedCount == 0 {
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("failed to commit empty transaction: %w", err)
		}
		return deletedMetas, nil
	}

	statsBuilder := r.Builder.Update("databases").
		Set("entry_count", squirrel.Expr("GREATEST(0, entry_count - ?)", deletedCount)).
		Set("total_disk_space_bytes", squirrel.Expr("GREATEST(0, total_disk_space_bytes - ?)", totalDeletedSize))
	if deletedQueuedCount > 0 {
		statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("GREATEST(0, queued_count - ?)", deletedQueuedCount))
	}
	statsQuery, statsArgs, err := statsBuilder.
		Where(squirrel.Eq{"id": dbID}).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build stats update query: %w", err)
	}

	if _, err := tx.ExecContext(ctx, statsQuery, statsArgs...); err != nil {
		return nil, fmt.Errorf("failed to update database stats: %w", err)
	}

	if err := sqlutil.CleanupEntryOutboundTx(ctx, tx, r.Builder, dbID, deletedMetas); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return deletedMetas, nil
}

// SearchEntries retrieves entries matching complex nested filter criteria.
func (r *PostgresRepository) SearchEntries(ctx context.Context, dbID repo.ULID, req repo.SearchRequest, customFields []repo.CustomFieldDef) ([]repo.Entry, error) {
	query, args, err := sqlutil.BuildSearchQuery(r.Builder, dbID, req, customFields, r.outboundDialect().SearchDialect)
	if err != nil {
		return nil, err
	}

	rows, err := r.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to execute search query: %w", err)
	}
	defer rows.Close()

	entries, err := r.scanEntryRows(rows, customFields)
	if err != nil {
		return nil, fmt.Errorf("failed to scan search results: %w", err)
	}

	return entries, nil
}

// ClaimQueuedEntry atomically claims a queued entry by changing its status to processing.
// Optimistic Concurrency Control (OCC): PostgreSQL executes an atomic row update with WHERE status = repo.EntryStatusQueued.
// In a multi-node / multi-pod deployment, if multiple background worker routines attempt to claim the same queued file simultaneously,
// only the worker receiving RowsAffected == 1 claims the task; other workers silently back off.
func (r *PostgresRepository) ClaimQueuedEntry(ctx context.Context, dbID repo.ULID, entryID int64) (bool, error) {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin claim transaction: %w", err)
	}
	defer tx.Rollback()

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	query, args, err := r.Builder.Update(tableName).
		Set("status", repo.EntryStatusProcessing).
		Set("updated_at", squirrel.Expr("(EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT")).
		Where(squirrel.Eq{"id": entryID, "status": repo.EntryStatusQueued}).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("failed to build claim query: %w", err)
	}

	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("failed to execute claim update: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to retrieve rows affected: %w", err)
	}

	if rows == 1 {
		statsQuery, statsArgs, err := r.Builder.Update("databases").
			Set("queued_count", squirrel.Expr("GREATEST(0, queued_count - 1)")).
			Where(squirrel.Eq{"id": dbID}).
			ToSql()
		if err != nil {
			return false, fmt.Errorf("failed to build stats update query: %w", err)
		}
		if _, err := tx.ExecContext(ctx, statsQuery, statsArgs...); err != nil {
			return false, fmt.Errorf("failed to decrement queued_count: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit claim transaction: %w", err)
	}

	return rows == 1, nil
}

// CountEntriesByStatus counts the number of entries with the specified status.
func (r *PostgresRepository) CountEntriesByStatus(ctx context.Context, dbID repo.ULID, status repo.EntryStatus) (int64, error) {
	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	query, args, err := r.Builder.Select("COUNT(*)").From(tableName).Where(squirrel.Eq{"status": status}).ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build count-by-status query: %w", err)
	}

	var count int64
	err = r.DB.QueryRowContext(ctx, query, args...).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to execute count query: %w", err)
	}

	return count, nil
}

// GetEntryPreviewState retrieves the current status, preview size, and updated timestamp of an entry.
func (r *PostgresRepository) GetEntryPreviewState(ctx context.Context, dbID repo.ULID, id int64) (repo.PreviewState, error) {
	var exists int
	err := r.DB.QueryRowContext(ctx, "SELECT 1 FROM databases WHERE id = $1", dbID).Scan(&exists)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.PreviewState{}, customerrors.ErrNotFound
		}
		return repo.PreviewState{}, fmt.Errorf("failed to check database existence: %w", err)
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	query, args, err := r.Builder.Select("status", "preview_filesize", "updated_at").
		From(tableName).
		Where(squirrel.Eq{"id": id}).
		ToSql()
	if err != nil {
		return repo.PreviewState{}, fmt.Errorf("failed to build preview state query: %w", err)
	}

	var status repo.EntryStatus
	var previewSize uint64
	var updatedMillis int64
	err = r.DB.QueryRowContext(ctx, query, args...).Scan(&status, &previewSize, &updatedMillis)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || isPQUndefinedTable(err) {
			return repo.PreviewState{}, customerrors.ErrNotFound
		}
		return repo.PreviewState{}, fmt.Errorf("failed to query entry preview state: %w", err)
	}

	return repo.PreviewState{
		Status:      status,
		PreviewSize: previewSize,
		UpdatedAt:   time.UnixMilli(updatedMillis),
	}, nil
}

// UpdateEntryPreviewSize atomically validates entry status and preview update mode,
// updates preview_filesize and updated_at, and adjusts the parent database's total_disk_space_bytes.
func (r *PostgresRepository) UpdateEntryPreviewSize(ctx context.Context, dbID repo.ULID, id int64, newPreviewSize uint64, mode repo.PreviewUpdateMode) (repo.PreviewState, uint64, error) {
	switch mode {
	case repo.PreviewUpdateUpsert, repo.PreviewUpdateCreateOnly:
	case repo.PreviewUpdateDeleteOnly:
		if newPreviewSize != 0 {
			return repo.PreviewState{}, 0, fmt.Errorf("%w: newPreviewSize must be 0 in delete-only mode", customerrors.ErrValidation)
		}
	default:
		return repo.PreviewState{}, 0, fmt.Errorf("%w: invalid preview update mode", customerrors.ErrValidation)
	}
	if newPreviewSize > math.MaxInt64 {
		return repo.PreviewState{}, 0, fmt.Errorf("%w: preview size exceeds maximum supported int64", customerrors.ErrValidation)
	}

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.PreviewState{}, 0, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM databases WHERE id = $1", dbID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.PreviewState{}, 0, customerrors.ErrNotFound
		}
		return repo.PreviewState{}, 0, fmt.Errorf("failed to check database existence: %w", err)
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	selectQuery, selectArgs, err := r.Builder.Select("status", "preview_filesize").
		From(tableName).
		Where(squirrel.Eq{"id": id}).
		Suffix("FOR UPDATE").
		ToSql()
	if err != nil {
		return repo.PreviewState{}, 0, fmt.Errorf("failed to build preview select query: %w", err)
	}

	var status repo.EntryStatus
	var oldPreviewSize uint64
	if err := tx.QueryRowContext(ctx, selectQuery, selectArgs...).Scan(&status, &oldPreviewSize); err != nil {
		if errors.Is(err, sql.ErrNoRows) || isPQUndefinedTable(err) {
			return repo.PreviewState{}, 0, customerrors.ErrNotFound
		}
		return repo.PreviewState{}, 0, fmt.Errorf("failed to query entry preview state: %w", err)
	}

	if status == repo.EntryStatusProcessing || status == repo.EntryStatusQueued || status == repo.EntryStatusDeleting {
		return repo.PreviewState{}, 0, customerrors.ErrConflict
	}

	switch mode {
	case repo.PreviewUpdateCreateOnly:
		if oldPreviewSize > 0 {
			return repo.PreviewState{}, 0, customerrors.ErrConflict
		}
	case repo.PreviewUpdateDeleteOnly:
		if oldPreviewSize == 0 {
			return repo.PreviewState{}, 0, customerrors.ErrNotFound
		}
	}

	updateQuery, updateArgs, err := r.Builder.Update(tableName).
		Set("preview_filesize", newPreviewSize).
		Set("updated_at", squirrel.Expr("(EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT")).
		Where(squirrel.Eq{"id": id}).
		Suffix("RETURNING updated_at").
		ToSql()
	if err != nil {
		return repo.PreviewState{}, 0, fmt.Errorf("failed to build preview update query: %w", err)
	}

	var updatedMillis int64
	if err := tx.QueryRowContext(ctx, updateQuery, updateArgs...).Scan(&updatedMillis); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.PreviewState{}, 0, customerrors.ErrNotFound
		}
		return repo.PreviewState{}, 0, fmt.Errorf("failed to update entry preview size: %w", err)
	}

	delta := sqlutil.SignedSizeDelta(newPreviewSize, oldPreviewSize)
	if delta != 0 {
		statsQuery, statsArgs, err := r.Builder.Update("databases").
			Set("total_disk_space_bytes", squirrel.Expr("GREATEST(0, total_disk_space_bytes + ?)", delta)).
			Where(squirrel.Eq{"id": dbID}).
			ToSql()
		if err != nil {
			return repo.PreviewState{}, 0, fmt.Errorf("failed to build stats update query: %w", err)
		}
		if _, err := tx.ExecContext(ctx, statsQuery, statsArgs...); err != nil {
			return repo.PreviewState{}, 0, fmt.Errorf("failed to update database stats: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return repo.PreviewState{}, 0, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return repo.PreviewState{
		Status:      status,
		PreviewSize: newPreviewSize,
		UpdatedAt:   time.UnixMilli(updatedMillis),
	}, oldPreviewSize, nil
}
