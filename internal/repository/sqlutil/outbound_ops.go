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

// OutboundDialect configures the small driver-specific hooks needed by shared
// repository implementations for webhooks, sync, idempotency, and recovery.
type OutboundDialect struct {
	IsUniqueErr       func(error) bool
	IsUndefinedTable  func(error) bool
	SearchDialect     SearchDialect
	SupportSkipLocked bool
}

func checkDatabaseExists(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID) error {
	query, args, err := builder.Select("1").From("databases").Where(squirrel.Eq{"id": dbID}).Limit(1).ToSql()
	if err != nil {
		return fmt.Errorf("failed to build database existence query: %w", err)
	}
	var one int
	if err := db.QueryRowContext(ctx, query, args...).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return customerrors.ErrNotFound
		}
		return fmt.Errorf("failed to check database existence: %w", err)
	}
	return nil
}

// --- Webhooks ---

func CreateDatabaseWebhook(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, wh repo.DatabaseWebhook) (repo.DatabaseWebhook, error) {
	if wh.ID.IsZero() || wh.DatabaseID.IsZero() {
		return repo.DatabaseWebhook{}, fmt.Errorf("%w: webhook id and database_id are required", customerrors.ErrValidation)
	}
	if err := checkDatabaseExists(ctx, db, builder, wh.DatabaseID); err != nil {
		return repo.DatabaseWebhook{}, err
	}

	headersJSON, err := MarshalStringMap(wh.Headers)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to encode headers: %w", err)
	}
	filterNull, err := MarshalFilterGroup(wh.Filter)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to encode filter: %w", err)
	}

	nowMs := time.Now().UnixMilli()
	if wh.CreatedAt.IsZero() {
		wh.CreatedAt = time.UnixMilli(nowMs)
	}
	if wh.UpdatedAt.IsZero() {
		wh.UpdatedAt = wh.CreatedAt
	}

	query, args, err := builder.Insert("database_webhooks").
		Columns("id", "database_id", "name", "url", "events", "headers", "filter", "enabled", "created_at", "updated_at").
		Values(wh.ID, wh.DatabaseID, wh.Name, wh.URL, uint32(wh.Events), headersJSON, filterNull, wh.Enabled, wh.CreatedAt.UnixMilli(), wh.UpdatedAt.UnixMilli()).
		ToSql()
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to build create webhook query: %w", err)
	}

	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		if dialect.IsUniqueErr != nil && dialect.IsUniqueErr(err) {
			return repo.DatabaseWebhook{}, customerrors.ErrConflict
		}
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to insert webhook: %w", err)
	}
	if wh.Headers == nil {
		wh.Headers = map[string]string{}
	}
	return wh, nil
}

func GetDatabaseWebhook(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, webhookID repo.ULID) (repo.DatabaseWebhook, error) {
	query, args, err := builder.Select(WebhookSelectColumns...).
		From("database_webhooks").
		Where(squirrel.Eq{"database_id": dbID, "id": webhookID}).
		ToSql()
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to build get webhook query: %w", err)
	}
	wh, err := ScanDatabaseWebhook(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseWebhook{}, customerrors.ErrNotFound
		}
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to query webhook: %w", err)
	}
	return wh, nil
}

func ListDatabaseWebhooks(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID) ([]repo.DatabaseWebhook, error) {
	if err := checkDatabaseExists(ctx, db, builder, dbID); err != nil {
		return nil, err
	}
	query, args, err := builder.Select(WebhookSelectColumns...).
		From("database_webhooks").
		Where(squirrel.Eq{"database_id": dbID}).
		OrderBy("created_at ASC", "id ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build list webhooks query: %w", err)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list webhooks: %w", err)
	}
	defer rows.Close()
	webhooks, err := ScanDatabaseWebhookRows(rows)
	if err != nil {
		return nil, err
	}
	if webhooks == nil {
		return []repo.DatabaseWebhook{}, nil
	}
	return webhooks, nil
}

