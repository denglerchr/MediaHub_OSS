package sqlutil

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

var syncOutSelectColumns = []string{
	"sync_id", "local_entry_id", "remote_entry_id", "remote_created_at",
	"status", "attempts", "next_retry_at", "last_error",
}

func syncOutReturningPrefixed(alias string) string {
	cols := make([]string, len(syncOutSelectColumns))
	for i, c := range syncOutSelectColumns {
		cols[i] = alias + "." + c
	}
	return strings.Join(cols, ", ")
}

func scanSyncOutEntry(scanner RowScanner) (repo.SyncOutEntry, error) {
	var e repo.SyncOutEntry
	var remoteIDNull, remoteCreatedNull, nextRetryNull sql.NullInt64
	var statusStr string

	if err := scanner.Scan(
		&e.SyncID, &e.LocalEntryID, &remoteIDNull, &remoteCreatedNull,
		&statusStr, &e.Attempts, &nextRetryNull, &e.LastError,
	); err != nil {
		return repo.SyncOutEntry{}, err
	}

	if remoteIDNull.Valid {
		e.RemoteEntryID = remoteIDNull.Int64
	}
	if remoteCreatedNull.Valid {
		e.RemoteCreatedAt = time.UnixMilli(remoteCreatedNull.Int64)
	}
	if nextRetryNull.Valid {
		e.NextRetryAt = time.UnixMilli(nextRetryNull.Int64)
	}
	e.Status = repo.SyncOutStatus(statusStr)
	return e, nil
}

func GetSyncQueueStats(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, syncID repo.ULID) (repo.SyncQueueStats, error) {
	query, args, err := builder.Select("status", "COUNT(1)").
		From("entries_sync_out").
		Where(squirrel.Eq{"sync_id": syncID}).
		GroupBy("status").
		ToSql()
	if err != nil {
		return repo.SyncQueueStats{}, fmt.Errorf("failed to build sync queue stats query: %w", err)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return repo.SyncQueueStats{}, fmt.Errorf("failed to query sync queue stats: %w", err)
	}
	defer rows.Close()

	var stats repo.SyncQueueStats
	for rows.Next() {
		var statusStr string
		var cnt uint64
		if err := rows.Scan(&statusStr, &cnt); err != nil {
			return repo.SyncQueueStats{}, err
		}
		switch repo.SyncOutStatus(statusStr) {
		case repo.SyncStatusPending:
			stats.PendingCount = cnt
		case repo.SyncStatusInProgress:
			stats.InProgressCount = cnt
		case repo.SyncStatusSynced:
			stats.SyncedCount = cnt
		case repo.SyncStatusFailed:
			stats.FailedCount = cnt
		}
	}
	if err := rows.Err(); err != nil {
		return repo.SyncQueueStats{}, err
	}
	return stats, nil
}

func EnqueueSyncEntry(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, syncID repo.ULID, localEntryID int64) error {
	query, args, err := builder.Insert("entries_sync_out").
		Columns("sync_id", "local_entry_id", "status", "attempts", "last_error").
		Values(syncID, localEntryID, string(repo.SyncStatusPending), 0, "").
		Suffix("ON CONFLICT (sync_id, local_entry_id) DO NOTHING").
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build enqueue sync query: %w", err)
	}
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to enqueue sync entry: %w", err)
	}
	return nil
}

// ClaimNextSyncEntry atomically moves the oldest due pending/failed row for syncID to 'in_progress'.
func ClaimNextSyncEntry(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, syncID repo.ULID) (repo.SyncOutEntry, bool, error) {
	nowMs := time.Now().UnixMilli()

	var row *sql.Row
	if dialect.SupportSkipLocked {
		// Postgres native atomic claim with SKIP LOCKED for multi-pod safety.
		rawSQL := fmt.Sprintf(`
WITH next_row AS (
    SELECT local_entry_id
    FROM entries_sync_out
    WHERE sync_id = $1
      AND (
          status = 'pending'
          OR (status = 'failed' AND next_retry_at IS NOT NULL AND next_retry_at <= $2)
      )
    ORDER BY local_entry_id ASC
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
UPDATE entries_sync_out e
SET status = 'in_progress'
FROM next_row
WHERE e.sync_id = $1 AND e.local_entry_id = next_row.local_entry_id
RETURNING %s`, syncOutReturningPrefixed("e"))
		row = db.QueryRowContext(ctx, rawSQL, syncID, nowMs)
	} else {
		// SQLite single-statement atomic FIFO claim (SQLite 3.35+ RETURNING).
		rawSQL := fmt.Sprintf(`
UPDATE entries_sync_out
SET status = 'in_progress'
WHERE sync_id = ?
  AND local_entry_id = (
      SELECT local_entry_id
      FROM entries_sync_out
      WHERE sync_id = ?
        AND (
            status = 'pending'
            OR (status = 'failed' AND next_retry_at IS NOT NULL AND next_retry_at <= ?)
        )
      ORDER BY local_entry_id ASC
      LIMIT 1
  )
RETURNING %s`, strings.Join(syncOutSelectColumns, ", "))
		row = db.QueryRowContext(ctx, rawSQL, syncID, syncID, nowMs)
	}

	claimed, err := scanSyncOutEntry(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.SyncOutEntry{}, false, nil
		}
		return repo.SyncOutEntry{}, false, fmt.Errorf("failed to claim next sync entry: %w", err)
	}
	return claimed, true, nil
}

