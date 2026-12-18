package synchandler

import (
	"fmt"
	"net/http"

	"mediahub_oss/internal/httpserver/utils"
)

// @Summary List database sync rules
// @Description Retrieves all Edge -> Central synchronization rules configured for a database along with live queue counts.
// @Tags sync
// @Produce json
// @Param database_id path string true "Database ID"
// @Success 200 {array} SyncResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/syncs [get]
func (h *SyncHandler) ListSyncs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	if _, ok := utils.GetDatabaseForRule(ctx, w, h.Repo, h.Logger, dbID); !ok {
		return
	}

	rules, err := h.Repo.ListDatabaseSyncs(ctx, dbID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Database not found.", "", "Failed to list sync rules")
		return
	}

	resp := make([]SyncResponse, 0, len(rules))
	for _, s := range rules {
		stats, ok := h.loadSyncQueueStats(ctx, w, s.ID)
		if !ok {
			return
		}
		resp = append(resp, mapSyncResponse(s, stats))
	}
	utils.RespondWithJSON(w, http.StatusOK, resp)
}

// @Summary Get a database sync rule
// @Description Retrieves a single Edge -> Central synchronization rule and its live queue statistics.
// @Tags sync
// @Produce json
// @Param database_id path string true "Database ID"
// @Param syncID path string true "Sync Rule ID"
// @Success 200 {object} SyncResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id or syncID"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or sync rule not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/sync/{syncID} [get]
func (h *SyncHandler) GetSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, syncID, ok := utils.ParseRuleIDs(w, r, "syncID")
	if !ok {
		return
	}

	rule, err := h.Repo.GetDatabaseSync(ctx, dbID, syncID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to retrieve sync rule")
		return
	}
	stats, ok := h.loadSyncQueueStats(ctx, w, syncID)
	if !ok {
		return
	}

	utils.RespondWithJSON(w, http.StatusOK, mapSyncResponse(rule, stats))
}

// @Summary Delete a database sync rule
// @Description Deletes a sync rule and its local entries_sync_out tracking rows without deleting entries on Central.
// @Tags sync
// @Produce json
// @Param database_id path string true "Database ID"
// @Param syncID path string true "Sync Rule ID"
// @Success 200 {object} utils.MessageResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id or syncID"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or sync rule not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/sync/{syncID} [delete]
func (h *SyncHandler) DeleteSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, syncID, ok := utils.ParseRuleIDs(w, r, "syncID")
	if !ok {
		return
	}

	existing, err := h.Repo.GetDatabaseSync(ctx, dbID, syncID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to retrieve sync rule")
		return
	}

	if err := h.Repo.DeleteDatabaseSync(ctx, dbID, syncID); err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to delete sync rule")
		return
	}

	utils.LogRuleAudit(h.Auditor, r, "database.sync_delete", dbID, syncID, map[string]any{
		"database_id": dbID.String(),
		"name":        existing.Name,
	})

	utils.RespondWithJSON(w, http.StatusOK, utils.MessageResponse{
		Message: fmt.Sprintf("Sync target '%s' (ID: %s) was successfully deleted from database '%s'.", existing.Name, syncID.String(), dbID.String()),
	})
}
