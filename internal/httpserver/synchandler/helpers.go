package synchandler

import (
	"fmt"
	"net/http"
	"time"

	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
)

func (h *SyncHandler) isEnabled() bool {
	if h.Worker != nil {
		return h.Worker.IsEnabled()
	}
	return h.HostPolicy != nil && h.HostPolicy.IsEnabled()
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

func (h *SyncHandler) logAudit(r *http.Request, action, resourceID string, details map[string]any) {
	if h.Auditor == nil {
		return
	}
	user := utils.GetUserFromContext(r.Context())
	h.Auditor.Log(r.Context(), action, user.Username, resourceID, details)
}
