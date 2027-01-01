package sqlutil

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
	"mediahub_oss/internal/shared/ulid"
)

// ShareLinkDialect encapsulates dialect-specific clock and unique-constraint handling.
// When NowMsSQL is empty, SQLite's parameterized app clock (time.Now().UnixMilli()) is used.
type ShareLinkDialect struct {
	IsUniqueErr func(error) bool
	NowMsSQL    string
}

func (d ShareLinkDialect) expiryCond(op string) squirrel.Sqlizer {
	if d.NowMsSQL != "" {
		return squirrel.Expr("expires_at " + op + " " + d.NowMsSQL)
	}
	return squirrel.Expr("expires_at "+op+" ?", time.Now().UnixMilli())
}

func (d ShareLinkDialect) nowMsVal() any {
	if d.NowMsSQL != "" {
		return squirrel.Expr(d.NowMsSQL)
	}
	return time.Now().UnixMilli()
}

var shareLinkSelectColumns = []string{
	"id", "database_id", "name", "token", "created_at", "expires_at", "last_used_at",
}

func scanDatabaseShareLink(scanner RowScanner) (repo.DatabaseShareLink, error) {
	var link repo.DatabaseShareLink
	var createdAtMs, expiresAtMs int64
	var lastUsedAtNull sql.NullInt64

	if err := scanner.Scan(
		&link.ID, &link.DatabaseID, &link.Name, &link.Token,
		&createdAtMs, &expiresAtMs, &lastUsedAtNull,
	); err != nil {
		return repo.DatabaseShareLink{}, err
	}

	link.CreatedAt = time.UnixMilli(createdAtMs)
	link.ExpiresAt = time.UnixMilli(expiresAtMs)
	if lastUsedAtNull.Valid {
		link.LastUsedAt = time.UnixMilli(lastUsedAtNull.Int64)
	}
	return link, nil
}

func purgeExpiredForDatabase(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect ShareLinkDialect, dbID repo.ULID) {
	q, args, err := builder.Delete("database_share_links").
		Where(squirrel.And{squirrel.Eq{"database_id": dbID}, dialect.expiryCond("<=")}).
		ToSql()
	if err != nil {
		return
	}
	_, _ = db.ExecContext(ctx, q, args...)
}

func CreateDatabaseShareLink(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect ShareLinkDialect, link repo.DatabaseShareLink) (repo.DatabaseShareLink, error) {
	if link.DatabaseID.IsZero() {
		return repo.DatabaseShareLink{}, fmt.Errorf("%w: database_id is required", customerrors.ErrValidation)
	}
	if link.ID.IsZero() {
		link.ID = ulid.New()
	}

	// Best-effort purge so an expired link never causes a spurious name conflict.
	purgeExpiredForDatabase(ctx, db, builder, dialect, link.DatabaseID)

	var createdAtVal any
	if !link.CreatedAt.IsZero() {
		createdAtVal = link.CreatedAt.UnixMilli()
	} else {
		createdAtVal = dialect.nowMsVal()
	}

	var lastUsedAtVal any
	if !link.LastUsedAt.IsZero() {
		lastUsedAtVal = link.LastUsedAt.UnixMilli()
	}

	query, args, err := builder.Insert("database_share_links").
		Columns(shareLinkSelectColumns...).
		Values(link.ID, link.DatabaseID, link.Name, link.Token, createdAtVal, link.ExpiresAt.UnixMilli(), lastUsedAtVal).
		Suffix("RETURNING created_at").
		ToSql()
	if err != nil {
		return repo.DatabaseShareLink{}, fmt.Errorf("failed to build create share link query: %w", err)
	}

	var createdMs int64
	if err := db.QueryRowContext(ctx, query, args...).Scan(&createdMs); err != nil {
		if dialect.IsUniqueErr != nil && dialect.IsUniqueErr(err) {
			return repo.DatabaseShareLink{}, customerrors.ErrConflict
		}
		if errors.Is(checkDatabaseExists(ctx, db, builder, link.DatabaseID), customerrors.ErrNotFound) {
			return repo.DatabaseShareLink{}, customerrors.ErrNotFound
		}
		return repo.DatabaseShareLink{}, fmt.Errorf("failed to insert share link: %w", err)
	}
	link.CreatedAt = time.UnixMilli(createdMs)
	return link, nil
}

func GetDatabaseShareLink(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect ShareLinkDialect, dbID, shareID repo.ULID) (repo.DatabaseShareLink, error) {
	query, args, err := builder.Select(shareLinkSelectColumns...).
		From("database_share_links").
		Where(squirrel.And{squirrel.Eq{"database_id": dbID, "id": shareID}, dialect.expiryCond(">")}).
		ToSql()
	if err != nil {
		return repo.DatabaseShareLink{}, fmt.Errorf("failed to build get share link query: %w", err)
	}
	link, err := scanDatabaseShareLink(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseShareLink{}, customerrors.ErrNotFound
		}
		return repo.DatabaseShareLink{}, fmt.Errorf("failed to query share link: %w", err)
	}
	return link, nil
}