func UpdateDatabaseWebhook(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, wh repo.DatabaseWebhook) (repo.DatabaseWebhook, error) {
	headersJSON, err := MarshalStringMap(wh.Headers)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to encode headers: %w", err)
	}
	filterNull, err := MarshalFilterGroup(wh.Filter)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to encode filter: %w", err)
	}
	updatedMs := time.Now().UnixMilli()
	wh.UpdatedAt = time.UnixMilli(updatedMs)

	query, args, err := builder.Update("database_webhooks").
		Set("name", wh.Name).
		Set("url", wh.URL).
		Set("events", uint32(wh.Events)).
		Set("headers", headersJSON).
		Set("filter", filterNull).
		Set("enabled", wh.Enabled).
		Set("updated_at", updatedMs).
		Where(squirrel.Eq{"database_id": wh.DatabaseID, "id": wh.ID}).
		ToSql()
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to build update webhook query: %w", err)
	}

	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		if dialect.IsUniqueErr != nil && dialect.IsUniqueErr(err) {
			return repo.DatabaseWebhook{}, customerrors.ErrConflict
		}
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to update webhook: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return repo.DatabaseWebhook{}, customerrors.ErrNotFound
	}
	if wh.Headers == nil {
		wh.Headers = map[string]string{}
	}
	return wh, nil
}

func DeleteDatabaseWebhook(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, webhookID repo.ULID) error {
	query, args, err := builder.Delete("database_webhooks").
		Where(squirrel.Eq{"database_id": dbID, "id": webhookID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build delete webhook query: %w", err)
	}
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to delete webhook: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return customerrors.ErrNotFound
	}
	return nil
}

// --- Sync Rules ---

func CreateDatabaseSync(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, s repo.DatabaseSync) (repo.DatabaseSync, error) {
	if s.ID.IsZero() || s.DatabaseID.IsZero() || s.RemoteDatabaseID.IsZero() {
		return repo.DatabaseSync{}, fmt.Errorf("%w: sync id, database_id, and remote_database_id are required", customerrors.ErrValidation)
	}
	if err := checkDatabaseExists(ctx, db, builder, s.DatabaseID); err != nil {
		return repo.DatabaseSync{}, err
	}

	filterNull, err := MarshalFilterGroup(s.Filter)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to encode filter: %w", err)
	}
	staticJSON, err := MarshalAnyMap(s.StaticFields)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to encode static_fields: %w", err)
	}

	if s.APIKeyHint == "" {
		s.APIKeyHint = FormatAPIKeyHint(s.APIKey)
	}
	nowMs := time.Now().UnixMilli()
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.UnixMilli(nowMs)
	}
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = s.CreatedAt
	}

	if s.SyncCursorID < 0 {
		return repo.DatabaseSync{}, fmt.Errorf("%w: sync_cursor_id cannot be negative", customerrors.ErrValidation)
	}
	query, args, err := builder.Insert("database_syncs").
		Columns(
			"id", "database_id", "name", "remote_url", "remote_database_id",
			"api_key", "api_key_hint", "filter", "static_fields", "enabled", "sync_cursor_id",
			"last_error", "last_error_at", "last_synced_at", "created_at", "updated_at",
		).
		Values(
			s.ID, s.DatabaseID, s.Name, s.RemoteURL, s.RemoteDatabaseID,
			s.APIKey, s.APIKeyHint, filterNull, staticJSON, s.Enabled, s.SyncCursorID,
			"", nil, nil, s.CreatedAt.UnixMilli(), s.UpdatedAt.UnixMilli(),
		).
		ToSql()
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to build create sync query: %w", err)
	}

	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		if dialect.IsUniqueErr != nil && dialect.IsUniqueErr(err) {
			return repo.DatabaseSync{}, customerrors.ErrConflict
		}
		return repo.DatabaseSync{}, fmt.Errorf("failed to insert sync rule: %w", err)
	}
	if s.StaticFields == nil {
		s.StaticFields = map[string]any{}
	}
	return s, nil
}

