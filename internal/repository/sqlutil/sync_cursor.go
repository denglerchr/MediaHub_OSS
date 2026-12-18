package sqlutil

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

func queryMaxEntryID(ctx context.Context, q queryRower, builder squirrel.StatementBuilderType, dialect OutboundDialect, tableName string) (int64, error) {
	query, args, err := builder.Select("COALESCE(MAX(id), 0)").
		From(tableName).
		ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build get max entry id query: %w", err)
	}
	var maxID int64
	if err := q.QueryRowContext(ctx, query, args...).Scan(&maxID); err != nil {
		if dialect.IsUndefinedTable != nil && dialect.IsUndefinedTable(err) {
			return 0, customerrors.ErrNotFound
		}
		return 0, fmt.Errorf("failed to query max entry id: %w", err)
	}
	return maxID, nil
}

func GetMaxEntryID(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, dbID repo.ULID) (int64, error) {
	return queryMaxEntryID(ctx, db, builder, dialect, entriesTableName(dbID))
}

func ResetSyncCursor(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, syncID repo.ULID, cursorID int64, retryFailed bool) (int, error) {
	if cursorID < 0 {
		return 0, fmt.Errorf("%w: sync_cursor_id cannot be negative", customerrors.ErrValidation)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to begin reset sync cursor transaction: %w", err)
	}
	defer tx.Rollback()

	updCursor, updArgs, err := builder.Update("database_syncs").
		Set("sync_cursor_id", cursorID).
		Where(squirrel.Eq{"database_id": dbID, "id": syncID}).
		ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build reset sync cursor query: %w", err)
	}
	res, err := tx.ExecContext(ctx, updCursor, updArgs...)
	if err != nil {
		return 0, fmt.Errorf("failed to reset sync_cursor_id: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, customerrors.ErrNotFound
	}

	retried := 0
	if retryFailed {
		updFailed, updFailedArgs, err := builder.Update("entries_sync_out").
			Set("status", string(repo.SyncStatusPending)).
			Set("attempts", 0).
			Set("next_retry_at", nil).
			Set("last_error", "").
			Where(squirrel.Eq{"sync_id": syncID, "status": string(repo.SyncStatusFailed)}).
			ToSql()
		if err != nil {
			return 0, fmt.Errorf("failed to build failed retry reset query: %w", err)
		}
		fRes, err := tx.ExecContext(ctx, updFailed, updFailedArgs...)
		if err != nil {
			return 0, fmt.Errorf("failed to reset failed sync rows: %w", err)
		}
		fn, _ := fRes.RowsAffected()
		retried = int(fn)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit reset sync cursor tx: %w", err)
	}
	return retried, nil
}

