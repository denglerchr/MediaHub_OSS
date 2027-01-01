package utils

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"mediahub_oss/internal/logging/audit"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
	"mediahub_oss/internal/shared/ulid"
)

// ParseULIDParam extracts and parses a required ULID path parameter.
func ParseULIDParam(w http.ResponseWriter, r *http.Request, paramName string) (repo.ULID, bool) {
	raw := r.PathValue(paramName)
	if raw == "" {
		RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("Missing required path parameter: %s", paramName))
		return repo.ULID{}, false
	}
	parsed, err := ulid.Parse(raw)
	if err != nil {
		RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("Invalid %s path parameter", paramName))
		return repo.ULID{}, false
	}
	return parsed, true
}

// ParseRuleIDs extracts and parses "database_id" and a second rule ULID path parameter.
func ParseRuleIDs(w http.ResponseWriter, r *http.Request, ruleParam string) (dbID, ruleID repo.ULID, ok bool) {
	dbID, ok = ParseULIDParam(w, r, "database_id")
	if !ok {
		return repo.ULID{}, repo.ULID{}, false
	}
	ruleID, ok = ParseULIDParam(w, r, ruleParam)
	if !ok {
		return repo.ULID{}, repo.ULID{}, false
	}
	return dbID, ruleID, true
}

// LogRuleAudit records a database-scoped rule audit entry with composite "<database_id>:<rule_id>".
func LogRuleAudit(auditor audit.AuditLogger, r *http.Request, action string, dbID, ruleID repo.ULID, details map[string]any) {
	if auditor == nil {
		return
	}
	user := GetUserFromContext(r.Context())
	auditor.Log(r.Context(), action, user.Username, fmt.Sprintf("%s:%s", dbID.String(), ruleID.String()), details)
}

// ValidateRuleName checks that a webhook, sync rule, or share link name is valid UTF-8,
// contains no control characters, and is 1..64 non-empty characters.
func ValidateRuleName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("name is required")
	}
	if !utf8.ValidString(trimmed) {
		return "", fmt.Errorf("name must be valid UTF-8")
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("name must not contain control characters")
		}
	}
	if utf8.RuneCountInString(trimmed) > 64 {
		return "", fmt.Errorf("name must not exceed 64 characters")
	}
	return trimmed, nil
}

// OptionalFilter distinguishes an omitted "filter" JSON field from an explicit "filter": null.
type OptionalFilter struct {
	Set   bool
	Value *repo.FilterGroup
}

// UnmarshalJSON implements json.Unmarshaler for tri-state PATCH handling.
func (o *OptionalFilter) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Value = nil
		return nil
	}
	var fg repo.FilterGroup
	if err := json.Unmarshal(data, &fg); err != nil {
		return err
	}
	o.Value = &fg
	return nil
}

// OptionalMap distinguishes an omitted map field from an explicit null or JSON object.
type OptionalMap[V any] struct {
	Set   bool
	Value map[string]V
}

// OptionalStringMap distinguishes an omitted map[string]string field in PATCH requests.
type OptionalStringMap = OptionalMap[string]

// OptionalAnyMap distinguishes an omitted map[string]any field in PATCH requests.
type OptionalAnyMap = OptionalMap[any]

// OptionalStringSlice distinguishes an omitted []string field from an explicit null or JSON array.
type OptionalStringSlice struct {
	Set   bool
	Value []string
}

// UnmarshalJSON implements json.Unmarshaler for tri-state PATCH handling.
func (o *OptionalStringSlice) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Value = nil
		return nil
	}
	var vals []string
	if err := json.Unmarshal(data, &vals); err != nil {
		return err
	}
	o.Value = vals
	return nil
}

// UnmarshalJSON implements json.Unmarshaler for tri-state map updates.
func (o *OptionalMap[V]) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Value = map[string]V{}
		return nil
	}
	var m map[string]V
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	if m == nil {
		m = map[string]V{}
	}
	o.Value = m
	return nil
}

// GetDatabaseForRule fetches a database by ID or writes an HTTP 404/500 error response.
func GetDatabaseForRule(ctx context.Context, w http.ResponseWriter, repository repo.Repository, logger *slog.Logger, dbID repo.ULID) (repo.Database, bool) {
	db, err := repository.GetDatabase(ctx, dbID)
	if err != nil {
		if errors.Is(err, customerrors.ErrNotFound) {
			RespondWithError(w, http.StatusNotFound, "Database not found.")
			return repo.Database{}, false
		}
		if logger != nil {
			logger.Error("Failed to retrieve database", "database_id", dbID.String(), "error", err)
		}
		RespondWithError(w, http.StatusInternalServerError, "Failed to retrieve database.")
		return repo.Database{}, false
	}
	return db, true
}

// RespondRuleRepoError maps common repository errors for webhook/sync rule CRUD endpoints.
func RespondRuleRepoError(w http.ResponseWriter, logger *slog.Logger, err error, notFoundMsg, conflictMsg, fallbackMsg string) {
	switch {
	case errors.Is(err, customerrors.ErrNotFound):
		RespondWithError(w, http.StatusNotFound, notFoundMsg)
	case errors.Is(err, customerrors.ErrConflict):
		RespondWithError(w, http.StatusConflict, conflictMsg)
	case errors.Is(err, customerrors.ErrValidation):
		RespondWithError(w, http.StatusBadRequest, err.Error())
	default:
		if logger != nil {
			logger.Error(fallbackMsg, "error", err)
		}
		RespondWithError(w, http.StatusInternalServerError, fallbackMsg)
	}
}