func GetDatabaseSync(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, syncID repo.ULID) (repo.DatabaseSync, error) {
	query, args, err := builder.Select(SyncSelectColumns...).
		From("database_syncs").
		Where(squirrel.Eq{"database_id": dbID, "id": syncID}).
		ToSql()
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to build get sync query: %w", err)
	}
	s, err := ScanDatabaseSync(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseSync{}, customerrors.ErrNotFound
		}
		return repo.DatabaseSync{}, fmt.Errorf("failed to query sync rule: %w", err)
	}
	return s, nil
}

func ListDatabaseSyncs(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID) ([]repo.DatabaseSync, error) {
	if err := checkDatabaseExists(ctx, db, builder, dbID); err != nil {
		return nil, err
	}
	query, args, err := builder.Select(SyncSelectColumns...).
		From("database_syncs").
		Where(squirrel.Eq{"database_id": dbID}).
		OrderBy("created_at ASC", "id ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build list syncs query: %w", err)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list sync rules: %w", err)
	}
	defer rows.Close()
	list, err := ScanDatabaseSyncRows(rows)
	if err != nil {
		return nil, err
	}
	if list == nil {
		return []repo.DatabaseSync{}, nil
	}
	return list, nil
}

func ListAllEnabledSyncs(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType) ([]repo.DatabaseSync, error) {
	query, args, err := builder.Select(SyncSelectColumns...).
		From("database_syncs").
		Where(squirrel.Eq{"enabled": true}).
		OrderBy("created_at ASC", "id ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build list enabled syncs query: %w", err)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list enabled sync rules: %w", err)
	}
	defer rows.Close()
	list, err := ScanDatabaseSyncRows(rows)
	if err != nil {
		return nil, err
	}
	if list == nil {
		return []repo.DatabaseSync{}, nil
	}
	return list, nil
}

func UpdateDatabaseSync(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, s repo.DatabaseSync) (repo.DatabaseSync, error) {
	filterNull, err := MarshalFilterGroup(s.Filter)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to encode filter: %w", err)
	}
	staticJSON, err := MarshalAnyMap(s.StaticFields)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to encode static_fields: %w", err)
	}
	if s.APIKeyHint == "" && s.APIKey != "" {
		s.APIKeyHint = FormatAPIKeyHint(s.APIKey)
	}
	updatedMs := time.Now().UnixMilli()
	s.UpdatedAt = time.UnixMilli(updatedMs)

	query, args, err := builder.Update("database_syncs").
		Set("name", s.Name).
		Set("api_key", s.APIKey).
		Set("api_key_hint", s.APIKeyHint).
		Set("filter", filterNull).
		Set("static_fields", staticJSON).
		Set("enabled", s.Enabled).
		Set("updated_at", updatedMs).
		Where(squirrel.Eq{"database_id": s.DatabaseID, "id": s.ID}).
		Suffix("RETURNING " + strings.Join(SyncSelectColumns, ", ")).
		ToSql()
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to build update sync query: %w", err)
	}

	updated, err := ScanDatabaseSync(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseSync{}, customerrors.ErrNotFound
		}
		if dialect.IsUniqueErr != nil && dialect.IsUniqueErr(err) {
			return repo.DatabaseSync{}, customerrors.ErrConflict
		}
		return repo.DatabaseSync{}, fmt.Errorf("failed to update sync rule: %w", err)
	}
	return updated, nil
}

func DeleteDatabaseSync(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, syncID repo.ULID) error {
	query, args, err := builder.Delete("database_syncs").
		Where(squirrel.Eq{"database_id": dbID, "id": syncID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build delete sync query: %w", err)
	}
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to delete sync rule: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return customerrors.ErrNotFound
	}
	return nil
}

