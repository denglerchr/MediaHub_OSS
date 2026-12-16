package synchandler

import (
	"fmt"
	"net/http"
	"strings"

	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
)

// @Summary List outbound sync entry states
// @Description Retrieves paginated entries_sync_out diagnostic rows for a sync rule ordered by local_entry_id ASC.
// @Tags sync
// @Produce json
// @Param database_id path string true "Database ID"
// @Param syncID path string true "Sync Rule ID"
// @Param status query string false "Filter by status (pending, in_progress, synced, failed)"
// @Param limit query int false "Max rows to return (1..1000, default 50)"
// @Param offset query int false "Row offset (>= 0, default 0)"
// @Success 200 {array} SyncOutEntryResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid IDs or query parameters"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or sync rule not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/sync/{syncID}/entries [get]
func (h *SyncHandler) ListSyncEntries(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	syncID, ok := utils.ParseULIDParam(w, r, "syncID")
	if !ok {
		return
	}

	if _, err := h.Repo.GetDatabaseSync(ctx, dbID, syncID); err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to retrieve sync rule")
		return
	}

	var statusFilter repo.SyncOutStatus
	if rawStatus := strings.TrimSpace(r.URL.Query().Get("status")); rawStatus != "" {
		st := repo.SyncOutStatus(rawStatus)
		if !repo.IsValidSyncOutStatus(st) {
			utils.RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid status %q", rawStatus))
			return
		}
		statusFilter = st
	}

	limit, err := utils.ParseQueryInt(r, "limit", 50)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	if limit < 1 || limit > repo.MaxQueryLimit {
		utils.RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", repo.MaxQueryLimit))
		return
	}

	offset, err := utils.ParseQueryInt(r, "offset", 0)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	if offset < 0 {
		utils.RespondWithError(w, http.StatusBadRequest, "offset must be non-negative")
		return
	}

	rows, err := h.Repo.ListSyncOutEntries(ctx, syncID, repo.SyncOutQueryOptions{
		Status: statusFilter,
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		h.Logger.Error("Failed to list sync entries", "sync_id", syncID.String(), "error", err)
		utils.RespondWithError(w, http.StatusInternalServerError, "Failed to retrieve sync entries.")
		return
	}

	resp := make([]SyncOutEntryResponse, 0, len(rows))
	for _, row := range rows {
		resp = append(resp, mapSyncOutEntryResponse(row))
	}
	utils.RespondWithJSON(w, http.StatusOK, resp)
}
