package synchandler

import (
	"log/slog"

	"mediahub_oss/internal/httpserver/utils"
	"mediahub_oss/internal/logging/audit"
	"mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/syncer"
)

// SyncHandler serves database-level Edge -> Central synchronization endpoints.
type SyncHandler struct {
	Logger     *slog.Logger
	Auditor    audit.AuditLogger
	Repo       repository.Repository
	HostPolicy *outbound.HostPolicy
	Worker     *syncer.Worker
}

// SyncCreatePayload defines the JSON body for POST /api/database/{database_id}/sync.
type SyncCreatePayload struct {
	Name             string                  `json:"name"`
	RemoteURL        string                  `json:"remote_url"`
	RemoteDatabaseID string                  `json:"remote_database_id"`
	APIKey           string                  `json:"api_key"`
	Filter           *repository.FilterGroup `json:"filter,omitempty"`
	StaticFields     map[string]any          `json:"static_fields,omitempty"`
	Enabled          *bool                   `json:"enabled,omitempty"`
	Backfill         bool                    `json:"backfill,omitempty"`
}

// SyncPatchPayload defines the JSON body for PATCH /api/database/{database_id}/sync/{syncID}.
type SyncPatchPayload struct {
	Name             *string              `json:"name,omitempty"`
	RemoteURL        *string              `json:"remote_url,omitempty" swaggerignore:"true"`
	RemoteDatabaseID *string              `json:"remote_database_id,omitempty" swaggerignore:"true"`
	APIKey           *string              `json:"api_key,omitempty"`
	Filter           utils.OptionalFilter `json:"filter" swaggertype:"object"`
	StaticFields     utils.OptionalAnyMap `json:"static_fields" swaggertype:"object"`
	Enabled          *bool                `json:"enabled,omitempty"`
}

// SyncResponse represents an Edge -> Central sync rule plus live queue stats.
type SyncResponse struct {
	ID               string                  `json:"id"`
	DatabaseID       string                  `json:"database_id"`
	Name             string                  `json:"name"`
	RemoteURL        string                  `json:"remote_url"`
	RemoteDatabaseID string                  `json:"remote_database_id"`
	APIKeyHint       string                  `json:"api_key_hint"`
	Filter           *repository.FilterGroup `json:"filter"`
	StaticFields     map[string]any    `json:"static_fields"`
	Enabled          bool              `json:"enabled"`
	PendingCount     uint64            `json:"pending_count"`
	InProgressCount  uint64            `json:"in_progress_count"`
	SyncedCount      uint64            `json:"synced_count"`
	FailedCount      uint64            `json:"failed_count"`
	LastError        string            `json:"last_error"`
	LastErrorAt      *int64            `json:"last_error_at"`
	LastSyncedAt     *int64            `json:"last_synced_at"`
	CreatedAt        int64             `json:"created_at"`
	UpdatedAt        int64             `json:"updated_at"`
}

// SyncCreateResponse extends SyncResponse with initial backfill results.
type SyncCreateResponse struct {
	SyncResponse
	BackfillQueued  int  `json:"backfill_queued"`
	BackfillHasMore bool `json:"backfill_has_more"`
}

// SyncBackfillResponse represents the result of POST /api/database/{database_id}/sync/{syncID}/backfill.
type SyncBackfillResponse struct {
	SyncID      string `json:"sync_id"`
	QueuedCount int    `json:"queued_count"`
	HasMore     bool   `json:"has_more"`
	Message     string `json:"message"`
}

// SyncOutEntryResponse represents a single row in entries_sync_out.
type SyncOutEntryResponse struct {
	LocalEntryID    int64  `json:"local_entry_id"`
	RemoteEntryID   *int64 `json:"remote_entry_id"`
	RemoteCreatedAt *int64 `json:"remote_created_at"`
	Status          string `json:"status"`
	Attempts        int    `json:"attempts"`
	NextRetryAt     *int64 `json:"next_retry_at"`
	LastError       string `json:"last_error"`
}

// SyncTestResponse aliases syncer.TestConnectionResult for Swagger output.
type SyncTestResponse = syncer.TestConnectionResult