func MarkSyncEntrySynced(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, syncID repo.ULID, localEntryID, remoteEntryID int64, remoteCreatedAt time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin mark synced tx: %w", err)
	}
	defer tx.Rollback()

	nowMs := time.Now().UnixMilli()
	createdMs := nowMs
	if !remoteCreatedAt.IsZero() {
		createdMs = remoteCreatedAt.UnixMilli()
	}

	updOut, updOutArgs, err := builder.Update("entries_sync_out").
		Set("status", string(repo.SyncStatusSynced)).
		Set("remote_entry_id", remoteEntryID).
		Set("remote_created_at", createdMs).
		Set("next_retry_at", nil).
		Set("last_error", "").
		Where(squirrel.Eq{"sync_id": syncID, "local_entry_id": localEntryID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build mark synced query: %w", err)
	}
	res, err := tx.ExecContext(ctx, updOut, updOutArgs...)
	if err != nil {
		return fmt.Errorf("failed to mark entries_sync_out synced: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Entry was deleted locally while uploading; do not overwrite rule status.
		return nil
	}

	updSync, updSyncArgs, err := builder.Update("database_syncs").
		Set("last_error", "").
		Set("last_synced_at", nowMs).
		Where(squirrel.Eq{"id": syncID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build update sync stats query: %w", err)
	}
	if _, err := tx.ExecContext(ctx, updSync, updSyncArgs...); err != nil {
		return fmt.Errorf("failed to update database_syncs last_synced_at: %w", err)
	}

	return tx.Commit()
}

func MarkSyncEntryFailed(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, syncID repo.ULID, localEntryID int64, attempts int, nextRetryAt time.Time, lastError string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin mark failed tx: %w", err)
	}
	defer tx.Rollback()

	var nextRetryVal any
	if !nextRetryAt.IsZero() {
		nextRetryVal = nextRetryAt.UnixMilli()
	}
	nowMs := time.Now().UnixMilli()

	updOut, updOutArgs, err := builder.Update("entries_sync_out").
		Set("status", string(repo.SyncStatusFailed)).
		Set("attempts", attempts).
		Set("next_retry_at", nextRetryVal).
		Set("last_error", lastError).
		Where(squirrel.Eq{"sync_id": syncID, "local_entry_id": localEntryID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build mark failed query: %w", err)
	}
	res, err := tx.ExecContext(ctx, updOut, updOutArgs...)
	if err != nil {
		return fmt.Errorf("failed to mark entries_sync_out failed: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Concurrently deleted; treat cleanly.
		return nil
	}

	updSync, updSyncArgs, err := builder.Update("database_syncs").
		Set("last_error", lastError).
		Set("last_error_at", nowMs).
		Where(squirrel.Eq{"id": syncID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build update database_syncs error query: %w", err)
	}
	if _, err := tx.ExecContext(ctx, updSync, updSyncArgs...); err != nil {
		return fmt.Errorf("failed to update database_syncs last_error: %w", err)
	}

	return tx.Commit()
}

func DeleteSyncOutEntry(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, syncID repo.ULID, localEntryID int64) (bool, error) {
	query, args, err := builder.Delete("entries_sync_out").
		Where(squirrel.Eq{"sync_id": syncID, "local_entry_id": localEntryID}).
		ToSql()
	if err != nil {
		return false, fmt.Errorf("failed to build delete sync out query: %w", err)
	}
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("failed to delete entries_sync_out row: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func ListSyncOutEntries(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, syncID repo.ULID, opts repo.SyncOutQueryOptions) ([]repo.SyncOutEntry, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	} else if limit > repo.MaxQueryLimit {
		return nil, fmt.Errorf("%w: limit cannot exceed %d", customerrors.ErrValidation, repo.MaxQueryLimit)
	}
	if opts.Offset < 0 {
		return nil, fmt.Errorf("%w: offset cannot be negative", customerrors.ErrValidation)
	}

	b := builder.Select(syncOutSelectColumns...).
		From("entries_sync_out").
		Where(squirrel.Eq{"sync_id": syncID}).
		OrderBy("local_entry_id ASC").
		Limit(uint64(limit)).
		Offset(uint64(opts.Offset))

	if opts.Status != "" {
		if !repo.IsValidSyncOutStatus(opts.Status) {
			return nil, fmt.Errorf("%w: invalid sync status %q", customerrors.ErrValidation, opts.Status)
		}
		b = b.Where(squirrel.Eq{"status": string(opts.Status)})
	}

	query, args, err := b.ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build list sync entries query: %w", err)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query entries_sync_out: %w", err)
	}
	defer rows.Close()
	return scanRows(rows, "entries_sync_out", scanSyncOutEntry)
}
