package sqlutil

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

// FormatAPIKeyHint masks a secret API key into a non-sensitive display hint.
func FormatAPIKeyHint(key string) string {
	trimmed := strings.TrimSpace(key)
	if len(trimmed) >= 12 && strings.HasPrefix(trimmed, "srv_") {
		return "srv_..." + trimmed[len(trimmed)-4:]
	}
	if len(trimmed) > 8 {
		return trimmed[:4] + "..." + trimmed[len(trimmed)-4:]
	}
	if len(trimmed) == 0 {
		return ""
	}
	return "***"
}

// ValidateStaticFields validates static custom-field overrides on a sync rule.
// Each key must be non-empty, <= 64 characters, and not a reserved standard/media field;
// each value must be nil, a finite scalar (string, bool, number), or a valid Coordinate.
func ValidateStaticFields(fields map[string]any) error {
	for k, v := range fields {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" || len(trimmed) > 64 {
			return fmt.Errorf("%w: static_fields key %q must be 1..64 characters", customerrors.ErrValidation, k)
		}
		if repo.IsReservedCustomFieldName(trimmed) {
			return fmt.Errorf("%w: static_fields key %q is a reserved standard or media field name", customerrors.ErrValidation, trimmed)
		}
		if v == nil {
			continue
		}
		switch val := v.(type) {
		case string, bool, int, int32, int64:
		case float64:
			if math.IsNaN(val) || math.IsInf(val, 0) {
				return fmt.Errorf("%w: static_fields[%q] must be a finite number", customerrors.ErrValidation, k)
			}
		case json.Number:
			f, err := val.Float64()
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return fmt.Errorf("%w: static_fields[%q] must be a finite number", customerrors.ErrValidation, k)
			}
		default:
			if _, err := repo.ParseCoordinate(v); err != nil {
				return fmt.Errorf("%w: static_fields[%q] must be a scalar or coordinate object", customerrors.ErrValidation, k)
			}
		}
	}
	return nil
}

// MarshalStringMap encodes a string header map to JSON.
func MarshalStringMap(m map[string]string) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	data, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// UnmarshalStringMap decodes a JSON header map into a non-nil map.
func UnmarshalStringMap(raw string) (map[string]string, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]string{}, nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}

// MarshalFilterGroup encodes an optional FilterGroup to nullable SQL text.
func MarshalFilterGroup(f *repo.FilterGroup) (sql.NullString, error) {
	if f == nil {
		return sql.NullString{}, nil
	}
	data, err := json.Marshal(f)
	if err != nil {
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(data), Valid: true}, nil
}

// UnmarshalFilterGroup decodes nullable JSON filter text.
func UnmarshalFilterGroup(raw sql.NullString) (*repo.FilterGroup, error) {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return nil, nil
	}
	var fg repo.FilterGroup
	if err := json.Unmarshal([]byte(raw.String), &fg); err != nil {
		return nil, err
	}
	return &fg, nil
}

// MarshalAnyMap encodes static_fields JSON object text.
func MarshalAnyMap(m map[string]any) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	data, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// UnmarshalAnyMap decodes static_fields JSON object text into a non-nil map.
func UnmarshalAnyMap(raw string) (map[string]any, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

var WebhookSelectColumns = []string{
	"id", "database_id", "name", "url", "events", "headers", "filter", "enabled", "created_at", "updated_at",
}

// ScanDatabaseWebhook scans one row matching WebhookSelectColumns.
func ScanDatabaseWebhook(scanner RowScanner) (repo.DatabaseWebhook, error) {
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
	headers, err := UnmarshalStringMap(headersJSON)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to parse webhook headers: %w", err)
	}
	wh.Headers = headers
	filter, err := UnmarshalFilterGroup(filterNull)
	if err != nil {
		return repo.DatabaseWebhook{}, fmt.Errorf("failed to parse webhook filter: %w", err)
	}
	wh.Filter = filter
	wh.CreatedAt = time.UnixMilli(createdAtMs)
	wh.UpdatedAt = time.UnixMilli(updatedAtMs)
	return wh, nil
}

// ScanDatabaseWebhookRows scans all rows matching WebhookSelectColumns.
func ScanDatabaseWebhookRows(rows *sql.Rows) ([]repo.DatabaseWebhook, error) {
	var out []repo.DatabaseWebhook
	for rows.Next() {
		wh, err := ScanDatabaseWebhook(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan webhook row: %w", err)
		}
		out = append(out, wh)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("webhook row iteration error: %w", err)
	}
	return out, nil
}

var SyncSelectColumns = []string{
	"id", "database_id", "name", "remote_url", "remote_database_id",
	"api_key", "api_key_hint", "filter", "static_fields", "enabled", "sync_cursor_id",
	"last_error", "last_error_at", "last_synced_at", "created_at", "updated_at",
}

// ScanDatabaseSync scans one row matching SyncSelectColumns.
func ScanDatabaseSync(scanner RowScanner) (repo.DatabaseSync, error) {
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

	filter, err := UnmarshalFilterGroup(filterNull)
	if err != nil {
		return repo.DatabaseSync{}, fmt.Errorf("failed to parse sync filter: %w", err)
	}
	s.Filter = filter

	staticFields, err := UnmarshalAnyMap(staticJSON)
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

// ScanDatabaseSyncRows scans all rows matching SyncSelectColumns.
func ScanDatabaseSyncRows(rows *sql.Rows) ([]repo.DatabaseSync, error) {
	var out []repo.DatabaseSync
	for rows.Next() {
		s, err := ScanDatabaseSync(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan database_sync row: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("database_sync row iteration error: %w", err)
	}
	return out, nil
}

var SyncOutSelectColumns = []string{
	"sync_id", "local_entry_id", "remote_entry_id", "remote_created_at",
	"status", "attempts", "next_retry_at", "last_error",
}

// ScanSyncOutEntry scans one row matching SyncOutSelectColumns.
func ScanSyncOutEntry(scanner RowScanner) (repo.SyncOutEntry, error) {
	var e repo.SyncOutEntry
	var remoteIDNull, remoteCreatedNull, nextRetryNull sql.NullInt64
	var statusStr string

	if err := scanner.Scan(
		&e.SyncID, &e.LocalEntryID, &remoteIDNull, &remoteCreatedNull,
		&statusStr, &e.Attempts, &nextRetryNull, &e.LastError,
	); err != nil {
		return repo.SyncOutEntry{}, err
	}

	if remoteIDNull.Valid {
		e.RemoteEntryID = remoteIDNull.Int64
	}
	if remoteCreatedNull.Valid {
		e.RemoteCreatedAt = time.UnixMilli(remoteCreatedNull.Int64)
	}
	if nextRetryNull.Valid {
		e.NextRetryAt = time.UnixMilli(nextRetryNull.Int64)
	}
	e.Status = repo.SyncOutStatus(statusStr)
	return e, nil
}

// ScanSyncOutEntryRows scans all rows matching SyncOutSelectColumns.
func ScanSyncOutEntryRows(rows *sql.Rows) ([]repo.SyncOutEntry, error) {
	var out []repo.SyncOutEntry
	for rows.Next() {
		item, err := ScanSyncOutEntry(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan entries_sync_out row: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("entries_sync_out row iteration error: %w", err)
	}
	return out, nil
}
