package webhookhandler

import (
	"fmt"
	"net/http"
	"strings"

	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/shared/ulid"
	"mediahub_oss/internal/webhooks"
)

// @Summary Create a database webhook
// @Description Creates a new outbound webhook configuration for a database.
// @Tags webhook
// @Accept json
// @Produce json
// @Param database_id path string true "Database ID"
// @Param webhook body WebhookCreatePayload true "Webhook configuration"
// @Success 201 {object} WebhookResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid payload, URL, headers, events, or filter"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database not found"
// @Failure 409 {object} utils.ErrorResponse "Webhook name already exists in database"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Webhooks globally disabled"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/webhook [post]
func (h *WebhookHandler) CreateWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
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

	var payload WebhookCreatePayload
	if status, msg := utils.DecodeJSONBody(w, r, &payload); status != 0 {
		utils.RespondWithError(w, status, msg)
		return
	}

	name, err := utils.ValidateRuleName(payload.Name)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.validateURL(payload.URL); err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	eventsMask := repo.WebhookEventEntryReady
	if payload.Events != nil {
		eventsMask, err = repo.ParseWebhookEvents(payload.Events)
		if err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if err := webhooks.ValidateHeaders(payload.Headers); err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := outbound.ValidateFilterGroup(payload.Filter, db.ContentType, db.CustomFields); err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid filter: %v", err))
		return
	}

	enabled := true
	if payload.Enabled != nil {
		enabled = *payload.Enabled
	}

	headers := payload.Headers
	if headers == nil {
		headers = map[string]string{}
	}

	created, err := h.Repo.CreateDatabaseWebhook(ctx, repo.DatabaseWebhook{
		ID:         ulid.New(),
		DatabaseID: dbID,
		Name:       name,
		URL:        strings.TrimSpace(payload.URL),
		Events:     eventsMask,
		Headers:    headers,
		Filter:     payload.Filter,
		Enabled:    enabled,
	})
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Database not found.", "A webhook with the requested name already exists in this database.", "Failed to create webhook")
		return
	}

	// Never log custom headers (may contain secrets) in audit logs.
	utils.LogRuleAudit(h.Auditor, r, "database.webhook_create", dbID, created.ID, map[string]any{
		"database_id": dbID.String(),
		"name":        created.Name,
		"url":         created.URL,
		"events":      repo.FormatWebhookEvents(created.Events),
		"enabled":     created.Enabled,
	})

	utils.RespondWithJSON(w, http.StatusCreated, h.mapWebhook(created))
}

// @Summary Update a database webhook
// @Description Partially updates the mutable configuration fields of an existing webhook.
// @Tags webhook
// @Accept json
// @Produce json
// @Param database_id path string true "Database ID"
// @Param webhookID path string true "Webhook ID"
// @Param webhook body WebhookPatchPayload true "Partial webhook configuration update"
// @Success 200 {object} WebhookResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid payload, URL, headers, events, or filter"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or webhook not found"
// @Failure 409 {object} utils.ErrorResponse "Webhook name already exists in database"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Webhooks globally disabled"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/webhook/{webhookID} [patch]
func (h *WebhookHandler) PatchWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, whID, ok := utils.ParseRuleIDs(w, r, "webhookID")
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

	existing, err := h.Repo.GetDatabaseWebhook(ctx, dbID, whID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Webhook or database not found.", "", "Failed to retrieve webhook")
		return
	}

	var payload WebhookPatchPayload
	if status, msg := utils.DecodeJSONBody(w, r, &payload); status != 0 {
		utils.RespondWithError(w, status, msg)
		return
	}

	if payload.Name == nil && payload.URL == nil && !payload.eventsSet && !payload.Headers.Set && !payload.Filter.Set && payload.Enabled == nil {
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
	if payload.URL != nil {
		if err := h.validateURL(*payload.URL); err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, err.Error())
			return
		}
		existing.URL = strings.TrimSpace(*payload.URL)
	}
	if payload.eventsSet {
		mask, err := repo.ParseWebhookEvents(payload.Events)
		if err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, err.Error())
			return
		}
		existing.Events = mask
	}
	if payload.Headers.Set {
		if err := webhooks.ValidateHeaders(payload.Headers.Value); err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, err.Error())
			return
		}
		existing.Headers = payload.Headers.Value
	}
	if payload.Filter.Set {
		if err := outbound.ValidateFilterGroup(payload.Filter.Value, db.ContentType, db.CustomFields); err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid filter: %v", err))
			return
		}
		existing.Filter = payload.Filter.Value
	}
	if payload.Enabled != nil {
		existing.Enabled = *payload.Enabled
	}

	updated, err := h.Repo.UpdateDatabaseWebhook(ctx, existing)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Webhook or database not found.", "A webhook with the requested name already exists in this database.", "Failed to update webhook")
		return
	}

	utils.LogRuleAudit(h.Auditor, r, "database.webhook_update", dbID, updated.ID, map[string]any{
		"database_id": dbID.String(),
		"name":        updated.Name,
		"url":         updated.URL,
		"events":      repo.FormatWebhookEvents(updated.Events),
		"enabled":     updated.Enabled,
	})

	utils.RespondWithJSON(w, http.StatusOK, h.mapWebhook(updated))
}
