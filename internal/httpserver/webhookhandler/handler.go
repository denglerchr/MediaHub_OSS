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

func (h *WebhookHandler) isEnabled() bool {
	if h.Dispatcher != nil {
		return h.Dispatcher.IsEnabled()
	}
	return h.HostPolicy != nil && h.HostPolicy.IsEnabled()
}

func (h *WebhookHandler) validateURL(rawURL string) error {
	if h.HostPolicy == nil {
		return fmt.Errorf("webhooks are globally disabled")
	}
	return h.HostPolicy.ValidateURL(rawURL)
}

func (h *WebhookHandler) mapWebhook(wh repo.DatabaseWebhook) WebhookResponse {
	var rt webhooks.RuntimeStatus
	if h.Dispatcher != nil {
		rt = h.Dispatcher.GetRuntimeStatus(wh.ID)
	}
	headers := wh.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	var lastErrorAtPtr *int64
	if rt.LastErrorAt != 0 {
		v := rt.LastErrorAt
		lastErrorAtPtr = &v
	}
	return WebhookResponse{
		ID:              wh.ID.String(),
		DatabaseID:      wh.DatabaseID.String(),
		Name:            wh.Name,
		URL:             wh.URL,
		Events:          repo.FormatWebhookEvents(wh.Events),
		Headers:         headers,
		Filter:          wh.Filter,
		Enabled:         wh.Enabled,
		LastStatusCode:  rt.LastStatusCode,
		LastError:       rt.LastError,
		LastErrorAt:     lastErrorAtPtr,
		LastTriggeredAt: rt.LastTriggeredAt,
		CreatedAt:       wh.CreatedAt.UnixMilli(),
		UpdatedAt:       wh.UpdatedAt.UnixMilli(),
	}
}

func (h *WebhookHandler) logAudit(r *http.Request, action, resourceID string, details map[string]any) {
	if h.Auditor == nil {
		return
	}
	user := utils.GetUserFromContext(r.Context())
	h.Auditor.Log(r.Context(), action, user.Username, resourceID, details)
}

// @Summary List database webhooks
// @Description Retrieves all webhook configurations for a database along with lightweight per-instance in-memory delivery status.
// @Tags webhook
// @Produce json
// @Param database_id path string true "Database ID"
// @Success 200 {array} WebhookResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/webhooks [get]
func (h *WebhookHandler) ListWebhooks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	if _, ok := utils.GetDatabaseForRule(ctx, w, r, h.Repo, h.Logger, dbID); !ok {
		return
	}

	items, err := h.Repo.ListDatabaseWebhooks(ctx, dbID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Database not found.", "", "Failed to list webhooks")
		return
	}

	resp := make([]WebhookResponse, 0, len(items))
	for _, wh := range items {
		resp = append(resp, h.mapWebhook(wh))
	}
	utils.RespondWithJSON(w, http.StatusOK, resp)
}