func GetDatabaseShareLinkByToken(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect ShareLinkDialect, token string) (repo.DatabaseShareLink, error) {
	query, args, err := builder.Select(shareLinkSelectColumns...).
		From("database_share_links").
		Where(squirrel.And{squirrel.Eq{"token": token}, dialect.expiryCond(">")}).
		ToSql()
	if err != nil {
		return repo.DatabaseShareLink{}, fmt.Errorf("failed to build get share link by token query: %w", err)
	}
	link, err := scanDatabaseShareLink(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseShareLink{}, customerrors.ErrNotFound
		}
		return repo.DatabaseShareLink{}, fmt.Errorf("failed to query share link by token: %w", err)
	}
	return link, nil
}

func ListDatabaseShareLinks(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect ShareLinkDialect, dbID repo.ULID) ([]repo.DatabaseShareLink, error) {
	query, args, err := builder.Select(shareLinkSelectColumns...).
		From("database_share_links").
		Where(squirrel.And{squirrel.Eq{"database_id": dbID}, dialect.expiryCond(">")}).
		OrderBy("created_at ASC", "id ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("failed to build list share links query: %w", err)
	}

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list share links: %w", err)
	}
	defer rows.Close()

	return scanRows(rows, "share link", scanDatabaseShareLink)
}

func UpdateDatabaseShareLink(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect ShareLinkDialect, link repo.DatabaseShareLink) (repo.DatabaseShareLink, error) {
	// Best-effort purge so an expired link never causes a spurious name conflict.
	purgeExpiredForDatabase(ctx, db, builder, dialect, link.DatabaseID)

	query, args, err := builder.Update("database_share_links").
		Set("name", link.Name).
		Set("expires_at", link.ExpiresAt.UnixMilli()).
		Where(squirrel.And{squirrel.Eq{"database_id": link.DatabaseID, "id": link.ID}, dialect.expiryCond(">")}).
		Suffix("RETURNING id, database_id, name, token, created_at, expires_at, last_used_at").
		ToSql()
	if err != nil {
		return repo.DatabaseShareLink{}, fmt.Errorf("failed to build update share link query: %w", err)
	}

	updated, err := scanDatabaseShareLink(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseShareLink{}, customerrors.ErrNotFound
		}
		if dialect.IsUniqueErr != nil && dialect.IsUniqueErr(err) {
			return repo.DatabaseShareLink{}, customerrors.ErrConflict
		}
		return repo.DatabaseShareLink{}, fmt.Errorf("failed to update share link: %w", err)
	}
	return updated, nil
}

func DeleteDatabaseShareLink(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, shareID repo.ULID) error {
	return deleteByDatabaseAndID(ctx, db, builder, "database_share_links", "share link", dbID, shareID)
}

func DeleteExpiredDatabaseShareLinks(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect ShareLinkDialect) (int64, error) {
	query, args, err := builder.Delete("database_share_links").
		Where(dialect.expiryCond("<=")).
		ToSql()
	if err != nil {
		return 0, fmt.Errorf("failed to build delete expired share links query: %w", err)
	}

	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("failed to delete expired share links: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to retrieve rows affected: %w", err)
	}
	return affected, nil
}

// UpdateDatabaseShareLinkLastUsed monotonically advances last_used_at for an active
// share link, ignoring expired/deleted rows and out-of-order older timestamps.
func UpdateDatabaseShareLinkLastUsed(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect ShareLinkDialect, id repo.ULID, lastUsed time.Duration) error {
	offsetMs := lastUsed.Milliseconds()
	var (
		query string
		args  []any
		err   error
	)
	if dialect.NowMsSQL != "" {
		query, args, err = builder.Update("database_share_links").
			Set("last_used_at", squirrel.Expr("GREATEST(COALESCE(last_used_at, 0), "+dialect.NowMsSQL+" - ?)", offsetMs)).
			Where(squirrel.And{squirrel.Eq{"id": id}, dialect.expiryCond(">")}).
			ToSql()
	} else {
		now := time.Now()
		newTs := now.Add(-lastUsed).UnixMilli()
		query, args, err = builder.Update("database_share_links").
			Set("last_used_at", newTs).
			Where(squirrel.And{
				squirrel.Eq{"id": id},
				squirrel.Expr("expires_at > ?", now.UnixMilli()),
				squirrel.Expr("(last_used_at IS NULL OR last_used_at < ?)", newTs),
			}).
			ToSql()
	}
	if err != nil {
		return fmt.Errorf("failed to build update share link last_used query: %w", err)
	}

	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to update share link last_used_at: %w", err)
	}
	return nil
}
