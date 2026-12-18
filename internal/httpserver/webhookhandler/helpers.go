package webhookhandler

import (
	"fmt"
	"net/http"

	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/webhooks"
)

func (h *WebhookHandler) requireEnabled(w http.ResponseWriter) bool {
	if h.Dispatcher == nil || !h.Dispatcher.IsEnabled() {
		utils.RespondWithError(w, http.StatusServiceUnavailable, "Webhooks are globally disabled (webhooks.allowed_hosts is empty).")
		return false
	}
	return true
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