// --- Outbound Sync Queue ---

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

	if dialect.SupportSkipLocked {
		// Postgres native atomic claim with SKIP LOCKED for multi-pod safety.
		rawSQL := `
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
RETURNING e.sync_id, e.local_entry_id, e.remote_entry_id, e.remote_created_at, e.status, e.attempts, e.next_retry_at, e.last_error`
		entry, err := ScanSyncOutEntry(db.QueryRowContext(ctx, rawSQL, syncID, nowMs))
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return repo.SyncOutEntry{}, false, nil
			}
			return repo.SyncOutEntry{}, false, fmt.Errorf("failed to claim next sync entry: %w", err)
		}
		return entry, true, nil
	}

	// SQLite transactional FIFO claim
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return repo.SyncOutEntry{}, false, fmt.Errorf("failed to begin claim sync tx: %w", err)
	}
	defer tx.Rollback()

	selectQuery, selectArgs, err := builder.Select("local_entry_id").
		From("entries_sync_out").
		Where(squirrel.And{
			squirrel.Eq{"sync_id": syncID},
			squirrel.Or{
				squirrel.Eq{"status": string(repo.SyncStatusPending)},
				squirrel.And{
					squirrel.Eq{"status": string(repo.SyncStatusFailed)},
					squirrel.NotEq{"next_retry_at": nil},
					squirrel.LtOrEq{"next_retry_at": nowMs},
				},
			},
		}).
		OrderBy("local_entry_id ASC").
		Limit(1).
		ToSql()
	if err != nil {
		return repo.SyncOutEntry{}, false, fmt.Errorf("failed to build select due sync query: %w", err)
	}

	var localEntryID int64
	if err := tx.QueryRowContext(ctx, selectQuery, selectArgs...).Scan(&localEntryID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.SyncOutEntry{}, false, nil
		}
		return repo.SyncOutEntry{}, false, fmt.Errorf("failed to query due sync entry: %w", err)
	}

	updQuery, updArgs, err := builder.Update("entries_sync_out").
		Set("status", string(repo.SyncStatusInProgress)).
		Where(squirrel.And{
			squirrel.Eq{"sync_id": syncID, "local_entry_id": localEntryID},
			squirrel.Eq{"status": []string{string(repo.SyncStatusPending), string(repo.SyncStatusFailed)}},
		}).
		Suffix("RETURNING " + strings.Join(SyncOutSelectColumns, ", ")).
		ToSql()
	if err != nil {
		return repo.SyncOutEntry{}, false, fmt.Errorf("failed to build update claim sync query: %w", err)
	}

	claimed, err := ScanSyncOutEntry(tx.QueryRowContext(ctx, updQuery, updArgs...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.SyncOutEntry{}, false, nil
		}
		return repo.SyncOutEntry{}, false, fmt.Errorf("failed to claim due sync entry: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return repo.SyncOutEntry{}, false, fmt.Errorf("failed to commit claim sync tx: %w", err)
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
	n, _ := res.RowsAffected()
	if n == 0 {
		// Entry was deleted locally while uploading; do not overwrite rule status.
		return tx.Commit()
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
	n, _ := res.RowsAffected()
	if n == 0 {
		// Concurrently deleted; treat cleanly.
		return tx.Commit()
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
	offset := opts.Offset
	if offset < 0 {
		return nil, fmt.Errorf("%w: offset cannot be negative", customerrors.ErrValidation)
	}

	b := builder.Select(SyncOutSelectColumns...).
		From("entries_sync_out").
		Where(squirrel.Eq{"sync_id": syncID}).
		OrderBy("local_entry_id ASC").
		Limit(uint64(limit)).
		Offset(uint64(offset))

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
	items, err := ScanSyncOutEntryRows(rows)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return []repo.SyncOutEntry{}, nil
	}
	return items, nil
}

func GetMaxEntryID(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, dbID repo.ULID) (int64, error) {
	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	query, args, err := builder.Select("COALESCE(MAX(id), 0)").
		From(tableName).
		ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build get max entry id query: %w", err)
	}
	var maxID int64
	if err := db.QueryRowContext(ctx, query, args...).Scan(&maxID); err != nil {
		if dialect.IsUndefinedTable != nil && dialect.IsUndefinedTable(err) {
			return 0, customerrors.ErrNotFound
		}
		return 0, fmt.Errorf("failed to query max entry id: %w", err)
	}
	return maxID, nil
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
	n, _ := res.RowsAffected()
	if n == 0 {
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

	tableName := fmt.Sprintf(`"entries_%s"`, syncRule.DatabaseID.String())
	maxQuery, maxArgs, err := builder.Select("COALESCE(MAX(id), 0)").From(tableName).ToSql()
	if err != nil {
		return repo.SyncScanResult{}, fmt.Errorf("failed to build max entry id query: %w", err)
	}
	var maxID int64
	if err := tx.QueryRowContext(ctx, maxQuery, maxArgs...).Scan(&maxID); err != nil {
		if dialect.IsUndefinedTable != nil && dialect.IsUndefinedTable(err) {
			return repo.SyncScanResult{}, customerrors.ErrNotFound
		}
		return repo.SyncScanResult{}, fmt.Errorf("failed to query max entry id: %w", err)
	}

	// Never advance sync_cursor_id past any in-flight entry (Processing/Queued), such as
	// an active bulk import or slow async media job, so those entries are scanned once Ready.
	minInFlightQuery, minInFlightArgs, err := builder.Select("COALESCE(MIN(id), 0)").
		From(tableName).
		Where(squirrel.Gt{"id": currentCursor}).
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
	casRows, _ := casRes.RowsAffected()
	if casRows == 0 {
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

// --- Inbound Idempotency ---

func ClaimIdempotencyKey(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID, key string) (repo.IdempotencyClaimResult, error) {
	if err := checkDatabaseExists(ctx, db, builder, dbID); err != nil {
		return repo.IdempotencyClaimResult{}, err
	}

	const maxClaimAttempts = 3
	for attempt := 0; attempt < maxClaimAttempts; attempt++ {
		nowMs := time.Now().UnixMilli()
		insQuery, insArgs, err := builder.Insert("entries_idempotency").
			Columns("database_id", "idempotency_key", "entry_id", "created_at").
			Values(dbID, key, nil, nowMs).
			Suffix("ON CONFLICT (database_id, idempotency_key) DO NOTHING").
			ToSql()
		if err != nil {
			return repo.IdempotencyClaimResult{}, fmt.Errorf("failed to build claim idempotency query: %w", err)
		}

		res, err := db.ExecContext(ctx, insQuery, insArgs...)
		if err != nil {
			if errors.Is(checkDatabaseExists(ctx, db, builder, dbID), customerrors.ErrNotFound) {
				return repo.IdempotencyClaimResult{}, customerrors.ErrNotFound
			}
			return repo.IdempotencyClaimResult{}, fmt.Errorf("failed to claim idempotency key: %w", err)
		}
		if rows, _ := res.RowsAffected(); rows == 1 {
			return repo.IdempotencyClaimResult{Claimed: true}, nil
		}

		selQuery, selArgs, err := builder.Select("entry_id").
			From("entries_idempotency").
			Where(squirrel.Eq{"database_id": dbID, "idempotency_key": key}).
			ToSql()
		if err != nil {
			return repo.IdempotencyClaimResult{}, fmt.Errorf("failed to build lookup idempotency query: %w", err)
		}
		var entryIDNull sql.NullInt64
		err = db.QueryRowContext(ctx, selQuery, selArgs...).Scan(&entryIDNull)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				// Concurrent rollback released the placeholder between INSERT and SELECT; retry.
				continue
			}
			return repo.IdempotencyClaimResult{}, fmt.Errorf("failed to query idempotency key: %w", err)
		}
		if !entryIDNull.Valid {
			return repo.IdempotencyClaimResult{InFlight: true}, nil
		}
		return repo.IdempotencyClaimResult{EntryID: entryIDNull.Int64}, nil
	}

	return repo.IdempotencyClaimResult{}, fmt.Errorf("failed to claim idempotency key after %d retries", maxClaimAttempts)
}

func BindIdempotencyKey(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID, key string, entryID int64) error {
	query, args, err := builder.Update("entries_idempotency").
		Set("entry_id", entryID).
		Where(squirrel.Eq{"database_id": dbID, "idempotency_key": key}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build bind idempotency query: %w", err)
	}
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to bind idempotency key: %w", err)
	}
	return nil
}

func ReleaseIdempotencyKey(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID, key string, expectedEntryID int64) error {
	b := builder.Delete("entries_idempotency").
		Where(squirrel.Eq{"database_id": dbID, "idempotency_key": key})
	if expectedEntryID == repo.NoEntryID {
		b = b.Where(squirrel.Eq{"entry_id": nil})
	} else {
		b = b.Where(squirrel.Eq{"entry_id": expectedEntryID})
	}
	query, args, err := b.ToSql()
	if err != nil {
		return fmt.Errorf("failed to build release idempotency query: %w", err)
	}
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to release idempotency key: %w", err)
	}
	return nil
}

