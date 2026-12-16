package synchandler

import (
	"fmt"
	"net/http"
	"strings"

	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/shared/ulid"
)

// @Summary Create a database sync rule
// @Description Creates a new Edge -> Central synchronization rule and optionally backfills up to 1000 matching ready entries.
// @Tags sync
// @Accept json
// @Produce json
// @Param database_id path string true "Database ID"
// @Param sync body SyncCreatePayload true "Sync rule configuration"
// @Success 201 {object} SyncCreateResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid payload, remote_url, remote_database_id, api_key, filter, or static_fields"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database not found"
// @Failure 409 {object} utils.ErrorResponse "Sync rule name already exists in database"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Outbound sync globally disabled"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/sync [post]
func (h *SyncHandler) CreateSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	if !h.isEnabled() {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Outbound sync is globally disabled (sync.allowed_hosts is empty).")
		return
	}

	db, ok := utils.GetDatabaseForRule(ctx, w, r, h.Repo, h.Logger, dbID)
	if !ok {
		return
	}

	var payload SyncCreatePayload
	if status, msg := utils.DecodeJSONBody(w, r, &payload); status != 0 {
		utils.RespondWithError(w, status, msg)
		return
	}

	name, err := utils.ValidateRuleName(payload.Name)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.validateRemoteURL(payload.RemoteURL); err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	remoteDBID, err := ulid.Parse(strings.TrimSpace(payload.RemoteDatabaseID))
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, "Invalid remote_database_id ULID")
		return
	}
	apiKey := strings.TrimSpace(payload.APIKey)
	if apiKey == "" {
		utils.RespondWithError(w, http.StatusBadRequest, "api_key is required")
		return
	}
	if err := outbound.ValidateFilterGroup(payload.Filter, db.ContentType, db.CustomFields); err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid filter: %v", err))
		return
	}
	if err := sqlutil.ValidateStaticFields(payload.StaticFields); err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid static_fields: %v", err))
		return
	}

	enabled := true
	if payload.Enabled != nil {
		enabled = *payload.Enabled
	}
	backfill := payload.Backfill

	staticFields := payload.StaticFields
	if staticFields == nil {
		staticFields = map[string]any{}
	}

	created, err := h.Repo.CreateDatabaseSync(ctx, repo.DatabaseSync{
		ID:               ulid.New(),
		DatabaseID:       dbID,
		Name:             name,
		RemoteURL:        strings.TrimSpace(payload.RemoteURL),
		RemoteDatabaseID: remoteDBID,
		APIKey:           apiKey,
		APIKeyHint:       sqlutil.FormatAPIKeyHint(apiKey),
		Filter:           payload.Filter,
		StaticFields:     staticFields,
		Enabled:          enabled,
	})
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Database not found.", "A sync rule with the requested name already exists in this database.", "Failed to create sync rule")
		return
	}

	// Audit rule creation immediately after commit (even if optional initial backfill fails);
	// never log api_key in audit details.
	h.logAudit(r, "database.sync_create", fmt.Sprintf("%s:%s", dbID.String(), created.ID.String()), map[string]any{
		"database_id":        dbID.String(),
		"name":               created.Name,
		"remote_url":         created.RemoteURL,
		"remote_database_id": created.RemoteDatabaseID.String(),
		"enabled":            created.Enabled,
		"backfill":           backfill,
	})

	var bfRes repo.SyncBackfillResult
	if backfill {
		bfRes, err = h.Repo.BackfillSyncEntries(ctx, created, db.CustomFields, repo.SyncBackfillOptions{
			Limit: repo.MaxQueryLimit,
		})
		if err != nil {
			h.Logger.Error("Initial sync backfill failed", "sync_id", created.ID.String(), "error", err)
			utils.RespondWithError(w, http.StatusInternalServerError, "Sync rule created but initial backfill failed.")
			return
		}
		if created.Enabled && bfRes.QueuedCount > 0 && h.Worker != nil {
			h.Worker.Notify()
		}
	}

	stats, _ := h.Repo.GetSyncQueueStats(ctx, created.ID)

	utils.RespondWithJSON(w, http.StatusCreated, SyncCreateResponse{
		SyncResponse:    mapSyncResponse(created, stats),
		BackfillQueued:  bfRes.QueuedCount,
		BackfillHasMore: bfRes.HasMore,
	})
}