// @Summary Get a database webhook
// @Description Retrieves a single webhook configuration by ID for a database along with its per-instance in-memory delivery status.
// @Tags webhook
// @Produce json
// @Param database_id path string true "Database ID"
// @Param webhookID path string true "Webhook ID"
// @Success 200 {object} WebhookResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id or webhookID"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or webhook not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/webhook/{webhookID} [get]
func (h *WebhookHandler) GetWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	whID, ok := utils.ParseULIDParam(w, r, "webhookID")
	if !ok {
		return
	}

	wh, err := h.Repo.GetDatabaseWebhook(ctx, dbID, whID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Webhook or database not found.", "", "Failed to retrieve webhook")
		return
	}

	utils.RespondWithJSON(w, http.StatusOK, h.mapWebhook(wh))
}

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
	if !h.isEnabled() || h.Dispatcher == nil {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Webhooks are globally disabled (webhooks.allowed_hosts is empty).")
		return
	}

	db, ok := utils.GetDatabaseForRule(ctx, w, r, h.Repo, h.Logger, dbID)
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
	h.logAudit(r, "database.webhook_create", fmt.Sprintf("%s:%s", dbID.String(), created.ID.String()), map[string]any{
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
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	whID, ok := utils.ParseULIDParam(w, r, "webhookID")
	if !ok {
		return
	}
	if !h.isEnabled() || h.Dispatcher == nil {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Webhooks are globally disabled (webhooks.allowed_hosts is empty).")
		return
	}

	db, ok := utils.GetDatabaseForRule(ctx, w, r, h.Repo, h.Logger, dbID)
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

	if payload.Name == nil && payload.URL == nil && payload.Events == nil && !payload.Headers.Set && !payload.Filter.Set && payload.Enabled == nil {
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
	if payload.Events != nil {
		mask, err := repo.ParseWebhookEvents(*payload.Events)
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

	h.logAudit(r, "database.webhook_update", fmt.Sprintf("%s:%s", dbID.String(), updated.ID.String()), map[string]any{
		"database_id": dbID.String(),
		"name":        updated.Name,
		"url":         updated.URL,
		"events":      repo.FormatWebhookEvents(updated.Events),
		"enabled":     updated.Enabled,
	})

	utils.RespondWithJSON(w, http.StatusOK, h.mapWebhook(updated))
}

// @Summary Delete a database webhook
// @Description Permanently deletes a webhook configuration from a database.
// @Tags webhook
// @Produce json
// @Param database_id path string true "Database ID"
// @Param webhookID path string true "Webhook ID"
// @Success 200 {object} utils.MessageResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id or webhookID"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or webhook not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/webhook/{webhookID} [delete]
func (h *WebhookHandler) DeleteWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	whID, ok := utils.ParseULIDParam(w, r, "webhookID")
	if !ok {
		return
	}

	existing, err := h.Repo.GetDatabaseWebhook(ctx, dbID, whID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Webhook or database not found.", "", "Failed to retrieve webhook")
		return
	}

	if err := h.Repo.DeleteDatabaseWebhook(ctx, dbID, whID); err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Webhook or database not found.", "", "Failed to delete webhook")
		return
	}

	if h.Dispatcher != nil {
		h.Dispatcher.ClearRuntimeStatus(whID)
	}

	h.logAudit(r, "database.webhook_delete", fmt.Sprintf("%s:%s", dbID.String(), whID.String()), map[string]any{
		"database_id": dbID.String(),
		"name":        existing.Name,
	})

	utils.RespondWithJSON(w, http.StatusOK, utils.MessageResponse{
		Message: fmt.Sprintf("Webhook '%s' (ID: %s) was successfully deleted from database '%s'.", existing.Name, whID.String(), dbID.String()),
	})
}

// @Summary Test a database webhook
// @Description Synchronously sends a synthetic webhook.test event to the configured receiver URL.
// @Tags webhook
// @Produce json
// @Param database_id path string true "Database ID"
// @Param webhookID path string true "Webhook ID"
// @Success 200 {object} WebhookTestResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid IDs or URL blocked by allowed_hosts"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or webhook not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Webhooks globally disabled"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/webhook/{webhookID}/test [post]
func (h *WebhookHandler) TestWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	whID, ok := utils.ParseULIDParam(w, r, "webhookID")
	if !ok {
		return
	}
	if !h.isEnabled() || h.Dispatcher == nil {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Webhooks are globally disabled (webhooks.allowed_hosts is empty).")
		return
	}

	wh, err := h.Repo.GetDatabaseWebhook(ctx, dbID, whID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Webhook or database not found.", "", "Failed to retrieve webhook")
		return
	}

	if err := h.validateURL(wh.URL); err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	result, err := h.Dispatcher.SendTest(ctx, wh)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	h.logAudit(r, "database.webhook_test", fmt.Sprintf("%s:%s", dbID.String(), whID.String()), map[string]any{
		"database_id": dbID.String(),
		"name":        wh.Name,
		"success":     result.Success,
		"status_code": result.StatusCode,
	})

	utils.RespondWithJSON(w, http.StatusOK, result)
}
