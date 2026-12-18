package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
)

func (r *PostgresRepository) outboundDialect() sqlutil.OutboundDialect {
	if r.outboundDial.SearchDialect.CustomFieldsPrefix != "" {
		return r.outboundDial
	}
	return r.buildOutboundDialect()
}

func (r *PostgresRepository) buildOutboundDialect() sqlutil.OutboundDialect {
	return sqlutil.OutboundDialect{
		IsUniqueErr:      isPQUniqueViolation,
		IsUndefinedTable: isPQUndefinedTable,
		SearchDialect: sqlutil.SearchDialect{
			CustomFieldsPrefix: customFieldsPrefix,
			MediaFieldAllowed:  r.isAllowedMediaField,
			CoordBoxExpr: func(cf repo.CustomFieldDef, box repo.BoundingBox) squirrel.Sqlizer {
				if box.MinLng <= box.MaxLng {
					return squirrel.Expr(
						fmt.Sprintf(`"%s%d" <@ box(point(?, ?), point(?, ?))`, customFieldsPrefix, cf.ID),
						box.MinLng, box.MinLat, box.MaxLng, box.MaxLat,
					)
				}
				return squirrel.Expr(
					fmt.Sprintf(`("%s%d" <@ box(point(?, ?), point(?, ?)) OR "%s%d" <@ box(point(?, ?), point(?, ?)))`, customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID),
					box.MinLng, box.MinLat, 180.0, box.MaxLat, -180.0, box.MinLat, box.MaxLng, box.MaxLat,
				)
			},
		},
		SupportSkipLocked: true,
	}
}

func (r *PostgresRepository) CreateDatabaseWebhook(ctx context.Context, wh repo.DatabaseWebhook) (repo.DatabaseWebhook, error) {
	return sqlutil.CreateDatabaseWebhook(ctx, r.DB, r.Builder, r.outboundDialect(), wh)
}

func (r *PostgresRepository) GetDatabaseWebhook(ctx context.Context, dbID, webhookID repo.ULID) (repo.DatabaseWebhook, error) {
	return sqlutil.GetDatabaseWebhook(ctx, r.DB, r.Builder, dbID, webhookID)
}

func (r *PostgresRepository) ListDatabaseWebhooks(ctx context.Context, dbID repo.ULID) ([]repo.DatabaseWebhook, error) {
	return sqlutil.ListDatabaseWebhooks(ctx, r.DB, r.Builder, dbID)
}

func (r *PostgresRepository) UpdateDatabaseWebhook(ctx context.Context, wh repo.DatabaseWebhook) (repo.DatabaseWebhook, error) {
	return sqlutil.UpdateDatabaseWebhook(ctx, r.DB, r.Builder, r.outboundDialect(), wh)
}

func (r *PostgresRepository) DeleteDatabaseWebhook(ctx context.Context, dbID, webhookID repo.ULID) error {
	return sqlutil.DeleteDatabaseWebhook(ctx, r.DB, r.Builder, dbID, webhookID)
}

func (r *PostgresRepository) CreateDatabaseSync(ctx context.Context, s repo.DatabaseSync) (repo.DatabaseSync, error) {
	return sqlutil.CreateDatabaseSync(ctx, r.DB, r.Builder, r.outboundDialect(), s)
}

func (r *PostgresRepository) GetDatabaseSync(ctx context.Context, dbID, syncID repo.ULID) (repo.DatabaseSync, error) {
	return sqlutil.GetDatabaseSync(ctx, r.DB, r.Builder, dbID, syncID)
}

func (r *PostgresRepository) ListDatabaseSyncs(ctx context.Context, dbID repo.ULID) ([]repo.DatabaseSync, error) {
	return sqlutil.ListDatabaseSyncs(ctx, r.DB, r.Builder, dbID)
}

func (r *PostgresRepository) ListAllEnabledSyncs(ctx context.Context) ([]repo.DatabaseSync, error) {
	return sqlutil.ListAllEnabledSyncs(ctx, r.DB, r.Builder)
}

func (r *PostgresRepository) UpdateDatabaseSync(ctx context.Context, s repo.DatabaseSync) (repo.DatabaseSync, error) {
	return sqlutil.UpdateDatabaseSync(ctx, r.DB, r.Builder, r.outboundDialect(), s)
}