// @Summary Update a database sync rule
// @Description Partially updates the mutable fields of an existing sync rule (remote_url and remote_database_id are immutable).
// @Tags sync
// @Accept json
// @Produce json
// @Param database_id path string true "Database ID"
// @Param syncID path string true "Sync Rule ID"
// @Param sync body SyncPatchPayload true "Partial sync rule update"
// @Success 200 {object} SyncResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid payload or attempt to mutate immutable remote_url/remote_database_id"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or sync rule not found"
// @Failure 409 {object} utils.ErrorResponse "Sync rule name already exists in database"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Outbound sync globally disabled"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/sync/{syncID} [patch]
func (h *SyncHandler) PatchSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	syncID, ok := utils.ParseULIDParam(w, r, "syncID")
	if !ok {
		return
	}
	if !h.isEnabled() {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Outbound sync is globally disabled (sync.allowed_hosts is empty).")
		return
	}

	db, ok := utils.GetDatabaseForRule(ctx, w, r, h.Repo, h.Logger, dbID)
	if !ok {
		return
	}

	existing, err := h.Repo.GetDatabaseSync(ctx, dbID, syncID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "", "Failed to retrieve sync rule")
		return
	}
	wasEnabled := existing.Enabled

	var payload SyncPatchPayload
	if status, msg := utils.DecodeJSONBody(w, r, &payload); status != 0 {
		utils.RespondWithError(w, status, msg)
		return
	}

	if payload.RemoteURL != nil || payload.RemoteDatabaseID != nil {
		utils.RespondWithError(w, http.StatusBadRequest, "remote_url and remote_database_id are immutable after creation.")
		return
	}
	if payload.Name == nil && payload.APIKey == nil && !payload.Filter.Set && !payload.StaticFields.Set && payload.Enabled == nil {
		utils.RespondWithError(w, http.StatusBadRequest, "Empty update payload")
		return
	}

	if payload.Name != nil {
		name, err := utils.ValidateRuleName(*payload.Name)
		if err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, err.Error())
			return
		}
		existing.Name = name
	}
	if payload.APIKey != nil {
		apiKey := strings.TrimSpace(*payload.APIKey)
		if apiKey == "" {
			utils.RespondWithError(w, http.StatusBadRequest, "api_key must not be empty")
			return
		}
		existing.APIKey = apiKey
		existing.APIKeyHint = sqlutil.FormatAPIKeyHint(apiKey)
	}
	if payload.Filter.Set {
		if err := outbound.ValidateFilterGroup(payload.Filter.Value, db.ContentType, db.CustomFields); err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid filter: %v", err))
			return
		}
		existing.Filter = payload.Filter.Value
	}
	if payload.StaticFields.Set {
		if err := sqlutil.ValidateStaticFields(payload.StaticFields.Value); err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid static_fields: %v", err))
			return
		}
		existing.StaticFields = payload.StaticFields.Value
	}
	if payload.Enabled != nil {
		existing.Enabled = *payload.Enabled
	}

	updated, err := h.Repo.UpdateDatabaseSync(ctx, existing)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Sync rule or database not found.", "A sync rule with the requested name already exists in this database.", "Failed to update sync rule")
		return
	}

	if !wasEnabled && updated.Enabled && h.Worker != nil {
		h.Worker.Notify()
	}

	stats, err := h.Repo.GetSyncQueueStats(ctx, syncID)
	if err != nil {
		h.Logger.Error("Failed to load sync queue stats", "sync_id", syncID.String(), "error", err)
		utils.RespondWithError(w, http.StatusInternalServerError, "Failed to retrieve sync queue statistics.")
		return
	}

	h.logAudit(r, "database.sync_update", fmt.Sprintf("%s:%s", dbID.String(), syncID.String()), map[string]any{
		"database_id": dbID.String(),
		"name":        updated.Name,
		"enabled":     updated.Enabled,
	})

	utils.RespondWithJSON(w, http.StatusOK, mapSyncResponse(updated, stats))
}
