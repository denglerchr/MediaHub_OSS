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

var webhookSelectColumns = []string{
	"id", "database_id", "name", "url", "events", "headers", "filter", "enabled", "created_at", "updated_at",
}

func scanDatabaseWebhook(scanner RowScanner) (repo.DatabaseWebhook, error) {
	var wh repo.DatabaseWebhook
	var eventsInt uint32
	var headersJSON string
	var filterNull sql.NullString
	var createdAtMs, updatedAtMs int64

	if err := scanner.Scan(
		&wh.ID, &wh.DatabaseID, &wh.Name, &wh.URL,
		&eventsInt, &headersJSON, &filterNull, &wh.Enabled,
		&createdAtMs, &updatedAtMs,
	); err != nil {
		return repo.DatabaseWebhook{}, err
	}

	wh.Events = repo.WebhookEventMask(eventsInt)
	headers, err := unmarshalJSONMap[string](headersJSON)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to parse webhook headers: %w", err)
	}
	wh.Headers = headers
	filter, err := unmarshalFilterGroup(filterNull)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to parse webhook filter: %w", err)
	}
	wh.Filter = filter
	wh.CreatedAt = time.UnixMilli(createdAtMs)
	wh.UpdatedAt = time.UnixMilli(updatedAtMs)
	return wh, nil
}

func CreateDatabaseWebhook(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, wh repo.DatabaseWebhook) (repo.DatabaseWebhook, error) {
	if wh.ID.IsZero() || wh.DatabaseID.IsZero() {
		return repo.DatabaseWebhook{}, fmt.Errorf("%w: webhook id and database_id are required", customerrors.ErrValidation)
	}

	headersJSON, err := marshalJSONMap(wh.Headers)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to encode headers: %w", err)
	}
	filterNull, err := marshalFilterGroup(wh.Filter)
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
		if errors.Is(checkDatabaseExists(ctx, db, builder, wh.DatabaseID), customerrors.ErrNotFound) {
			return repo.DatabaseWebhook{}, customerrors.ErrNotFound
		}
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to insert webhook: %w", err)
	}
	if wh.Headers == nil {
		wh.Headers = map[string]string{}
	}
	return wh, nil
}

func GetDatabaseWebhook(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, webhookID repo.ULID) (repo.DatabaseWebhook, error) {
	query, args, err := builder.Select(webhookSelectColumns...).
		From("database_webhooks").
		Where(squirrel.Eq{"database_id": dbID, "id": webhookID}).
		ToSql()
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to build get webhook query: %w", err)
	}
	wh, err := scanDatabaseWebhook(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseWebhook{}, customerrors.ErrNotFound
		}
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to query webhook: %w", err)
	}
	return wh, nil
}

func ListDatabaseWebhooks(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID repo.ULID) ([]repo.DatabaseWebhook, error) {
	query, args, err := builder.Select(webhookSelectColumns...).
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

	webhooks, err := scanRows(rows, "webhook", scanDatabaseWebhook)
	if err != nil {
		return nil, err
	}
	if len(webhooks) == 0 {
		if err := checkDatabaseExists(ctx, db, builder, dbID); err != nil {
			return nil, err
		}
	}
	return webhooks, nil
}

func UpdateDatabaseWebhook(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dialect OutboundDialect, wh repo.DatabaseWebhook) (repo.DatabaseWebhook, error) {
	headersJSON, err := marshalJSONMap(wh.Headers)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to encode headers: %w", err)
	}
	filterNull, err := marshalFilterGroup(wh.Filter)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to encode filter: %w", err)
	}
	updatedMs := time.Now().UnixMilli()

	query, args, err := builder.Update("database_webhooks").
		Set("name", wh.Name).
		Set("url", wh.URL).
		Set("events", uint32(wh.Events)).
		Set("headers", headersJSON).
		Set("filter", filterNull).
		Set("enabled", wh.Enabled).
		Set("updated_at", updatedMs).
		Where(squirrel.Eq{"database_id": wh.DatabaseID, "id": wh.ID}).
		Suffix("RETURNING " + strings.Join(webhookSelectColumns, ", ")).
		ToSql()
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to build update webhook query: %w", err)
	}

	updated, err := scanDatabaseWebhook(db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.DatabaseWebhook{}, customerrors.ErrNotFound
		}
		if dialect.IsUniqueErr != nil && dialect.IsUniqueErr(err) {
			return repo.DatabaseWebhook{}, customerrors.ErrConflict
		}
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to update webhook: %w", err)
	}
	return updated, nil
}

func DeleteDatabaseWebhook(ctx context.Context, db *sql.DB, builder squirrel.StatementBuilderType, dbID, webhookID repo.ULID) error {
	return deleteByDatabaseAndID(ctx, db, builder, "database_webhooks", "webhook", dbID, webhookID)
}
