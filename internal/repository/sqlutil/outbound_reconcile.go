package sqlutil

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
)

// CleanupEntryOutboundTx immediately deletes matching entries_idempotency and
// database-scoped entries_sync_out rows inside the caller's entry-deletion tx,
// populating UnsyncedSyncDeleted in place on each DeletedEntryMeta.
func CleanupEntryOutboundTx(
	ctx context.Context,
	tx *sql.Tx,
	builder squirrel.StatementBuilderType,
	dbID repo.ULID,
	deletedMetas []repo.DeletedEntryMeta,
) error {
	if len(deletedMetas) == 0 {
		return nil
	}

	entryIDs := make([]int64, len(deletedMetas))
	for i := range deletedMetas {
		entryIDs[i] = deletedMetas[i].ID
	}

	delIdemQuery, delIdemArgs, err := builder.Delete("entries_idempotency").
		Where(squirrel.Eq{"database_id": dbID, "entry_id": entryIDs}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build idempotency cleanup query: %w", err)
	}
	if _, err := tx.ExecContext(ctx, delIdemQuery, delIdemArgs...); err != nil {
		return fmt.Errorf("failed to delete entries_idempotency rows: %w", err)
	}

	delSyncQuery, delSyncArgs, err := builder.Delete("entries_sync_out").
		Where(squirrel.Eq{"local_entry_id": entryIDs}).
		Where(squirrel.Expr("sync_id IN (SELECT id FROM database_syncs WHERE database_id = ?)", dbID)).
		Suffix("RETURNING local_entry_id, status").
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build entries_sync_out cleanup query: %w", err)
	}

	rows, err := tx.QueryContext(ctx, delSyncQuery, delSyncArgs...)
	if err != nil {
		return fmt.Errorf("failed to delete entries_sync_out rows: %w", err)
	}
	defer rows.Close()

	var idxByID map[int64]int
	for rows.Next() {
		var entryID int64
		var statusStr string
		if err := rows.Scan(&entryID, &statusStr); err != nil {
			return fmt.Errorf("failed to scan deleted entries_sync_out row: %w", err)
		}
		if !repo.SyncOutStatus(statusStr).IsUnsynced() {
			continue
		}
		if len(deletedMetas) == 1 {
			if deletedMetas[0].ID == entryID {
				deletedMetas[0].UnsyncedSyncDeleted++
			}
			continue
		}
		if idxByID == nil {
			idxByID = make(map[int64]int, len(deletedMetas))
			for i := range deletedMetas {
				idxByID[deletedMetas[i].ID] = i
			}
		}
		if idx, ok := idxByID[entryID]; ok {
			deletedMetas[idx].UnsyncedSyncDeleted++
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("deleted entries_sync_out row iteration error: %w", err)
	}
	return nil
}

// ReconcileOutboundTables reconciles entries_sync_out and entries_idempotency
// during Recovery Phase 3 without buffering orphaned entry IDs in memory.
func ReconcileOutboundTables(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dryRun bool) (repo.OutboundRecoveryReport, error) {
	var report repo.OutboundRecoveryReport
	if err := reconcileSyncOut(ctx, db, builder, dryRun, &report); err != nil {
		return report, err
	}
	if err := reconcileIdempotency(ctx, db, builder, dryRun, &report); err != nil {
		return report, err
	}
	return report, nil
}

