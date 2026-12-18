package webhooks

import (
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared"
	"mediahub_oss/internal/shared/outbound"
)

const (
	defaultMaxAttempts = 3
	defaultBaseBackoff = 500 * time.Millisecond
	defaultMaxBackoff  = 10 * time.Second
)

// Config configures the in-memory webhook Dispatcher worker pool.
type Config struct {
	HostPolicy     *outbound.HostPolicy
	Timeout        time.Duration
	MaxConcurrency int
	QueueSize      int
	BaseBackoff    time.Duration // optional override for testing
	MaxBackoff     time.Duration // optional override for testing
}

// RuntimeStatus captures lightweight per-instance delivery diagnostics for one webhook.
// LastErrorAt uses 0 as the sentinel for "no error recorded".
type RuntimeStatus struct {
	LastStatusCode  int
	LastError       string
	LastErrorAt     int64
	LastTriggeredAt int64
}

// TestResult captures the synchronous outcome of POST .../webhook/{webhookID}/test.
type TestResult struct {
	Success    bool   `json:"success"`
	StatusCode int    `json:"status_code"`
	LatencyMs  int64  `json:"latency_ms"`
	DeliveryID string `json:"delivery_id"`
	Error      string `json:"error"`
}

// EntryPayload matches the metadata-only JSON shape of EntryResponse inside webhook payloads.
type EntryPayload struct {
	DatabaseID   string           `json:"database_id"`
	ID           int64            `json:"id"`
	Timestamp    int64            `json:"timestamp"`
	CreatedAt    int64            `json:"created_at"`
	UpdatedAt    int64            `json:"updated_at"`
	Filesize     uint64           `json:"filesize"`
	PreviewSize  uint64           `json:"preview_filesize"`
	MediaType    string           `json:"media_type"`
	MimeType     string           `json:"mime_type"`
	FileName     string           `json:"filename"`
	Status       string           `json:"status"`
	MediaFields  repo.MediaFields `json:"media_fields"`
	CustomFields map[string]any   `json:"custom_fields"`
}

// Payload represents the outbound webhook JSON request body.
type Payload struct {
	Event      string       `json:"event"`
	DeliveryID string       `json:"delivery_id"`
	Timestamp  int64        `json:"timestamp"`
	DatabaseID string       `json:"database_id"`
	Entry      EntryPayload `json:"entry"`
}

type webhookJob struct {
	webhook    repo.DatabaseWebhook
	deliveryID string
	eventName  string
	databaseID string
	entry      EntryPayload
}

func entryToPayload(dbID repo.ULID, entry repo.Entry) EntryPayload {
	ts := shared.MissingTimestamp
	if !entry.Timestamp.IsZero() {
		ts = entry.Timestamp.UnixMilli()
	}
	var createdAt int64
	if !entry.CreatedAt.IsZero() {
		createdAt = entry.CreatedAt.UnixMilli()
	}
	var updatedAt int64
	if !entry.UpdatedAt.IsZero() {
		updatedAt = entry.UpdatedAt.UnixMilli()
	}
	customFields := entry.CustomFields
	if customFields == nil {
		customFields = map[string]any{}
	}

	return EntryPayload{
		DatabaseID:   dbID.String(),
		ID:           entry.ID,
		Timestamp:    ts,
		CreatedAt:    createdAt,
		UpdatedAt:    updatedAt,
		Filesize:     entry.Size,
		PreviewSize:  entry.PreviewSize,
		MediaType:    entry.MediaType.String(),
		MimeType:     entry.MimeType,
		FileName:     entry.FileName,
		Status:       repo.GetEntryStatusString(entry.Status),
		MediaFields:  entry.MediaFields,
		CustomFields: customFields,
	}
}
