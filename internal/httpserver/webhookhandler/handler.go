package webhookhandler

import (
	"fmt"
	"net/http"

	"mediahub_oss/internal/httpserver/utils"
)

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
	if _, ok := utils.GetDatabaseForRule(ctx, w, h.Repo, h.Logger, dbID); !ok {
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
	dbID, whID, ok := utils.ParseRuleIDs(w, r, "webhookID")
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
	dbID, whID, ok := utils.ParseRuleIDs(w, r, "webhookID")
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

	h.Dispatcher.ClearRuntimeStatus(whID)

	utils.LogRuleAudit(h.Auditor, r, "database.webhook_delete", dbID, whID, map[string]any{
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
	dbID, whID, ok := utils.ParseRuleIDs(w, r, "webhookID")
	if !ok {
		return
	}
	if !h.requireEnabled(w) {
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

	utils.LogRuleAudit(h.Auditor, r, "database.webhook_test", dbID, whID, map[string]any{
		"database_id": dbID.String(),
		"name":        wh.Name,
		"success":     result.Success,
		"status_code": result.StatusCode,
	})

	utils.RespondWithJSON(w, http.StatusOK, result)
}
