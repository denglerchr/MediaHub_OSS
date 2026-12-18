package webhookhandler

import (
	"encoding/json"
	"log/slog"

	"mediahub_oss/internal/httpserver/utils"
	"mediahub_oss/internal/logging/audit"
	"mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/webhooks"
)

// WebhookHandler serves database-level webhook management endpoints.
type WebhookHandler struct {
	Logger     *slog.Logger
	Auditor    audit.AuditLogger
	Repo       repository.Repository
	HostPolicy *outbound.HostPolicy
	Dispatcher *webhooks.Dispatcher
}

// WebhookCreatePayload defines the JSON body for POST /api/database/{database_id}/webhook.
type WebhookCreatePayload struct {
	Name    string                  `json:"name"`
	URL     string                  `json:"url"`
	Events  []string                `json:"events,omitempty"`
	Headers map[string]string       `json:"headers,omitempty"`
	Filter  *repository.FilterGroup `json:"filter,omitempty"`
	Enabled *bool                   `json:"enabled,omitempty"`
}

// WebhookPatchPayload defines the JSON body for PATCH /api/database/{database_id}/webhook/{webhookID}.
type WebhookPatchPayload struct {
	Name    *string                 `json:"name,omitempty"`
	URL     *string                 `json:"url,omitempty"`
	Events  []string                `json:"events,omitempty"`
	Headers utils.OptionalStringMap `json:"headers" swaggertype:"object"`
	Filter  utils.OptionalFilter    `json:"filter" swaggertype:"object"`
	Enabled *bool                   `json:"enabled,omitempty"`

	eventsSet bool
}

// UnmarshalJSON tracks whether "events" was explicitly provided (including null)
// while keeping Events typed as []string for OpenAPI schema generation.
func (p *WebhookPatchPayload) UnmarshalJSON(data []byte) error {
	var raw struct {
		Name    *string                   `json:"name,omitempty"`
		URL     *string                   `json:"url,omitempty"`
		Events  utils.OptionalStringSlice `json:"events"`
		Headers utils.OptionalStringMap   `json:"headers"`
		Filter  utils.OptionalFilter      `json:"filter"`
		Enabled *bool                     `json:"enabled,omitempty"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Name = raw.Name
	p.URL = raw.URL
	p.Events = raw.Events.Value
	p.eventsSet = raw.Events.Set
	p.Headers = raw.Headers
	p.Filter = raw.Filter
	p.Enabled = raw.Enabled
	return nil
}

// WebhookResponse represents a configured webhook plus per-instance runtime status.
type WebhookResponse struct {
	ID              string                  `json:"id"`
	DatabaseID      string                  `json:"database_id"`
	Name            string                  `json:"name"`
	URL             string                  `json:"url"`
	Events          []string                `json:"events"`
	Headers         map[string]string       `json:"headers"`
	Filter          *repository.FilterGroup `json:"filter"`
	Enabled         bool              `json:"enabled"`
	LastStatusCode  int               `json:"last_status_code"`
	LastError       string            `json:"last_error"`
	LastErrorAt     *int64            `json:"last_error_at"`
	LastTriggeredAt int64             `json:"last_triggered_at"`
	CreatedAt       int64             `json:"created_at"`
	UpdatedAt       int64             `json:"updated_at"`
}

// WebhookTestResponse mirrors webhooks.TestResult for Swagger/API responses.
type WebhookTestResponse = webhooks.TestResult