func reconcileSyncOut(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dryRun bool, report *repo.OutboundRecoveryReport) error {
	type syncTarget struct {
		syncID repo.ULID
		dbID   repo.ULID
	}
	syncListQuery, syncListArgs, err := builder.Select("id", "database_id").From("database_syncs").ToSql()
	if err != nil {
		return err
	}
	syncTargets, err := func() ([]syncTarget, error) {
		rows, err := db.QueryContext(ctx, syncListQuery, syncListArgs...)
		if err != nil {
			return nil, fmt.Errorf("failed to query database_syncs for recovery: %w", err)
		}
		defer rows.Close()
		var out []syncTarget
		for rows.Next() {
			var t syncTarget
			if err := rows.Scan(&t.syncID, &t.dbID); err != nil {
				return nil, err
			}
			out = append(out, t)
		}
		return out, rows.Err()
	}()
	if err != nil {
		return err
	}

	orphanedInProgress := 0
	for _, t := range syncTargets {
		entriesTable := entriesTableName(t.dbID)
		orphanPred := squirrel.Expr(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %s e WHERE e.id = entries_sync_out.local_entry_id)`, entriesTable))

		if dryRun {
			q, args, err := builder.Select("status", "COUNT(1)").
				From("entries_sync_out").
				Where(squirrel.Eq{"sync_id": t.syncID}).
				Where(orphanPred).
				GroupBy("status").
				ToSql()
			if err != nil {
				return err
			}
			if err := func() error {
				rows, err := db.QueryContext(ctx, q, args...)
				if err != nil {
					return fmt.Errorf("failed to scan orphaned entries_sync_out for sync %s: %w", t.syncID, err)
				}
				defer rows.Close()
				for rows.Next() {
					var statusStr string
					var cnt int
					if err := rows.Scan(&statusStr, &cnt); err != nil {
						return err
					}
					st := repo.SyncOutStatus(statusStr)
					report.OrphanedSyncRowsRemoved += cnt
					if st.IsUnsynced() {
						report.UnsyncedSyncOrphansLogged += cnt
					}
					if st == repo.SyncStatusInProgress {
						orphanedInProgress += cnt
					}
				}
				return rows.Err()
			}(); err != nil {
				return err
			}
			continue
		}

		q, args, err := builder.Delete("entries_sync_out").
			Where(squirrel.Eq{"sync_id": t.syncID}).
			Where(orphanPred).
			Suffix("RETURNING status").
			ToSql()
		if err != nil {
			return err
		}
		if err := func() error {
			rows, err := db.QueryContext(ctx, q, args...)
			if err != nil {
				return fmt.Errorf("failed to delete orphaned entries_sync_out for sync %s: %w", t.syncID, err)
			}
			defer rows.Close()
			for rows.Next() {
				var statusStr string
				if err := rows.Scan(&statusStr); err != nil {
					return err
				}
				report.OrphanedSyncRowsRemoved++
				if repo.SyncOutStatus(statusStr).IsUnsynced() {
					report.UnsyncedSyncOrphansLogged++
				}
			}
			return rows.Err()
		}(); err != nil {
			return err
		}
	}

	if dryRun {
		cnt, err := countMatchingRows(ctx, db, builder, "entries_sync_out", squirrel.Eq{"status": string(repo.SyncStatusInProgress)})
		if err != nil {
			return err
		}
		if cnt > orphanedInProgress {
			report.StuckInProgressReset = cnt - orphanedInProgress
		}
		return nil
	}

	resetQuery, resetArgs, err := builder.Update("entries_sync_out").
		Set("status", string(repo.SyncStatusPending)).
		Set("next_retry_at", nil).
		Where(squirrel.Eq{"status": string(repo.SyncStatusInProgress)}).
		ToSql()
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, resetQuery, resetArgs...)
	if err != nil {
		return fmt.Errorf("failed to reset stuck in_progress sync rows: %w", err)
	}
	n, _ := res.RowsAffected()
	report.StuckInProgressReset = int(n)
	return nil
}

func reconcileIdempotency(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dryRun bool, report *repo.OutboundRecoveryReport) error {
	staleRemoved, err := countOrDelete(ctx, db, builder, "entries_idempotency", dryRun, squirrel.Eq{"entry_id": nil})
	if err != nil {
		return fmt.Errorf("failed to reconcile stale entries_idempotency placeholders: %w", err)
	}
	report.StalePlaceholdersRemoved = staleRemoved

	dbListQuery, dbListArgs, err := builder.Select("DISTINCT database_id").
		From("entries_idempotency").
		Where(squirrel.NotEq{"entry_id": nil}).
		ToSql()
	if err != nil {
		return err
	}
	idemDBs, err := func() ([]repo.ULID, error) {
		rows, err := db.QueryContext(ctx, dbListQuery, dbListArgs...)
		if err != nil {
			return nil, fmt.Errorf("failed to query entries_idempotency databases: %w", err)
		}
		defer rows.Close()
		var out []repo.ULID
		for rows.Next() {
			var dbID repo.ULID
			if err := rows.Scan(&dbID); err != nil {
				return nil, err
			}
			out = append(out, dbID)
		}
		return out, rows.Err()
	}()
	if err != nil {
		return err
	}

	for _, dbID := range idemDBs {
		entriesTable := entriesTableName(dbID)
		n, err := countOrDelete(
			ctx, db, builder, "entries_idempotency", dryRun,
			squirrel.Eq{"database_id": dbID},
			squirrel.NotEq{"entry_id": nil},
			squirrel.Expr(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %s e WHERE e.id = entries_idempotency.entry_id)`, entriesTable)),
		)
		if err != nil {
			return fmt.Errorf("failed to reconcile orphaned entries_idempotency rows for database %s: %w", dbID, err)
		}
		report.OrphanedIdempotencyRows += n
	}

	return nil
}

func countMatchingRows(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, table string, preds ...any) (int, error) {
	b := builder.Select("COUNT(1)").From(table)
	for _, p := range preds {
		b = b.Where(p)
	}
	q, args, err := b.ToSql()
	if err != nil {
		return 0, err
	}
	var cnt int
	if err := db.QueryRowContext(ctx, q, args...).Scan(&cnt); err != nil {
		return 0, err
	}
	return cnt, nil
}

func countOrDelete(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, table string, dryRun bool, preds ...any) (int, error) {
	if dryRun {
		return countMatchingRows(ctx, db, builder, table, preds...)
	}
	b := builder.Delete(table)
	for _, p := range preds {
		b = b.Where(p)
	}
	q, args, err := b.ToSql()
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
