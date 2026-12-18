package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
)

func (r *SQLiteRepository) outboundDialect() sqlutil.OutboundDialect {
	if r.outboundDial.SearchDialect.CustomFieldsPrefix != "" {
		return r.outboundDial
	}
	return r.buildOutboundDialect()
}

func (r *SQLiteRepository) buildOutboundDialect() sqlutil.OutboundDialect {
	return sqlutil.OutboundDialect{
		IsUniqueErr: isSQLiteUniqueViolation,
		IsUndefinedTable: func(err error) bool {
			return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
		},
		SearchDialect: sqlutil.SearchDialect{
			CustomFieldsPrefix: customFieldsPrefix,
			MediaFieldAllowed:  r.isAllowedMediaField,
			FormatOperator: func(op string) string {
				upper := strings.ToUpper(op)
				if upper == "ILIKE" {
					return "LIKE"
				}
				return upper
			},
			CoordBoxExpr: func(cf repo.CustomFieldDef, box repo.BoundingBox) squirrel.Sqlizer {
				if box.MinLng <= box.MaxLng {
					return squirrel.Expr(
						fmt.Sprintf(`"%s%d_lat" >= ? AND "%s%d_lat" <= ? AND "%s%d_lng" >= ? AND "%s%d_lng" <= ?`, customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID),
						box.MinLat, box.MaxLat, box.MinLng, box.MaxLng,
					)
				}
				return squirrel.Expr(
					fmt.Sprintf(`"%s%d_lat" >= ? AND "%s%d_lat" <= ? AND ("%s%d_lng" >= ? OR "%s%d_lng" <= ?)`, customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID),
					box.MinLat, box.MaxLat, box.MinLng, box.MaxLng,
				)
			},
		},
		SupportSkipLocked: false,
	}
}

func (r *SQLiteRepository) CreateDatabaseWebhook(ctx context.Context, wh repo.DatabaseWebhook) (repo.DatabaseWebhook, error) {
	return sqlutil.CreateDatabaseWebhook(ctx, r.DB, r.Builder, r.outboundDialect(), wh)
}

func (r *SQLiteRepository) GetDatabaseWebhook(ctx context.Context, dbID, webhookID repo.ULID) (repo.DatabaseWebhook, error) {
	return sqlutil.GetDatabaseWebhook(ctx, r.DB, r.Builder, dbID, webhookID)
}

func (r *SQLiteRepository) ListDatabaseWebhooks(ctx context.Context, dbID repo.ULID) ([]repo.DatabaseWebhook, error) {
	return sqlutil.ListDatabaseWebhooks(ctx, r.DB, r.Builder, dbID)
}

func (r *SQLiteRepository) UpdateDatabaseWebhook(ctx context.Context, wh repo.DatabaseWebhook) (repo.DatabaseWebhook, error) {
	return sqlutil.UpdateDatabaseWebhook(ctx, r.DB, r.Builder, r.outboundDialect(), wh)
}

func (r *SQLiteRepository) DeleteDatabaseWebhook(ctx context.Context, dbID, webhookID repo.ULID) error {
	return sqlutil.DeleteDatabaseWebhook(ctx, r.DB, r.Builder, dbID, webhookID)
}

func (r *SQLiteRepository) CreateDatabaseSync(ctx context.Context, s repo.DatabaseSync) (repo.DatabaseSync, error) {
	return sqlutil.CreateDatabaseSync(ctx, r.DB, r.Builder, r.outboundDialect(), s)
}

func (r *SQLiteRepository) GetDatabaseSync(ctx context.Context, dbID, syncID repo.ULID) (repo.DatabaseSync, error) {
	return sqlutil.GetDatabaseSync(ctx, r.DB, r.Builder, dbID, syncID)
}

func (r *SQLiteRepository) ListDatabaseSyncs(ctx context.Context, dbID repo.ULID) ([]repo.DatabaseSync, error) {
	return sqlutil.ListDatabaseSyncs(ctx, r.DB, r.Builder, dbID)
}

func (r *SQLiteRepository) ListAllEnabledSyncs(ctx context.Context) ([]repo.DatabaseSync, error) {
	return sqlutil.ListAllEnabledSyncs(ctx, r.DB, r.Builder)
}

func (r *SQLiteRepository) UpdateDatabaseSync(ctx context.Context, s repo.DatabaseSync) (repo.DatabaseSync, error) {
	return sqlutil.UpdateDatabaseSync(ctx, r.DB, r.Builder, r.outboundDialect(), s)
}