// AdvanceSyncCursor scans one bounded primary-key window (currentCursor, windowEnd]
// for matching ready entries not yet tracked in entries_sync_out, inserts up to
// batchLimit rows idempotently, and advances sync_cursor_id with an optimistic CAS guard.
func AdvanceSyncCursor(
	ctx context.Context,
	db *sql.DB,
	builder squirrel.StatementBuilderType,
	dialect OutboundDialect,
	syncRule repo.DatabaseSync,
	customFields []repo.CustomFieldDef,
	windowSize int64,
	batchLimit int,
) (repo.SyncScanResult, error) {
	if windowSize <= 0 {
		windowSize = 5000
	}
	if batchLimit <= 0 {
		batchLimit = 500
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to begin advance sync cursor tx: %w", err)
	}
	defer tx.Rollback()

	selCursor, selCursorArgs, err := builder.Select("sync_cursor_id").
		From("database_syncs").
		Where(squirrel.Eq{"database_id": syncRule.DatabaseID, "id": syncRule.ID}).
		ToSql()
	if err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to build sync cursor lookup query: %w", err)
	}
	var currentCursor int64
	if err := tx.QueryRowContext(ctx, selCursor, selCursorArgs...).Scan(&currentCursor); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.SyncScanResult{}, customerrors.ErrNotFound
		}
		return repo.SyncScanResult{}, fmt.Errorf("failed to read sync_cursor_id: %w", err)
	}

	tableName := entriesTableName(syncRule.DatabaseID)
	maxID, err := queryMaxEntryID(ctx, tx, builder, dialect, tableName)
	if err != nil {
		return repo.SyncScanResult{}, err
	}
	if maxID <= currentCursor {
		return repo.SyncScanResult{
			QueuedCount: 0,
			NewCursorID: currentCursor,
			HasMore:     false,
		}, nil
	}

	windowEnd := maxID
	if maxID-currentCursor > windowSize {
		windowEnd = currentCursor + windowSize
	}

	// Never advance sync_cursor_id past any in-flight entry (Processing/Queued) within the
	// current window so active bulk imports or slow async media jobs are scanned once Ready.
	minInFlightQuery, minInFlightArgs, err := builder.Select("COALESCE(MIN(id), 0)").
		From(tableName).
		Where(squirrel.Gt{"id": currentCursor}).
		Where(squirrel.LtOrEq{"id": windowEnd}).
		Where(squirrel.Eq{"status": []int{int(repo.EntryStatusProcessing), int(repo.EntryStatusQueued)}}).
		ToSql()
	if err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to build min in-flight entry id query: %w", err)
	}
	var minInFlightID int64
	if err := tx.QueryRowContext(ctx, minInFlightQuery, minInFlightArgs...).Scan(&minInFlightID); err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to query min in-flight entry id: %w", err)
	}
	if minInFlightID > 0 && minInFlightID-1 < maxID {
		maxID = minInFlightID - 1
		if maxID < windowEnd {
			windowEnd = maxID
		}
	}
	if maxID <= currentCursor {
		return repo.SyncScanResult{
			QueuedCount: 0,
			NewCursorID: currentCursor,
			HasMore:     false,
		}, nil
	}

	b := builder.Select("id").
		From(tableName).
		Where(squirrel.Gt{"id": currentCursor}).
		Where(squirrel.LtOrEq{"id": windowEnd}).
		Where(squirrel.Eq{"status": uint8(repo.EntryStatusReady)})

	if syncRule.Filter != nil && len(syncRule.Filter.Conditions) > 0 {
		filterExpr, err := BuildBackfillFilter(syncRule.Filter, customFields, dialect.SearchDialect)
		if err != nil {
			return repo.SyncScanResult{}, err
		}
		b = b.Where(filterExpr)
	}
	b = b.Where(squirrel.Expr(
		fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM entries_sync_out s WHERE s.sync_id = ? AND s.local_entry_id = %s.id)`, tableName),
		syncRule.ID,
	))
	b = b.OrderBy("id ASC").Limit(uint64(batchLimit + 1))

	selNew, selNewArgs, err := b.ToSql()
	if err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to build cursor scan query: %w", err)
	}
	rows, err := tx.QueryContext(ctx, selNew, selNewArgs...)
	if err != nil {
		if dialect.IsUndefinedTable != nil && dialect.IsUndefinedTable(err) {
			return repo.SyncScanResult{}, customerrors.ErrNotFound
		}
		return repo.SyncScanResult{}, fmt.Errorf("failed to execute cursor scan query: %w", err)
	}
	var matchedIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return repo.SyncScanResult{}, err
		}
		matchedIDs = append(matchedIDs, id)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return repo.SyncScanResult{}, rowsErr
	}

	var nextCursor int64
	var hasMore bool
	if len(matchedIDs) > batchLimit {
		matchedIDs = matchedIDs[:batchLimit]
		nextCursor = matchedIDs[batchLimit-1]
		hasMore = true
	} else {
		nextCursor = windowEnd
		hasMore = windowEnd < maxID
	}

	// Optimistic CAS guard prevents clobbering a concurrent ResetSyncCursor rewind.
	casUpd, casArgs, err := builder.Update("database_syncs").
		Set("sync_cursor_id", nextCursor).
		Where(squirrel.Eq{
			"database_id":    syncRule.DatabaseID,
			"id":             syncRule.ID,
			"sync_cursor_id": currentCursor,
		}).
		ToSql()
	if err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to build sync cursor CAS update: %w", err)
	}
	casRes, err := tx.ExecContext(ctx, casUpd, casArgs...)
	if err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to advance sync_cursor_id: %w", err)
	}
	if casRows, _ := casRes.RowsAffected(); casRows == 0 {
		// Concurrent ResetSyncCursor changed sync_cursor_id (or rule was deleted); abort without writing.
		return repo.SyncScanResult{
			QueuedCount: 0,
			NewCursorID: currentCursor,
			HasMore:     true,
		}, nil
	}

	queued := 0
	for _, chunk := range chunkInt64(matchedIDs, 100) {
		ins := builder.Insert("entries_sync_out").
			Columns("sync_id", "local_entry_id", "status", "attempts", "last_error").
			Suffix("ON CONFLICT (sync_id, local_entry_id) DO NOTHING")
		for _, entryID := range chunk {
			ins = ins.Values(syncRule.ID, entryID, string(repo.SyncStatusPending), 0, "")
		}
		insQuery, insArgs, err := ins.ToSql()
		if err != nil {
			return repo.SyncScanResult{}, fmt.Errorf("failed to build cursor batch insert query: %w", err)
		}
		insRes, err := tx.ExecContext(ctx, insQuery, insArgs...)
		if err != nil {
			return repo.SyncScanResult{}, fmt.Errorf("failed to insert cursor scan rows: %w", err)
		}
		n, _ := insRes.RowsAffected()
		queued += int(n)
	}

	if err := tx.Commit(); err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to commit advance sync cursor tx: %w", err)
	}
	return repo.SyncScanResult{
		QueuedCount: queued,
		NewCursorID: nextCursor,
		HasMore:     hasMore,
	}, nil
}