// --- In-Transaction Entry Deletion Cleanup ---

// CleanupEntryOutboundTx immediately deletes matching entries_idempotency and
// database-scoped entries_sync_out rows inside the caller's entry-deletion tx,
// returning a map of entry_id -> count of unsynced (pending/in_progress/failed)
// sync rows removed.
func CleanupEntryOutboundTx(
	ctx context.Context,
	tx *sql.Tx,
	builder squirrel.StatementBuilderType,
	dbID repo.ULID,
	entryIDs []int64,
) (map[int64]int, error) {
	if len(entryIDs) == 0 {
		return nil, nil
	}

	delIdemQuery, delIdemArgs, err := builder.Delete("entries_idempotency").
		Where(squirrel.Eq{"database_id": dbID, "entry_id": entryIDs}).
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build idempotency cleanup query: %w", err)
	}
	if _, err := tx.ExecContext(ctx, delIdemQuery, delIdemArgs...); err != nil {
		return nil, fmt.Errorf("failed to delete entries_idempotency rows: %w", err)
	}

	delSyncQuery, delSyncArgs, err := builder.Delete("entries_sync_out").
		Where(squirrel.Eq{"local_entry_id": entryIDs}).
		Where(squirrel.Expr("sync_id IN (SELECT id FROM database_syncs WHERE database_id = ?)", dbID)).
		Suffix("RETURNING local_entry_id, status").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build entries_sync_out cleanup query: %w", err)
	}

	rows, err := tx.QueryContext(ctx, delSyncQuery, delSyncArgs...)
	if err != nil {
		return nil, fmt.Errorf("failed to delete entries_sync_out rows: %w", err)
	}
	defer rows.Close()

	unsyncedCounts := make(map[int64]int)
	for rows.Next() {
		var entryID int64
		var statusStr string
		if err := rows.Scan(&entryID, &statusStr); err != nil {
			return nil, fmt.Errorf("failed to scan deleted entries_sync_out row: %w", err)
		}
		st := repo.SyncOutStatus(statusStr)
		if st == repo.SyncStatusPending || st == repo.SyncStatusInProgress || st == repo.SyncStatusFailed {
			unsyncedCounts[entryID]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("deleted entries_sync_out row iteration error: %w", err)
	}
	return unsyncedCounts, nil
}

