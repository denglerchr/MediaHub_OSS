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

// ValidateRuleName checks that a webhook or sync rule name is 1..64 non-empty characters.
func ValidateRuleName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if len(trimmed) == 0 {
		return "", fmt.Errorf("name is required")
	}
	if len(trimmed) > 64 {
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

// OptionalStringMap distinguishes an omitted map field from an explicit null or JSON object.
type OptionalStringMap struct {
	Set   bool
	Value map[string]string
}

// UnmarshalJSON implements json.Unmarshaler for tri-state map updates.
func (o *OptionalStringMap) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Value = map[string]string{}
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	if m == nil {
		m = map[string]string{}
	}
	o.Value = m
	return nil
}

// OptionalAnyMap distinguishes an omitted map[string]any field from an explicit null or JSON object.
type OptionalAnyMap struct {
	Set   bool
	Value map[string]any
}

// UnmarshalJSON implements json.Unmarshaler for tri-state map updates.
func (o *OptionalAnyMap) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Value = map[string]any{}
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	if m == nil {
		m = map[string]any{}
	}
	o.Value = m
	return nil
}

// GetDatabaseForRule fetches a database by ID or writes an HTTP 404/500 error response.
func GetDatabaseForRule(ctx context.Context, w http.ResponseWriter, r *http.Request, repository repo.Repository, logger *slog.Logger, dbID repo.ULID) (repo.Database, bool) {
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
