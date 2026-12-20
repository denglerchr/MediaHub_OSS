package sqlite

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
func (r *SQLiteRepository) CreateEntry(ctx context.Context, db repo.Database, entry repo.Entry) (repo.Entry, error) {
	mediaType := entry.MediaType
	if !mediaType.IsValid() {
		mediaType = media.ClassifyMimeType(entry.MimeType)
	}
	if !db.Config.IsAllowed(mediaType) {
		return repo.Entry{}, customerrors.ErrBadMimeType
	}
	entry.MediaType = mediaType
	entry.MediaFields = entry.MediaFields.RestrictTo(mediaType)

	// Establish timing (SQLite case, with single client, we take client time)
	now := time.Now()
	entryTime := now
	if !entry.Timestamp.IsZero() {
		entryTime = entry.Timestamp
	}

	// Map standard columns
	insertData := map[string]any{
		"timestamp":        entryTime.UnixMilli(),
		"created_at":       now.UnixMilli(),
		"updated_at":       now.UnixMilli(),
		"filesize":         entry.Size,
		"preview_filesize": entry.PreviewSize,
		"filename":         entry.FileName,
		"status":           entry.Status,
		"mime_type":        entry.MimeType,
		"media_type":       uint8(entry.MediaType),
	}

	// Conditionally append the explicit ID if provided.
	// If omitted, SQLite handles the AUTOINCREMENT natively.
	if entry.ID > 0 {
		insertData["id"] = entry.ID
	}

	sqlutil.SetMediaFields(insertData, entry.MediaFields)
	if err := mapCustomFieldsToSQLiteColumns(db.CustomFields, entry.CustomFields, insertData); err != nil {
		return repo.Entry{}, err
	}

	// Begin Transaction
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Insert the Entry using the db.ID
	tableName := fmt.Sprintf(`"entries_%s"`, db.ID)
	insertQuery, args, err := r.Builder.Insert(tableName).SetMap(insertData).ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build insert query: %w", err)
	}

	res, err := tx.ExecContext(ctx, insertQuery, args...)
	if err != nil {
		// If entry.ID > 0 and already exists, SQLite throws a UNIQUE constraint failed error right here.
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return repo.Entry{}, customerrors.ErrConflict
		}
		return repo.Entry{}, fmt.Errorf("failed to insert entry: %w", err)
	}

	// Only fetch the LastInsertId if we let SQLite generate it
	if entry.ID <= 0 {
		insertedID, err := res.LastInsertId()
		if err != nil {
			return repo.Entry{}, fmt.Errorf("failed to retrieve insert ID: %w", err)
		}
		entry.ID = insertedID
	}

	// Atomically update parent Database stats using db.ID
	// Calculate total size delta (main file + preview)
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

	// Commit
	if err := tx.Commit(); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to commit transaction: %w", err)
	}

	entry.CreatedAt = now
	entry.UpdatedAt = now
	entry.Timestamp = entryTime

	return entry, nil
}