// --- Recovery Phase 3 Reconciliation ---

func ReconcileOutboundTables(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dryRun bool) (repo.OutboundRecoveryReport, error) {
	var report repo.OutboundRecoveryReport

	// 1. Reconcile entries_sync_out per sync rule -> entries_<database_id>
	type syncTarget struct {
		syncID repo.ULID
		dbID   repo.ULID
	}
	syncListQuery, syncListArgs, err := builder.Select("id", "database_id").From("database_syncs").ToSql()
	if err != nil {
		return report, err
	}
	sRows, err := db.QueryContext(ctx, syncListQuery, syncListArgs...)
	if err != nil {
		return report, fmt.Errorf("failed to query database_syncs for recovery: %w", err)
	}
	var syncTargets []syncTarget
	for sRows.Next() {
		var t syncTarget
		if err := sRows.Scan(&t.syncID, &t.dbID); err != nil {
			sRows.Close()
			return report, err
		}
		syncTargets = append(syncTargets, t)
	}
	if err := sRows.Err(); err != nil {
		sRows.Close()
		return report, err
	}
	sRows.Close()

	orphanedInProgress := 0
	for _, t := range syncTargets {
		entriesTable := fmt.Sprintf(`"entries_%s"`, t.dbID.String())
		orphanQuery, orphanArgs, err := builder.Select("local_entry_id", "status").
			From("entries_sync_out").
			Where(squirrel.Eq{"sync_id": t.syncID}).
			Where(squirrel.Expr(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %s e WHERE e.id = entries_sync_out.local_entry_id)`, entriesTable))).
			ToSql()
		if err != nil {
			return report, err
		}
		oRows, err := db.QueryContext(ctx, orphanQuery, orphanArgs...)
		if err != nil {
			return report, fmt.Errorf("failed to scan orphaned entries_sync_out for sync %s: %w", t.syncID, err)
		}
		var orphanIDs []int64
		for oRows.Next() {
			var localID int64
			var statusStr string
			if err := oRows.Scan(&localID, &statusStr); err != nil {
				oRows.Close()
				return report, err
			}
			orphanIDs = append(orphanIDs, localID)
			st := repo.SyncOutStatus(statusStr)
			if st == repo.SyncStatusInProgress {
				orphanedInProgress++
			}
			if st == repo.SyncStatusPending || st == repo.SyncStatusInProgress || st == repo.SyncStatusFailed {
				report.UnsyncedSyncOrphansLogged++
			}
		}
		if err := oRows.Err(); err != nil {
			oRows.Close()
			return report, err
		}
		oRows.Close()

		report.OrphanedSyncRowsRemoved += len(orphanIDs)
		if !dryRun && len(orphanIDs) > 0 {
			for _, chunk := range chunkInt64(orphanIDs, 500) {
				delQuery, delArgs, err := builder.Delete("entries_sync_out").
					Where(squirrel.Eq{"sync_id": t.syncID, "local_entry_id": chunk}).
					ToSql()
				if err != nil {
					return report, err
				}
				if _, err := db.ExecContext(ctx, delQuery, delArgs...); err != nil {
					return report, fmt.Errorf("failed to remove orphaned entries_sync_out rows: %w", err)
				}
			}
		}
	}

	// Reset remaining stuck 'in_progress' rows back to 'pending'.
	if dryRun {
		cntQuery, cntArgs, err := builder.Select("COUNT(1)").
			From("entries_sync_out").
			Where(squirrel.Eq{"status": string(repo.SyncStatusInProgress)}).
			ToSql()
		if err != nil {
			return report, err
		}
		var cnt int
		if err := db.QueryRowContext(ctx, cntQuery, cntArgs...).Scan(&cnt); err != nil {
			return report, err
		}
		if cnt > orphanedInProgress {
			report.StuckInProgressReset = cnt - orphanedInProgress
		}
	} else {
		resetQuery, resetArgs, err := builder.Update("entries_sync_out").
			Set("status", string(repo.SyncStatusPending)).
			Set("next_retry_at", nil).
			Where(squirrel.Eq{"status": string(repo.SyncStatusInProgress)}).
			ToSql()
		if err != nil {
			return report, err
		}
		res, err := db.ExecContext(ctx, resetQuery, resetArgs...)
		if err != nil {
			return report, fmt.Errorf("failed to reset stuck in_progress sync rows: %w", err)
		}
		n, _ := res.RowsAffected()
		report.StuckInProgressReset = int(n)
	}

	// 2. Clean up stale in-flight entries_idempotency placeholders (entry_id IS NULL)
	if dryRun {
		cntQuery, cntArgs, err := builder.Select("COUNT(1)").
			From("entries_idempotency").
			Where(squirrel.Eq{"entry_id": nil}).
			ToSql()
		if err != nil {
			return report, err
		}
		var cnt int
		if err := db.QueryRowContext(ctx, cntQuery, cntArgs...).Scan(&cnt); err != nil {
			return report, err
		}
		report.StalePlaceholdersRemoved = cnt
	} else {
		delStaleQuery, delStaleArgs, err := builder.Delete("entries_idempotency").
			Where(squirrel.Eq{"entry_id": nil}).
			ToSql()
		if err != nil {
			return report, err
		}
		res, err := db.ExecContext(ctx, delStaleQuery, delStaleArgs...)
		if err != nil {
			return report, fmt.Errorf("failed to delete stale entries_idempotency placeholders: %w", err)
		}
		n, _ := res.RowsAffected()
		report.StalePlaceholdersRemoved = int(n)
	}

	// 3. Clean up bound entries_idempotency rows pointing to non-existent entries
	dbListQuery, dbListArgs, err := builder.Select("DISTINCT database_id").
		From("entries_idempotency").
		Where(squirrel.NotEq{"entry_id": nil}).
		ToSql()
	if err != nil {
		return report, err
	}
	dRows, err := db.QueryContext(ctx, dbListQuery, dbListArgs...)
	if err != nil {
		return report, fmt.Errorf("failed to query entries_idempotency databases: %w", err)
	}
	var idemDBs []repo.ULID
	for dRows.Next() {
		var dbID repo.ULID
		if err := dRows.Scan(&dbID); err != nil {
			dRows.Close()
			return report, err
		}
		idemDBs = append(idemDBs, dbID)
	}
	if err := dRows.Err(); err != nil {
		dRows.Close()
		return report, err
	}
	dRows.Close()

	for _, dbID := range idemDBs {
		entriesTable := fmt.Sprintf(`"entries_%s"`, dbID.String())
		if dryRun {
			cntQuery, cntArgs, err := builder.Select("COUNT(1)").
				From("entries_idempotency").
				Where(squirrel.Eq{"database_id": dbID}).
				Where(squirrel.NotEq{"entry_id": nil}).
				Where(squirrel.Expr(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %s e WHERE e.id = entries_idempotency.entry_id)`, entriesTable))).
				ToSql()
			if err != nil {
				return report, err
			}
			var cnt int
			if err := db.QueryRowContext(ctx, cntQuery, cntArgs...).Scan(&cnt); err != nil {
				return report, err
			}
			report.OrphanedIdempotencyRows += cnt
		} else {
			delOrphanQuery, delOrphanArgs, err := builder.Delete("entries_idempotency").
				Where(squirrel.Eq{"database_id": dbID}).
				Where(squirrel.NotEq{"entry_id": nil}).
				Where(squirrel.Expr(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %s e WHERE e.id = entries_idempotency.entry_id)`, entriesTable))).
				ToSql()
			if err != nil {
				return report, err
			}
			res, err := db.ExecContext(ctx, delOrphanQuery, delOrphanArgs...)
			if err != nil {
				return report, fmt.Errorf("failed to delete orphaned entries_idempotency rows for database %s: %w", dbID, err)
			}
			n, _ := res.RowsAffected()
			report.OrphanedIdempotencyRows += int(n)
		}
	}

	return report, nil
}

func chunkInt64(ids []int64, size int) [][]int64 {
	var chunks [][]int64
	for start := 0; start < len(ids); start += size {
		end := min(start+size, len(ids))
		chunks = append(chunks, ids[start:end])
	}
	return chunks
}
