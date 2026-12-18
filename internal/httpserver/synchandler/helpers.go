package synchandler

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
)

func (h *SyncHandler) requireEnabled(w http.ResponseWriter) bool {
	if h.Worker == nil || !h.Worker.IsEnabled() {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Outbound sync is globally disabled (sync.allowed_hosts is empty).")
		return false
	}
	return true
}

func (h *SyncHandler) loadSyncQueueStats(ctx context.Context, w http.ResponseWriter, syncID repo.ULID) (repo.SyncQueueStats, bool) {
	stats, err := h.Repo.GetSyncQueueStats(ctx, syncID)
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("Failed to load sync queue stats", "sync_id", syncID.String(), "error", err)
		}
		utils.RespondWithError(w, http.StatusInternalServerError, "Failed to retrieve sync queue statistics.")
		return repo.SyncQueueStats{}, false
	}
	return stats, true
}

func (h *SyncHandler) validateRemoteURL(rawURL string) error {
	if h.HostPolicy == nil {
		return fmt.Errorf("outbound sync is globally disabled")
	}
	return h.HostPolicy.ValidateURL(rawURL)
}

func nullableUnixMilli(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	ms := t.UnixMilli()
	return &ms
}

func mapSyncResponse(s repo.DatabaseSync, stats repo.SyncQueueStats) SyncResponse {
	staticFields := s.StaticFields
	if staticFields == nil {
		staticFields = map[string]any{}
	}
	return SyncResponse{
		ID:               s.ID.String(),
		DatabaseID:       s.DatabaseID.String(),
		Name:             s.Name,
		RemoteURL:        s.RemoteURL,
		RemoteDatabaseID: s.RemoteDatabaseID.String(),
		APIKeyHint:       s.APIKeyHint,
		Filter:           s.Filter,
		StaticFields:     staticFields,
		Enabled:          s.Enabled,
		SyncCursorID:     s.SyncCursorID,
		PendingCount:     stats.PendingCount,
		InProgressCount:  stats.InProgressCount,
		SyncedCount:      stats.SyncedCount,
		FailedCount:      stats.FailedCount,
		LastError:        s.LastError,
		LastErrorAt:      nullableUnixMilli(s.LastErrorAt),
		LastSyncedAt:     nullableUnixMilli(s.LastSyncedAt),
		CreatedAt:        s.CreatedAt.UnixMilli(),
		UpdatedAt:        s.UpdatedAt.UnixMilli(),
	}
}

func mapSyncOutEntryResponse(e repo.SyncOutEntry) SyncOutEntryResponse {
	var remoteEntryIDPtr *int64
	if e.RemoteEntryID != repo.NoEntryID {
		v := e.RemoteEntryID
		remoteEntryIDPtr = &v
	}
	return SyncOutEntryResponse{
		LocalEntryID:    e.LocalEntryID,
		RemoteEntryID:   remoteEntryIDPtr,
		RemoteCreatedAt: nullableUnixMilli(e.RemoteCreatedAt),
		Status:          string(e.Status),
		Attempts:        e.Attempts,
		NextRetryAt:     nullableUnixMilli(e.NextRetryAt),
		LastError:       e.LastError,
	}
}