// GetEntry retrieves a single entry by its ID using a dynamic row scanner.
func (r *SQLiteRepository) GetEntry(ctx context.Context, dbID repo.ULID, id int64) (repo.Entry, error) {
	customFields, err := r.getCustomFields(ctx, dbID)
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
func (r *SQLiteRepository) GetEntries(ctx context.Context, dbID repo.ULID, opts repo.QueryOptions) ([]repo.Entry, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	builder := r.Builder.Select("*").From(tableName)

	// Apply time filters if specified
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

	customFields, err := r.getCustomFields(ctx, dbID)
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
func (r *SQLiteRepository) UpdateEntry(ctx context.Context, dbID repo.ULID, entry repo.Entry) (repo.Entry, error) {
	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	// 1. Begin SQL Transaction
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// 2. Query the current size and status of the entry before updating
	var oldSize, oldPreviewSize uint64
	var oldStatus repo.EntryStatus
	queryOld, argsOld, err := r.Builder.Select("filesize", "preview_filesize", "status").
		From(tableName).
		Where(squirrel.Eq{"id": entry.ID}).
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

	// 3. Update the entry row with new data
	mediaType := entry.MediaType
	if !mediaType.IsValid() {
		mediaType = media.ClassifyMimeType(entry.MimeType)
	}
	entry.MediaType = mediaType
	entry.MediaFields = entry.MediaFields.RestrictTo(mediaType)

	now := time.Now().UnixMilli()
	updateData := map[string]any{
		"updated_at":       now,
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
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build update query: %w", err)
	}

	if _, err = tx.ExecContext(ctx, updateQuery, argsUpdate...); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to update entry: %w", err)
	}

	// 4. Calculate the deltas and atomically apply them to the main database stats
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
			statsBuilder = statsBuilder.Set("total_disk_space_bytes", squirrel.Expr("MAX(0, total_disk_space_bytes + ?)", delta))
		}
		if queuedDelta == 1 {
			statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("queued_count + 1"))
		} else if queuedDelta == -1 {
			statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("MAX(0, queued_count - 1)"))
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

	// 5. Commit Transaction
	if err := tx.Commit(); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to commit transaction: %w", err)
	}

	entry.UpdatedAt = time.UnixMilli(now)

	return entry, nil
}

// UpdateEntryMetadata modifies only the user-editable metadata of an entry
// (file name, timestamp, custom fields). It never touches the processing-owned
// columns (status, sizes, mime type, media fields), so a metadata edit cannot
// revert a concurrent background processing update (and vice versa).
func (r *SQLiteRepository) UpdateEntryMetadata(ctx context.Context, dbID repo.ULID, entry repo.Entry) (repo.Entry, error) {
	customFields, err := r.getCustomFields(ctx, dbID)
	if err != nil {
		return repo.Entry{}, err
	}

	now := time.Now().UnixMilli()

	updateData := map[string]any{
		"updated_at": now,
		"filename":   entry.FileName,
	}
	if !entry.Timestamp.IsZero() {
		updateData["timestamp"] = entry.Timestamp.UnixMilli()
	}
	if err := mapCustomFieldsToSQLiteColumns(customFields, entry.CustomFields, updateData); err != nil {
		return repo.Entry{}, err
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	query, args, err := r.Builder.Update(tableName).
		SetMap(updateData).
		Where(squirrel.Eq{"id": entry.ID}).
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build metadata update query: %w", err)
	}

	res, err := r.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to update entry metadata: %w", err)
	}
	if rowsAffected, _ := res.RowsAffected(); rowsAffected == 0 {
		return repo.Entry{}, customerrors.ErrNotFound
	}

	entry.UpdatedAt = time.UnixMilli(now)
	return entry, nil
}