func (r *SQLiteRepository) DeleteDatabaseSync(ctx context.Context, dbID, syncID repo.ULID) error {
	return sqlutil.DeleteDatabaseSync(ctx, r.DB, r.Builder, dbID, syncID)
}

func (r *SQLiteRepository) GetSyncQueueStats(ctx context.Context, syncID repo.ULID) (repo.SyncQueueStats, error) {
	return sqlutil.GetSyncQueueStats(ctx, r.DB, r.Builder, syncID)
}

func (r *SQLiteRepository) EnqueueSyncEntry(ctx context.Context, syncID repo.ULID, localEntryID int64) error {
	return sqlutil.EnqueueSyncEntry(ctx, r.DB, r.Builder, syncID, localEntryID)
}

func (r *SQLiteRepository) ClaimNextSyncEntry(ctx context.Context, syncID repo.ULID) (repo.SyncOutEntry, bool, error) {
	return sqlutil.ClaimNextSyncEntry(ctx, r.DB, r.Builder, r.outboundDialect(), syncID)
}

func (r *SQLiteRepository) MarkSyncEntrySynced(ctx context.Context, syncID repo.ULID, localEntryID, remoteEntryID int64, remoteCreatedAt time.Time) error {
	return sqlutil.MarkSyncEntrySynced(ctx, r.DB, r.Builder, syncID, localEntryID, remoteEntryID, remoteCreatedAt)
}

func (r *SQLiteRepository) MarkSyncEntryFailed(ctx context.Context, syncID repo.ULID, localEntryID int64, attempts int, nextRetryAt time.Time, lastError string) error {
	return sqlutil.MarkSyncEntryFailed(ctx, r.DB, r.Builder, syncID, localEntryID, attempts, nextRetryAt, lastError)
}

func (r *SQLiteRepository) DeleteSyncOutEntry(ctx context.Context, syncID repo.ULID, localEntryID int64) (bool, error) {
	return sqlutil.DeleteSyncOutEntry(ctx, r.DB, r.Builder, syncID, localEntryID)
}

func (r *SQLiteRepository) ListSyncOutEntries(ctx context.Context, syncID repo.ULID, opts repo.SyncOutQueryOptions) ([]repo.SyncOutEntry, error) {
	return sqlutil.ListSyncOutEntries(ctx, r.DB, r.Builder, syncID, opts)
}

func (r *SQLiteRepository) GetMaxEntryID(ctx context.Context, dbID repo.ULID) (int64, error) {
	return sqlutil.GetMaxEntryID(ctx, r.DB, r.Builder, r.outboundDialect(), dbID)
}

func (r *SQLiteRepository) ResetSyncCursor(ctx context.Context, dbID, syncID repo.ULID, cursorID int64, retryFailed bool) (int, error) {
	return sqlutil.ResetSyncCursor(ctx, r.DB, r.Builder, dbID, syncID, cursorID, retryFailed)
}

func (r *SQLiteRepository) AdvanceSyncCursor(ctx context.Context, syncRule repo.DatabaseSync, customFields []repo.CustomFieldDef, windowSize int64, batchLimit int) (repo.SyncScanResult, error) {
	return sqlutil.AdvanceSyncCursor(ctx, r.DB, r.Builder, r.outboundDialect(), syncRule, customFields, windowSize, batchLimit)
}

func (r *SQLiteRepository) ClaimIdempotencyKey(ctx context.Context, dbID repo.ULID, key string) (repo.IdempotencyClaimResult, error) {
	return sqlutil.ClaimIdempotencyKey(ctx, r.DB, r.Builder, dbID, key)
}

func (r *SQLiteRepository) BindIdempotencyKey(ctx context.Context, dbID repo.ULID, key string, entryID int64) error {
	return sqlutil.BindIdempotencyKey(ctx, r.DB, r.Builder, dbID, key, entryID)
}

func (r *SQLiteRepository) ReleaseIdempotencyKey(ctx context.Context, dbID repo.ULID, key string, expectedEntryID int64) error {
	return sqlutil.ReleaseIdempotencyKey(ctx, r.DB, r.Builder, dbID, key, expectedEntryID)
}

func (r *SQLiteRepository) ReconcileOutboundTables(ctx context.Context, dryRun bool) (repo.OutboundRecoveryReport, error) {
	return sqlutil.ReconcileOutboundTables(ctx, r.DB, r.Builder, dryRun)
}
