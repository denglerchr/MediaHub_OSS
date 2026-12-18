package repository

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"mediahub_oss/internal/shared/customerrors"
)

// WebhookEventMask stores subscribed webhook events as an integer bitmask
// in database_webhooks.events while HTTP endpoints exchange string names.
type WebhookEventMask uint32

const (
	WebhookEventEntryReady   WebhookEventMask = 1 << 0 // 1: "entry.ready"
	WebhookEventEntryUpdated WebhookEventMask = 1 << 1 // 2: "entry.updated"
	WebhookEventEntryFailed  WebhookEventMask = 1 << 2 // 4: "entry.failed"

	WebhookEventNameReady   = "entry.ready"
	WebhookEventNameUpdated = "entry.updated"
	WebhookEventNameFailed  = "entry.failed"
	WebhookEventNameTest    = "webhook.test"
)

// HasEvent reports whether all bits in bit are set on the mask.
func (m WebhookEventMask) HasEvent(bit WebhookEventMask) bool {
	return bit != 0 && (m&bit) == bit
}

// ParseWebhookEvents validates and converts HTTP event names into a WebhookEventMask.
// Rejects empty lists, unknown events, duplicates, and synthetic "webhook.test".
func ParseWebhookEvents(names []string) (WebhookEventMask, error) {
	if len(names) == 0 {
		return 0, fmt.Errorf("events list must not be empty")
	}
	var mask WebhookEventMask
	for _, name := range names {
		var bit WebhookEventMask
		switch name {
		case WebhookEventNameReady:
			bit = WebhookEventEntryReady
		case WebhookEventNameUpdated:
			bit = WebhookEventEntryUpdated
		case WebhookEventNameFailed:
			bit = WebhookEventEntryFailed
		default:
			return 0, fmt.Errorf("unsupported webhook event %q", name)
		}
		if mask.HasEvent(bit) {
			return 0, fmt.Errorf("duplicate webhook event %q", name)
		}
		mask |= bit
	}
	return mask, nil
}

// FormatWebhookEvents converts a WebhookEventMask into deterministic HTTP event names.
func FormatWebhookEvents(mask WebhookEventMask) []string {
	out := make([]string, 0, 3)
	if mask.HasEvent(WebhookEventEntryReady) {
		out = append(out, WebhookEventNameReady)
	}
	if mask.HasEvent(WebhookEventEntryUpdated) {
		out = append(out, WebhookEventNameUpdated)
	}
	if mask.HasEvent(WebhookEventEntryFailed) {
		out = append(out, WebhookEventNameFailed)
	}
	return out
}

