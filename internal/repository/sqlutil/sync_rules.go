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

var syncSelectColumns = []string{
	"id", "database_id", "name", "remote_url", "remote_database_id",
	"api_key", "api_key_hint", "filter", "static_fields", "enabled", "sync_cursor_id",
	"last_error", "last_error_at", "last_synced_at", "created_at", "updated_at",
}

func scanDatabaseSync(scanner RowScanner) (repo.DatabaseSync, error) {
	var s repo.DatabaseSync
	var filterNull sql.NullString
	var staticJSON string
	var lastErrorAtNull, lastSyncedAtNull sql.NullInt64
	var createdAtMs, updatedAtMs int64

	if err := scanner.Scan(
		&s.ID, &s.DatabaseID, &s.Name, &s.RemoteURL, &s.RemoteDatabaseID,
		&s.APIKey, &s.APIKeyHint, &filterNull, &staticJSON, &s.Enabled, &s.SyncCursorID,
		&s.LastError, &lastErrorAtNull, &lastSyncedAtNull, &createdAtMs, &updatedAtMs,
	); err != nil {
		return repo.DatabaseSync{}, err
	}

	filter, err := unmarshalFilterGroup(filterNull)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to parse sync filter: %w", err)
	}
	s.Filter = filter

	staticFields, err := unmarshalJSONMap[any](staticJSON)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to parse sync static_fields: %w", err)
	}
	s.StaticFields = staticFields

	if lastErrorAtNull.Valid {
		s.LastErrorAt = time.UnixMilli(lastErrorAtNull.Int64)
	}
	if lastSyncedAtNull.Valid {
		s.LastSyncedAt = time.UnixMilli(lastSyncedAtNull.Int64)
	}
	s.CreatedAt = time.UnixMilli(createdAtMs)
	s.UpdatedAt = time.UnixMilli(updatedAtMs)
	return s, nil
}

func CreateDatabaseSync(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, s repo.DatabaseSync) (repo.DatabaseSync, error) {
	if s.ID.IsZero() || s.DatabaseID.IsZero() || s.RemoteDatabaseID.IsZero() {
		return repo.DatabaseSync{}, fmt.Errorf("%w: sync id, database_id, and remote_database_id are required", customerrors.ErrValidation)
	}
	if s.SyncCursorID < 0 {
		return repo.DatabaseSync{}, fmt.Errorf("%w: sync_cursor_id cannot be negative", customerrors.ErrValidation)
	}

	filterNull, err := marshalFilterGroup(s.Filter)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to encode filter: %w", err)
	}
	staticJSON, err := marshalJSONMap(s.StaticFields)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to encode static_fields: %w", err)
	}

	if s.APIKey != "" {
		s.APIKeyHint = repo.FormatAPIKeyHint(s.APIKey)
	}
	nowMs := time.Now().UnixMilli()
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.UnixMilli(nowMs)
	}
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = s.CreatedAt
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
		if errors.Is(checkDatabaseExists(ctx, db, builder, s.DatabaseID), customerrors.ErrNotFound) {
			return repo.DatabaseSync{}, customerrors.ErrNotFound
		}
		return repo.DatabaseSync{}, fmt.Errorf("failed to insert sync rule: %w", err)
	}
	if s.StaticFields == nil {
		s.StaticFields = map[string]any{}
	}
	return s, nil
}

func GetDatabaseSync(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, syncID repo.ULID) (repo.DatabaseSync, error) {
	query, args, err := builder.Select(syncSelectColumns...).
		From("database_syncs").
		Where(squirrel.Eq{"database_id": dbID, "id": syncID}).
		ToSql()
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to build get sync query: %w", err)
	}
	s, err := scanDatabaseSync(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseSync{}, customerrors.ErrNotFound
		}
		return repo.DatabaseSync{}, fmt.Errorf("failed to query sync rule: %w", err)
	}
	return s, nil
}

func listDatabaseSyncsWhere(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, pred any) ([]repo.DatabaseSync, error) {
	query, args, err := builder.Select(syncSelectColumns...).
		From("database_syncs").
		Where(pred).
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
	return scanRows(rows, "database_sync", scanDatabaseSync)
}

func ListDatabaseSyncs(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID) ([]repo.DatabaseSync, error) {
	list, err := listDatabaseSyncsWhere(ctx, db, builder, squirrel.Eq{"database_id": dbID})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		if err := checkDatabaseExists(ctx, db, builder, dbID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func ListAllEnabledSyncs(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType) ([]repo.DatabaseSync, error) {
	return listDatabaseSyncsWhere(ctx, db, builder, squirrel.Eq{"enabled": true})
}

func UpdateDatabaseSync(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, s repo.DatabaseSync) (repo.DatabaseSync, error) {
	filterNull, err := marshalFilterGroup(s.Filter)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to encode filter: %w", err)
	}
	staticJSON, err := marshalJSONMap(s.StaticFields)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to encode static_fields: %w", err)
	}
	if s.APIKey != "" {
		s.APIKeyHint = repo.FormatAPIKeyHint(s.APIKey)
	}
	updatedMs := time.Now().UnixMilli()

	query, args, err := builder.Update("database_syncs").
		Set("name", s.Name).
		Set("api_key", s.APIKey).
		Set("api_key_hint", s.APIKeyHint).
		Set("filter", filterNull).
		Set("static_fields", staticJSON).
		Set("enabled", s.Enabled).
		Set("updated_at", updatedMs).
		Where(squirrel.Eq{"database_id": s.DatabaseID, "id": s.ID}).
		Suffix("RETURNING " + strings.Join(syncSelectColumns, ", ")).
		ToSql()
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to build update sync query: %w", err)
	}

	updated, err := scanDatabaseSync(db.QueryRowContext(ctx, query, args...))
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
	return deleteByDatabaseAndID(ctx, db, builder, "database_syncs", "sync rule", dbID, syncID)
}