func (r *PostgresRepository) DeleteDatabaseSync(ctx context.Context, dbID, syncID repo.ULID) error {
	return sqlutil.DeleteDatabaseSync(ctx, r.DB, r.Builder, dbID, syncID)
}

func (r *PostgresRepository) GetSyncQueueStats(ctx context.Context, syncID repo.ULID) (repo.SyncQueueStats, error) {
	return sqlutil.GetSyncQueueStats(ctx, r.DB, r.Builder, syncID)
}

func (r *PostgresRepository) EnqueueSyncEntry(ctx context.Context, syncID repo.ULID, localEntryID int64) error {
	return sqlutil.EnqueueSyncEntry(ctx, r.DB, r.Builder, syncID, localEntryID)
}

func (r *PostgresRepository) ClaimNextSyncEntry(ctx context.Context, syncID repo.ULID) (repo.SyncOutEntry, bool, error) {
	return sqlutil.ClaimNextSyncEntry(ctx, r.DB, r.Builder, r.outboundDialect(), syncID)
}

func (r *PostgresRepository) MarkSyncEntrySynced(ctx context.Context, syncID repo.ULID, localEntryID, remoteEntryID int64, remoteCreatedAt time.Time) error {
	return sqlutil.MarkSyncEntrySynced(ctx, r.DB, r.Builder, syncID, localEntryID, remoteEntryID, remoteCreatedAt)
}

func (r *PostgresRepository) MarkSyncEntryFailed(ctx context.Context, syncID repo.ULID, localEntryID int64, attempts int, nextRetryAt time.Time, lastError string) error {
	return sqlutil.MarkSyncEntryFailed(ctx, r.DB, r.Builder, syncID, localEntryID, attempts, nextRetryAt, lastError)
}

func (r *PostgresRepository) DeleteSyncOutEntry(ctx context.Context, syncID repo.ULID, localEntryID int64) (bool, error) {
	return sqlutil.DeleteSyncOutEntry(ctx, r.DB, r.Builder, syncID, localEntryID)
}

func (r *PostgresRepository) ListSyncOutEntries(ctx context.Context, syncID repo.ULID, opts repo.SyncOutQueryOptions) ([]repo.SyncOutEntry, error) {
	return sqlutil.ListSyncOutEntries(ctx, r.DB, r.Builder, syncID, opts)
}

func (r *PostgresRepository) GetMaxEntryID(ctx context.Context, dbID repo.ULID) (int64, error) {
	return sqlutil.GetMaxEntryID(ctx, r.DB, r.Builder, r.outboundDialect(), dbID)
}

func (r *PostgresRepository) ResetSyncCursor(ctx context.Context, dbID, syncID repo.ULID, cursorID int64, retryFailed bool) (int, error) {
	return sqlutil.ResetSyncCursor(ctx, r.DB, r.Builder, dbID, syncID, cursorID, retryFailed)
}

func (r *PostgresRepository) AdvanceSyncCursor(ctx context.Context, syncRule repo.DatabaseSync, customFields []repo.CustomFieldDef, windowSize int64, batchLimit int) (repo.SyncScanResult, error) {
	return sqlutil.AdvanceSyncCursor(ctx, r.DB, r.Builder, r.outboundDialect(), syncRule, customFields, windowSize, batchLimit)
}

func (r *PostgresRepository) ClaimIdempotencyKey(ctx context.Context, dbID repo.ULID, key string) (repo.IdempotencyClaimResult, error) {
	return sqlutil.ClaimIdempotencyKey(ctx, r.DB, r.Builder, dbID, key)
}

func (r *PostgresRepository) BindIdempotencyKey(ctx context.Context, dbID repo.ULID, key string, entryID int64) error {
	return sqlutil.BindIdempotencyKey(ctx, r.DB, r.Builder, dbID, key, entryID)
}

func (r *PostgresRepository) ReleaseIdempotencyKey(ctx context.Context, dbID repo.ULID, key string, expectedEntryID int64) error {
	return sqlutil.ReleaseIdempotencyKey(ctx, r.DB, r.Builder, dbID, key, expectedEntryID)
}

func (r *PostgresRepository) ReconcileOutboundTables(ctx context.Context, dryRun bool) (repo.OutboundRecoveryReport, error) {
	return sqlutil.ReconcileOutboundTables(ctx, r.DB, r.Builder, dryRun)
}