// DatabaseWebhook represents a configured outbound webhook in database_webhooks.
type DatabaseWebhook struct {
	ID         ULID
	DatabaseID ULID
	Name       string
	URL        string
	Events     WebhookEventMask
	Headers    map[string]string
	Filter     *FilterGroup
	Enabled    bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// SyncOutStatus represents the state of an entry in entries_sync_out.
type SyncOutStatus string

const (
	SyncStatusPending    SyncOutStatus = "pending"
	SyncStatusInProgress SyncOutStatus = "in_progress"
	SyncStatusSynced     SyncOutStatus = "synced"
	SyncStatusFailed     SyncOutStatus = "failed"
)

// IsValidSyncOutStatus reports whether s is a valid entries_sync_out status.
func IsValidSyncOutStatus(s SyncOutStatus) bool {
	switch s {
	case SyncStatusPending, SyncStatusInProgress, SyncStatusSynced, SyncStatusFailed:
		return true
	default:
		return false
	}
}

// IsUnsynced reports whether s represents an entry that has not yet completed upload to Central.
func (s SyncOutStatus) IsUnsynced() bool {
	return s == SyncStatusPending || s == SyncStatusInProgress || s == SyncStatusFailed
}

// FormatAPIKeyHint masks a secret API key into a non-sensitive display hint.
func FormatAPIKeyHint(key string) string {
	trimmed := strings.TrimSpace(key)
	if len(trimmed) >= 12 && strings.HasPrefix(trimmed, "srv_") {
		return "srv_..." + trimmed[len(trimmed)-4:]
	}
	if len(trimmed) > 8 {
		return trimmed[:4] + "..." + trimmed[len(trimmed)-4:]
	}
	if len(trimmed) == 0 {
		return ""
	}
	return "***"
}

// ValidateStaticFields validates static custom-field overrides on a sync rule.
// Each key must have no leading/trailing whitespace, be 1..64 characters, and not collide
// with reserved standard/media field names; each value must be nil, a finite scalar, or a Coordinate.
func ValidateStaticFields(fields map[string]any) error {
	for k, v := range fields {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" || trimmed != k || len(k) > 64 {
			return fmt.Errorf("%w: static_fields key %q must be 1..64 characters without leading or trailing whitespace", customerrors.ErrValidation, k)
		}
		if IsReservedCustomFieldName(k) {
			return fmt.Errorf("%w: static_fields key %q is a reserved standard or media field name", customerrors.ErrValidation, k)
		}
		if v == nil {
			continue
		}
		switch val := v.(type) {
		case string, bool, int, int32, int64:
		case float64:
			if math.IsNaN(val) || math.IsInf(val, 0) {
				return fmt.Errorf("%w: static_fields[%q] must be a finite number", customerrors.ErrValidation, k)
			}
		case json.Number:
			f, err := val.Float64()
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return fmt.Errorf("%w: static_fields[%q] must be a finite number", customerrors.ErrValidation, k)
			}
		default:
			if _, err := ParseCoordinate(v); err != nil {
				return fmt.Errorf("%w: static_fields[%q] must be a scalar or coordinate object", customerrors.ErrValidation, k)
			}
		}
	}
	return nil
}

// DatabaseSync represents an Edge -> Central synchronization rule in database_syncs.
type DatabaseSync struct {
	ID               ULID
	DatabaseID       ULID
	Name             string
	RemoteURL        string
	RemoteDatabaseID ULID
	APIKey           string
	APIKeyHint       string
	Filter           *FilterGroup
	StaticFields     map[string]any
	Enabled          bool
	SyncCursorID     int64
	LastError        string
	LastErrorAt      time.Time
	LastSyncedAt     time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// SyncQueueStats summarizes counts per status in entries_sync_out for a sync rule.
type SyncQueueStats struct {
	PendingCount    uint64
	InProgressCount uint64
	SyncedCount     uint64
	FailedCount     uint64
}

// NoEntryID is the sentinel value representing an unset/absent auto-increment entry ID.
// Valid SQL auto-increment entry IDs are always positive (>= 1).
const NoEntryID int64 = 0

// SyncOutEntry represents one row in entries_sync_out.
type SyncOutEntry struct {
	SyncID          ULID
	LocalEntryID    int64
	RemoteEntryID   int64 // NoEntryID (0) when not yet created on Central
	RemoteCreatedAt time.Time
	Status          SyncOutStatus
	Attempts        int
	NextRetryAt     time.Time
	LastError       string
}

// SyncOutQueryOptions parameterizes paginated inspection of entries_sync_out.
type SyncOutQueryOptions struct {
	Status SyncOutStatus // "" when unfiltered
	Limit  int
	Offset int
}

// SyncScanResult reports how many entries were queued by one bounded AdvanceSyncCursor scan.
type SyncScanResult struct {
	QueuedCount int
	NewCursorID int64
	HasMore     bool
}

// IdempotencyClaimResult describes the outcome of ClaimIdempotencyKey.
type IdempotencyClaimResult struct {
	Claimed  bool  // True when this request inserted a fresh in-flight placeholder (entry_id IS NULL).
	InFlight bool  // True when another request currently owns an in-flight placeholder (entry_id IS NULL).
	EntryID  int64 // Populated when Claimed == false && InFlight == false (replayed entry).
}

// OutboundRecoveryReport summarizes Phase 3 reconciliation on entries_sync_out and entries_idempotency.
type OutboundRecoveryReport struct {
	OrphanedSyncRowsRemoved   int
	UnsyncedSyncOrphansLogged int
	StuckInProgressReset      int
	OrphanedIdempotencyRows   int
	StalePlaceholdersRemoved  int
}
