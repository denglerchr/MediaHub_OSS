package synchandler

import (
	"fmt"
	"net/http"

	"mediahub_oss/internal/httpserver/utils"
)

// @Summary Test a database sync rule
// @Description Verifies Central connectivity, effective can_create permissions via /api/me, schema compatibility via /api/database/{remote_database_id}, and major version compatibility via /api/info.
// @Tags sync
// @Produce json
// @Param database_id path string true "Database ID"
// @Param syncID path string true "Sync Rule ID"
// @Success 200 {object} SyncTestResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid IDs or remote_url blocked by allowed_hosts"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or sync rule not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Outbound sync globally disabled"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/sync/{syncID}/test [post]
func (h *SyncHandler) TestSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, syncID, ok := utils.ParseRuleIDs(w, r, "syncID")
	if !ok {
		return
	}
	if !h.requireEnabled(w) {
		return
	}

	db, ok := utils.GetDatabaseForRule(ctx, w, h.Repo, h.Logger, dbID)
	if !ok {
		return
	}

	rule, err := h.Repo.GetDatabaseSync(ctx, dbID, syncID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to retrieve sync rule")
		return
	}

	if err := h.validateRemoteURL(rule.RemoteURL); err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	res, err := h.Worker.TestConnection(ctx, db, rule)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	utils.LogRuleAudit(h.Auditor, r, "database.sync_test", dbID, syncID, map[string]any{
		"database_id": dbID.String(),
		"name":        rule.Name,
		"success":     res.Success,
		"can_create":  res.CanCreate,
	})

	utils.RespondWithJSON(w, http.StatusOK, res)
}

// @Summary Rewind sync cursor / retry failed entries
// @Description Resets sync_cursor_id (from optional idstart, defaulting to 0), optionally resets failed queue rows back to pending, and wakes the background sync worker.
// @Tags sync
// @Produce json
// @Param database_id path string true "Database ID"
// @Param syncID path string true "Sync Rule ID"
// @Param idstart query int false "Inclusive entry ID lower bound (>= 0; sets sync_cursor_id = max(0, idstart - 1))"
// @Param retry_failed query bool false "Re-queue existing failed rows back to pending"
// @Success 202 {object} SyncBackfillResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid IDs or query parameters"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or sync rule not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Outbound sync globally disabled"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/sync/{syncID}/backfill [post]
func (h *SyncHandler) BackfillSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, syncID, ok := utils.ParseRuleIDs(w, r, "syncID")
	if !ok {
		return
	}
	if !h.requireEnabled(w) {
		return
	}

	cursorID, retryFailed, err := parseBackfillParams(r)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	rule, err := h.Repo.GetDatabaseSync(ctx, dbID, syncID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to retrieve sync rule")
		return
	}

	retriedCount, err := h.Repo.ResetSyncCursor(ctx, dbID, syncID, cursorID, retryFailed)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to schedule sync backfill")
		return
	}

	if rule.Enabled {
		h.Worker.Notify()
	}

	utils.LogRuleAudit(h.Auditor, r, "database.sync_backfill", dbID, syncID, map[string]any{
		"database_id":          dbID.String(),
		"name":                 rule.Name,
		"sync_cursor_id":       cursorID,
		"retried_failed_count": retriedCount,
		"retry_failed":         retryFailed,
	})

	msg := fmt.Sprintf("Scheduled background backfill from sync cursor #%d.", cursorID)
	if retriedCount > 0 {
		msg = fmt.Sprintf("Scheduled background backfill from sync cursor #%d and re-queued %d failed entries.", cursorID, retriedCount)
	}

	utils.RespondWithJSON(w, http.StatusAccepted, SyncBackfillResponse{
		SyncID:             syncID.String(),
		SyncCursorID:       cursorID,
		RetriedFailedCount: retriedCount,
		Message:            msg,
	})
}

func parseBackfillParams(r *http.Request) (cursorID int64, retryFailed bool, err error) {
	idStart, err := utils.ParseQueryInt64(r, "idstart", 0)
	if err != nil || idStart < 0 {
		return 0, false, fmt.Errorf("idstart must be a non-negative integer")
	}
	if idStart > 0 {
		cursorID = idStart - 1
	}

	retryFailed, err = utils.ParseQueryBool(r, "retry_failed", false)
	if err != nil {
		return 0, false, err
	}

	return cursorID, retryFailed, nil
}
