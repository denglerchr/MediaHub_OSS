package postgres

import (
	"context"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
)

func (r *PostgresRepository) shareLinkDialect() sqlutil.ShareLinkDialect {
	return sqlutil.ShareLinkDialect{
		IsUniqueErr: isPQUniqueViolation,
		NowMsSQL:    "(EXTRACT(EPOCH FROM clock_timestamp()) * 1000)::BIGINT",
	}
}

func (r *PostgresRepository) CreateDatabaseShareLink(ctx context.Context, link repo.DatabaseShareLink) (repo.DatabaseShareLink, error) {
	return sqlutil.CreateDatabaseShareLink(ctx, r.DB, r.Builder, r.shareLinkDialect(), link)
}

func (r *PostgresRepository) GetDatabaseShareLink(ctx context.Context, dbID, shareID repo.ULID) (repo.DatabaseShareLink, error) {
	return sqlutil.GetDatabaseShareLink(ctx, r.DB, r.Builder, r.shareLinkDialect(), dbID, shareID)
}

func (r *PostgresRepository) GetDatabaseShareLinkByToken(ctx context.Context, token string) (repo.DatabaseShareLink, error) {
	return sqlutil.GetDatabaseShareLinkByToken(ctx, r.DB, r.Builder, r.shareLinkDialect(), token)
}

func (r *PostgresRepository) ListDatabaseShareLinks(ctx context.Context, dbID repo.ULID) ([]repo.DatabaseShareLink, error) {
	return sqlutil.ListDatabaseShareLinks(ctx, r.DB, r.Builder, r.shareLinkDialect(), dbID)
}

func (r *PostgresRepository) UpdateDatabaseShareLink(ctx context.Context, link repo.DatabaseShareLink) (repo.DatabaseShareLink, error) {
	return sqlutil.UpdateDatabaseShareLink(ctx, r.DB, r.Builder, r.shareLinkDialect(), link)
}

func (r *PostgresRepository) DeleteDatabaseShareLink(ctx context.Context, dbID, shareID repo.ULID) error {
	return sqlutil.DeleteDatabaseShareLink(ctx, r.DB, r.Builder, dbID, shareID)
}

func (r *PostgresRepository) DeleteExpiredDatabaseShareLinks(ctx context.Context) (int64, error) {
	return sqlutil.DeleteExpiredDatabaseShareLinks(ctx, r.DB, r.Builder, r.shareLinkDialect())
}

func (r *PostgresRepository) UpdateDatabaseShareLinkLastUsed(ctx context.Context, id repo.ULID, lastUsed time.Duration) error {
	return sqlutil.UpdateDatabaseShareLinkLastUsed(ctx, r.DB, r.Builder, r.shareLinkDialect(), id, lastUsed)
}
