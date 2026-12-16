package repository

import (
	"mediahub_oss/internal/shared/ulid"
	"time"
)

// ULID aliases the validated 16-byte ulid.ULID type so repository models and
// storage providers share the exact same compile-time validated identifier type.
type ULID = ulid.ULID

type Database struct {
	ID           ULID
	Name         string
	ContentType  string
	NMaxQueued   int
	Config       DatabaseConfig
	Housekeeping DatabaseHK
	CustomFields []CustomFieldDef
	Stats        DatabaseStats
}

type DatabaseConfig struct {
	CreatePreview  bool
	AutoConversion string
}

// Struct for housekeeping settings
type DatabaseHK struct {
	Interval  time.Duration
	DiskSpace uint64
	MaxAge    time.Duration
	LastHkRun time.Time // timestamp of the last housekeeping run, used to determine when the next run should occur
}

type DatabaseStats struct {
	EntryCount          uint64
	TotalDiskSpaceBytes uint64
	QueuedCount         uint64
}

// CustomFieldDef defines a custom metadata field for a database.
type CustomFieldDef struct {
	ID        int
	Name      string
	Type      CustomFieldType
	IsIndexed bool
}

type Entry struct {
	ID           int64
	FileName     string
	Size         uint64
	PreviewSize  uint64
	Timestamp    time.Time // The zero value (time.Time{}) indicates a missing timestamp
	CreatedAt    time.Time
	UpdatedAt    time.Time
	MimeType     string
	Status       EntryStatus    // "processing" 0x01 or "ready" 0x00 for now
	MediaFields  map[string]any // contains fields that are related to the filetype, e.g., image size
	CustomFields map[string]any
}

type User struct {
	ID           ULID
	Username     string
	IsAdmin      bool
	PasswordHash string
	AccountType  AccountType
}

type APIKey struct {
	ID         ULID
	UserID     ULID
	Name       string
	KeyHash    string
	KeyHint    string
	Scope      AccessGrant
	CreatedAt  time.Time
	ExpiresAt  time.Time // Uses time.Time{} for infinity / no expiry
	LastUsedAt time.Time // Uses time.Time{} for never used
}

// defines a role that a user has in a specific database (CanView, CanCreate, CanEdit, CanDelete)
type UserPermissions struct {
	UserID     ULID
	DatabaseID ULID
	Roles      AccessGrant
}

// Pagination controls the subset of results returned.
type Pagination struct {
	Offset int
	Limit  int
}

// SearchRequest defines the complex, nested filter criteria for database queries.
type SearchRequest struct {
	Filter     *FilterGroup
	Sort       *SortCriteria
	Pagination Pagination
}

// FilterGroup allows chaining multiple conditions together.
type FilterGroup struct {
	Operator   string      // e.g., "and", "or"
	Conditions []Condition // The individual rules
}

// Condition represents a single query filter.
type Condition struct {
	Field    string
	Operator string // e.g., "=", ">", "<", "LIKE"
	Value    any    // 'any' allows for strings, numbers, or booleans
}

// SortCriteria defines how the results should be ordered.
type SortCriteria struct {
	Field     string
	Direction string // "asc" or "desc"
}

// returned upon deleting an entry from the database
type DeletedEntryMeta struct {
	ID                  int64
	Filesize            uint64
	PreviewSize         uint64
	UnsyncedSyncDeleted int // Number of unsynced (pending/in_progress/failed) entries_sync_out rows removed
}

// PreviewUpdateMode controls how UpdateEntryPreviewSize validates pre-existing preview state.
type PreviewUpdateMode uint8

const (
	PreviewUpdateUpsert     PreviewUpdateMode = iota // Create or replace regardless of prior preview_filesize
	PreviewUpdateCreateOnly                          // Succeed only if preview_filesize == 0 (else customerrors.ErrConflict)
	PreviewUpdateDeleteOnly                          // Succeed only if preview_filesize > 0 (else customerrors.ErrNotFound)
)

// PreviewState represents the current status and preview metadata of an entry.
type PreviewState struct {
	Status      EntryStatus
	PreviewSize uint64
	UpdatedAt   time.Time
}

type AuditLog struct {
	ID        int64     // created by the database upon writing
	Timestamp time.Time // timestamp created by the database upon writing
	Action    string
	Actor     string
	Resource  string
	Details   map[string]any
}
