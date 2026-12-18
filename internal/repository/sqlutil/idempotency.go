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
)

func ClaimIdempotencyKey(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID, key string) (repo.IdempotencyClaimResult, error) {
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
