package sqlite

import (
	"context"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
)

func (r *SQLiteRepository) shareLinkDialect() sqlutil.ShareLinkDialect {
	return sqlutil.ShareLinkDialect{
		IsUniqueErr: isSQLiteUniqueViolation,
	}
}

func (r *SQLiteRepository) CreateDatabaseShareLink(ctx context.Context, link repo.DatabaseShareLink) (repo.DatabaseShareLink, error) {
	return sqlutil.CreateDatabaseShareLink(ctx, r.DB, r.Builder, r.shareLinkDialect(), link)
}

func (r *SQLiteRepository) GetDatabaseShareLink(ctx context.Context, dbID, shareID repo.ULID) (repo.DatabaseShareLink, error) {
	return sqlutil.GetDatabaseShareLink(ctx, r.DB, r.Builder, r.shareLinkDialect(), dbID, shareID)
}

func (r *SQLiteRepository) GetDatabaseShareLinkByToken(ctx context.Context, token string) (repo.DatabaseShareLink, error) {
	return sqlutil.GetDatabaseShareLinkByToken(ctx, r.DB, r.Builder, r.shareLinkDialect(), token)
}

func (r *SQLiteRepository) ListDatabaseShareLinks(ctx context.Context, dbID repo.ULID) ([]repo.DatabaseShareLink, error) {
	return sqlutil.ListDatabaseShareLinks(ctx, r.DB, r.Builder, r.shareLinkDialect(), dbID)
}

func (r *SQLiteRepository) UpdateDatabaseShareLink(ctx context.Context, link repo.DatabaseShareLink) (repo.DatabaseShareLink, error) {
	return sqlutil.UpdateDatabaseShareLink(ctx, r.DB, r.Builder, r.shareLinkDialect(), link)
}

func (r *SQLiteRepository) DeleteDatabaseShareLink(ctx context.Context, dbID, shareID repo.ULID) error {
	return sqlutil.DeleteDatabaseShareLink(ctx, r.DB, r.Builder, dbID, shareID)
}

func (r *SQLiteRepository) DeleteExpiredDatabaseShareLinks(ctx context.Context) (int64, error) {
	return sqlutil.DeleteExpiredDatabaseShareLinks(ctx, r.DB, r.Builder, r.shareLinkDialect())
}

func (r *SQLiteRepository) UpdateDatabaseShareLinkLastUsed(ctx context.Context, id repo.ULID, lastUsed time.Duration) error {
	return sqlutil.UpdateDatabaseShareLinkLastUsed(ctx, r.DB, r.Builder, r.shareLinkDialect(), id, lastUsed)
}
