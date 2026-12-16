package synchandler

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/syncer"
)

// @Summary Test a database sync rule
// @Description Verifies Central connectivity, effective can_create permissions via /api/me, and schema compatibility via /api/database/{remote_database_id}.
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
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	syncID, ok := utils.ParseULIDParam(w, r, "syncID")
	if !ok {
		return
	}
	if !h.isEnabled() || h.Worker == nil {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Outbound sync is globally disabled (sync.allowed_hosts is empty).")
		return
	}

	db, ok := utils.GetDatabaseForRule(ctx, w, r, h.Repo, h.Logger, dbID)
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

	h.logAudit(r, "database.sync_test", fmt.Sprintf("%s:%s", dbID.String(), syncID.String()), map[string]any{
		"database_id": dbID.String(),
		"name":        rule.Name,
		"success":     res.Success,
		"can_create":  res.CanCreate,
	})

	utils.RespondWithJSON(w, http.StatusOK, res)
}

// @Summary Backfill existing entries into a sync rule
// @Description Enqueues up to 1000 matching ready entries in SQL for outbound synchronization.
// @Tags sync
// @Produce json
// @Param database_id path string true "Database ID"
// @Param syncID path string true "Sync Rule ID"
// @Param limit query int false "Max entries to enqueue in this call (1..1000, default 1000)"
// @Param tstart query int false "Inclusive entry timestamp lower bound (Unix ms)"
// @Param tend query int false "Inclusive entry timestamp upper bound (Unix ms)"
// @Param idstart query int false "Inclusive entry ID lower bound (>= 0)"
// @Param retry_failed query bool false "Re-queue existing failed rows before scanning untracked entries"
// @Success 200 {object} SyncBackfillResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid IDs or query parameters"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or sync rule not found"
// @Failure 409 {object} utils.ErrorResponse "Backfill already in progress or unsynced backlog cap reached"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Outbound sync globally disabled"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/sync/{syncID}/backfill [post]
func (h *SyncHandler) BackfillSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	syncID, ok := utils.ParseULIDParam(w, r, "syncID")
	if !ok {
		return
	}
	if !h.isEnabled() || h.Worker == nil {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Outbound sync is globally disabled (sync.allowed_hosts is empty).")
		return
	}

	opts, err := parseBackfillOptions(r)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	db, ok := utils.GetDatabaseForRule(ctx, w, r, h.Repo, h.Logger, dbID)
	if !ok {
		return
	}
	rule, err := h.Repo.GetDatabaseSync(ctx, dbID, syncID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to retrieve sync rule")
		return
	}

	if !h.Worker.TryAcquireBackfill(syncID) {
		utils.RespondWithError(w, http.StatusConflict, "Another backfill operation is already running for this sync rule.")
		return
	}
	defer h.Worker.ReleaseBackfill(syncID)

	unsynced, err := h.Repo.CountUnsyncedEntries(ctx, syncID)
	if err != nil {
		h.Logger.Error("Failed to count unsynced entries", "sync_id", syncID.String(), "error", err)
		utils.RespondWithError(w, http.StatusInternalServerError, "Failed to check sync queue backlog.")
		return
	}
	if unsynced >= syncer.MaxBacklogPerRule {
		utils.RespondWithError(w, http.StatusConflict, fmt.Sprintf("Unsynced backlog has reached the safety limit (%d rows).", syncer.MaxBacklogPerRule))
		return
	}

	res, err := h.Repo.BackfillSyncEntries(ctx, rule, db.CustomFields, opts)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Database not found.", "", "Failed to execute sync backfill")
		return
	}

	if rule.Enabled && res.QueuedCount > 0 {
		h.Worker.Notify()
	}

	h.logAudit(r, "database.sync_backfill", fmt.Sprintf("%s:%s", dbID.String(), syncID.String()), map[string]any{
		"database_id":  dbID.String(),
		"name":         rule.Name,
		"queued_count": res.QueuedCount,
		"has_more":     res.HasMore,
		"retry_failed": opts.RetryFailed,
	})

	utils.RespondWithJSON(w, http.StatusOK, SyncBackfillResponse{
		SyncID:      syncID.String(),
		QueuedCount: res.QueuedCount,
		HasMore:     res.HasMore,
		Message:     fmt.Sprintf("Queued %d existing matching entries for synchronization.", res.QueuedCount),
	})
}

func parseBackfillOptions(r *http.Request) (repo.SyncBackfillOptions, error) {
	q := r.URL.Query()
	limit, err := utils.ParseQueryInt(r, "limit", repo.MaxQueryLimit)
	if err != nil {
		return repo.SyncBackfillOptions{}, err
	}
	if limit < 1 || limit > repo.MaxQueryLimit {
		return repo.SyncBackfillOptions{}, fmt.Errorf("limit must be between 1 and %d", repo.MaxQueryLimit)
	}

	opts := repo.SyncBackfillOptions{Limit: limit}

	var hasTStart, hasTEnd bool
	var tstartMs, tendMs int64
	if raw := q.Get("tstart"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return repo.SyncBackfillOptions{}, fmt.Errorf("invalid value for parameter 'tstart': must be an integer")
		}
		hasTStart = true
		tstartMs = v
		opts.TStart = time.UnixMilli(v)
	}
	if raw := q.Get("tend"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return repo.SyncBackfillOptions{}, fmt.Errorf("invalid value for parameter 'tend': must be an integer")
		}
		hasTEnd = true
		tendMs = v
		opts.TEnd = time.UnixMilli(v)
	}
	if hasTStart && hasTEnd && tstartMs > tendMs {
		return repo.SyncBackfillOptions{}, fmt.Errorf("tstart must not exceed tend")
	}

	if raw := q.Get("idstart"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			return repo.SyncBackfillOptions{}, fmt.Errorf("idstart must be a non-negative integer")
		}
		opts.IDStart = v
	}

	if raw := q.Get("retry_failed"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return repo.SyncBackfillOptions{}, fmt.Errorf("invalid value for parameter 'retry_failed': must be a boolean")
		}
		opts.RetryFailed = v
	}

	return opts, nil
}
