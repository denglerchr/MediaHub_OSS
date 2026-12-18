package sqlutil

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func entriesTableName(dbID repo.ULID) string {
	return fmt.Sprintf(`"entries_%s"`, dbID.String())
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

func marshalJSONMap[V any](m map[string]V) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	data, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func unmarshalJSONMap[V any](raw string) (map[string]V, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]V{}, nil
	}
	var out map[string]V
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]V{}
	}
	return out, nil
}

func marshalFilterGroup(f *repo.FilterGroup) (sql.NullString, error) {
	if f == nil {
		return sql.NullString{}, nil
	}
	data, err := json.Marshal(f)
	if err != nil {
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(data), Valid: true}, nil
}

func unmarshalFilterGroup(raw sql.NullString) (*repo.FilterGroup, error) {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return nil, nil
	}
	var fg repo.FilterGroup
	if err := json.Unmarshal([]byte(raw.String), &fg); err != nil {
		return nil, err
	}
	return &fg, nil
}

func scanRows[T any](rows *sql.Rows, label string, scanFn func(RowScanner) (T, error)) ([]T, error) {
	out := []T{}
	for rows.Next() {
		item, err := scanFn(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan %s row: %w", label, err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s row iteration error: %w", label, err)
	}
	return out, nil
}

func deleteByDatabaseAndID(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, table, label string, dbID, ruleID repo.ULID) error {
	query, args, err := builder.Delete(table).
		Where(squirrel.Eq{"database_id": dbID, "id": ruleID}).
		ToSql()
	if err != nil {
		return fmt.Errorf("failed to build delete %s query: %w", label, err)
	}
	res, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("failed to delete %s: %w", label, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return customerrors.ErrNotFound
	}
	return nil
}

func chunkInt64(ids []int64, size int) [][]int64 {
	var chunks [][]int64
	for start := 0; start < len(ids); start += size {
		chunks = append(chunks, ids[start:min(start+size, len(ids))])
	}
	return chunks
}