// EnqueueEntry atomically transitions an existing entry to EntryStatusQueued,
// updates its processing-owned fields, and increments the parent database's
// queued_count — but only if queued_count is strictly less than maxQueued.
func (r *SQLiteRepository) EnqueueEntry(ctx context.Context, dbID repo.ULID, entry repo.Entry, maxQueued int) (repo.Entry, error) {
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

	now := time.Now().UnixMilli()
	updateData := map[string]any{
		"updated_at":       now,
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
		ToSql()
	if err != nil {
		return repo.Entry{}, fmt.Errorf("failed to build update query: %w", err)
	}

	if _, err = tx.ExecContext(ctx, updateQuery, argsUpdate...); err != nil {
		return repo.Entry{}, fmt.Errorf("failed to update entry: %w", err)
	}

	if oldStatus != repo.EntryStatusQueued {
		statsBuilder := r.Builder.Update("databases").
			Set("queued_count", squirrel.Expr("queued_count + 1")).
			Where(squirrel.Eq{"id": dbID}).
			Where(squirrel.Lt{"queued_count": maxQueued})
		if delta != 0 {
			statsBuilder = statsBuilder.Set("total_disk_space_bytes", squirrel.Expr("MAX(0, total_disk_space_bytes + ?)", delta))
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
			Set("total_disk_space_bytes", squirrel.Expr("MAX(0, total_disk_space_bytes + ?)", delta)).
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
	entry.UpdatedAt = time.UnixMilli(now)
	return entry, nil
}

// UpdateEntriesStatus efficiently modifies the async processing status of multiple entries at once.
func (r *SQLiteRepository) UpdateEntriesStatus(ctx context.Context, dbID repo.ULID, entryIDs []int64, status repo.EntryStatus) error {
	if len(entryIDs) == 0 {
		return nil
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	now := time.Now().UnixMilli()

	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	var currentlyQueued int64
	countQuery, countArgs, err := r.Builder.Select("COUNT(*)").
		From(tableName).
		Where(squirrel.Eq{"id": entryIDs, "status": repo.EntryStatusQueued}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build count query: %w", err)
	}
	if err := tx.QueryRowContext(ctx, countQuery, countArgs...).Scan(&currentlyQueued); err != nil {
		return fmt.Errorf("failed to count currently queued entries: %w", err)
	}

	// squirrel.Eq with a slice automatically translates to an 'IN (?, ?, ...)' SQL clause
	query, args, err := r.Builder.Update(tableName).
		Set("status", status).
		Set("updated_at", now).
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
			statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("MAX(0, queued_count - ?)", -queuedDelta))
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

// DeleteEntry removes a single entry and atomically decrements the parent database's statistics.
func (r *SQLiteRepository) DeleteEntry(ctx context.Context, dbID repo.ULID, id int64) (repo.DeletedEntryMeta, error) {
	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	// 1. Begin SQL Transaction
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// 2. Delete the row and retrieve its sizes and status using RETURNING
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
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to execute delete and retrieve sizes: %w", err)
	}

	// 3. Atomically decrement the parent database stats
	totalDeletedSize := meta.Filesize + meta.PreviewSize
	statsBuilder := r.Builder.Update("databases").
		Set("entry_count", squirrel.Expr("MAX(0, entry_count - 1)")).
		Set("total_disk_space_bytes", squirrel.Expr("MAX(0, total_disk_space_bytes - ?)", totalDeletedSize))
	if entryStatus == repo.EntryStatusQueued {
		statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("MAX(0, queued_count - 1)"))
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

	// 4. Immediately clean up entries_idempotency and database-scoped entries_sync_out rows.
	metas := []repo.DeletedEntryMeta{meta}
	if err := sqlutil.CleanupEntryOutboundTx(ctx, tx, r.Builder, dbID, metas); err != nil {
		return repo.DeletedEntryMeta{}, err
	}
	meta = metas[0]

	// 5. Commit Transaction
	if err := tx.Commit(); err != nil {
		return repo.DeletedEntryMeta{}, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return meta, nil
}

// DeleteEntries removes multiple entries in a single transaction and updates the database statistics once.
func (r *SQLiteRepository) DeleteEntries(ctx context.Context, dbID repo.ULID, entryIDs []int64) ([]repo.DeletedEntryMeta, error) {
	if len(entryIDs) == 0 {
		return nil, customerrors.ErrNotFound
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	// 1. Begin SQL Transaction
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	// 2. Delete the rows and retrieve their sizes using RETURNING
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
		return nil, fmt.Errorf("row iteration error during bulk delete: %w", err)
	}
	rows.Close() // close read lock immediately instead of waiting on defer

	// If no rows were actually deleted (e.g., IDs didn't exist), we can safely commit and return
	if deletedCount == 0 {
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("failed to commit empty transaction: %w", err)
		}
		return deletedMetas, nil
	}

	// 3. Atomically decrement the parent database stats in one operation
	statsBuilder := r.Builder.Update("databases").
		Set("entry_count", squirrel.Expr("MAX(0, entry_count - ?)", deletedCount)).
		Set("total_disk_space_bytes", squirrel.Expr("MAX(0, total_disk_space_bytes - ?)", totalDeletedSize))
	if deletedQueuedCount > 0 {
		statsBuilder = statsBuilder.Set("queued_count", squirrel.Expr("MAX(0, queued_count - ?)", deletedQueuedCount))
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

	// 4. Immediately clean up entries_idempotency and database-scoped entries_sync_out rows.
	if err := sqlutil.CleanupEntryOutboundTx(ctx, tx, r.Builder, dbID, deletedMetas); err != nil {
		return nil, err
	}

	// 5. Commit Transaction
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return deletedMetas, nil
}

// SearchEntries retrieves entries matching complex nested filter criteria.
func (r *SQLiteRepository) SearchEntries(ctx context.Context, dbID repo.ULID, req repo.SearchRequest, customFields []repo.CustomFieldDef) ([]repo.Entry, error) {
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
func (r *SQLiteRepository) ClaimQueuedEntry(ctx context.Context, dbID repo.ULID, entryID int64) (bool, error) {
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin claim transaction: %w", err)
	}
	defer tx.Rollback()

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	query := fmt.Sprintf(`UPDATE %s SET status = ?, updated_at = ? WHERE id = ? AND status = ?`, tableName)
	now := time.Now().UnixMilli()
	res, err := tx.ExecContext(ctx, query, repo.EntryStatusProcessing, now, entryID, repo.EntryStatusQueued)
	if err != nil {
		return false, fmt.Errorf("failed to execute claim update: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to retrieve rows affected: %w", err)
	}

	if rows == 1 {
		statsQuery, statsArgs, err := r.Builder.Update("databases").
			Set("queued_count", squirrel.Expr("MAX(0, queued_count - 1)")).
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
func (r *SQLiteRepository) CountEntriesByStatus(ctx context.Context, dbID repo.ULID, status repo.EntryStatus) (int64, error) {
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
func (r *SQLiteRepository) GetEntryPreviewState(ctx context.Context, dbID repo.ULID, id int64) (repo.PreviewState, error) {
	var exists int
	err := r.DB.QueryRowContext(ctx, "SELECT 1 FROM databases WHERE id = ?", dbID).Scan(&exists)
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
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(strings.ToLower(err.Error()), "no such table") {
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
func (r *SQLiteRepository) UpdateEntryPreviewSize(ctx context.Context, dbID repo.ULID, id int64, newPreviewSize uint64, mode repo.PreviewUpdateMode) (repo.PreviewState, uint64, error) {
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
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM databases WHERE id = ?", dbID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.PreviewState{}, 0, customerrors.ErrNotFound
		}
		return repo.PreviewState{}, 0, fmt.Errorf("failed to check database existence: %w", err)
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	selectQuery, selectArgs, err := r.Builder.Select("status", "preview_filesize").
		From(tableName).
		Where(squirrel.Eq{"id": id}).
		ToSql()
	if err != nil {
		return repo.PreviewState{}, 0, fmt.Errorf("failed to build preview select query: %w", err)
	}

	var status repo.EntryStatus
	var oldPreviewSize uint64
	if err := tx.QueryRowContext(ctx, selectQuery, selectArgs...).Scan(&status, &oldPreviewSize); err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(strings.ToLower(err.Error()), "no such table") {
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

	now := time.Now().UnixMilli()
	updateQuery, updateArgs, err := r.Builder.Update(tableName).
		Set("preview_filesize", newPreviewSize).
		Set("updated_at", now).
		Where(squirrel.Eq{"id": id}).
		ToSql()
	if err != nil {
		return repo.PreviewState{}, 0, fmt.Errorf("failed to build preview update query: %w", err)
	}

	if _, err := tx.ExecContext(ctx, updateQuery, updateArgs...); err != nil {
		return repo.PreviewState{}, 0, fmt.Errorf("failed to update entry preview size: %w", err)
	}

	delta := sqlutil.SignedSizeDelta(newPreviewSize, oldPreviewSize)
	if delta != 0 {
		statsQuery, statsArgs, err := r.Builder.Update("databases").
			Set("total_disk_space_bytes", squirrel.Expr("MAX(0, total_disk_space_bytes + ?)", delta)).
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
		UpdatedAt:   time.UnixMilli(now),
	}, oldPreviewSize, nil
}
