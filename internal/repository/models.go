package repository

import (
	"fmt"
	"mediahub_oss/internal/shared/customerrors"
	"mediahub_oss/internal/shared/ulid"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxDatabaseNameLength is the maximum number of Unicode characters allowed in a database display name.
const MaxDatabaseNameLength = 64

// ValidateDatabaseName checks that a database display name is valid UTF-8, non-blank,
// at most MaxDatabaseNameLength runes long, and free of control characters.
func ValidateDatabaseName(name string) error {
	if !utf8.ValidString(name) {
		return fmt.Errorf("%w: database name must be valid UTF-8", customerrors.ErrInvalidName)
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: database name cannot be empty", customerrors.ErrInvalidName)
	}
	if utf8.RuneCountInString(name) > MaxDatabaseNameLength {
		return fmt.Errorf("%w: database name cannot exceed %d characters", customerrors.ErrInvalidName, MaxDatabaseNameLength)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: database name must not contain control characters", customerrors.ErrInvalidName)
		}
	}
	return nil
}

// ULID aliases the validated 16-byte ulid.ULID type so repository models and
// storage providers share the exact same compile-time validated identifier type.
type ULID = ulid.ULID

type Database struct {
	ID           ULID
	Name         string
	NMaxQueued   int
	Config       DatabaseConfig
	Housekeeping DatabaseHK
	CustomFields []CustomFieldDef
	Stats        DatabaseStats
}

// MediaTypeConfig holds per-media-type settings for image, audio, and video entries.
type MediaTypeConfig struct {
	Allowed        bool   `json:"allowed"`
	CreatePreview  bool   `json:"create_preview"`
	AutoConversion string `json:"auto_conversion"`
}

// GenericMediaConfig holds per-media-type settings for generic entries.
type GenericMediaConfig struct {
	Allowed bool `json:"allowed"`
}

// DatabaseConfig holds the per-media-type ingestion, preview, and conversion configuration.
type DatabaseConfig struct {
	Image   MediaTypeConfig    `json:"image"`
	Audio   MediaTypeConfig    `json:"audio"`
	Video   MediaTypeConfig    `json:"video"`
	Generic GenericMediaConfig `json:"generic"`
}

// DefaultDatabaseConfig returns the default v4.0 configuration where all media types
// are allowed, automatic previews are enabled for media types, and auto-conversion is disabled.
func DefaultDatabaseConfig() DatabaseConfig {
	return DatabaseConfig{
		Image:   MediaTypeConfig{Allowed: true, CreatePreview: true},
		Audio:   MediaTypeConfig{Allowed: true, CreatePreview: true},
		Video:   MediaTypeConfig{Allowed: true, CreatePreview: true},
		Generic: GenericMediaConfig{Allowed: true},
	}
}

// IsAllowed reports whether creating or importing entries of mt is allowed.
func (c DatabaseConfig) IsAllowed(mt MediaType) bool {
	return c.TypeConfig(mt).Allowed
}

// PreviewEnabled reports whether automatic preview generation is enabled for mt.
func (c DatabaseConfig) PreviewEnabled(mt MediaType) bool {
	return c.TypeConfig(mt).CreatePreview
}

// AutoConversionFor returns the configured target MIME type for mt (empty if disabled).
func (c DatabaseConfig) AutoConversionFor(mt MediaType) string {
	return c.TypeConfig(mt).AutoConversion
}

// TypeConfig returns the effective MediaTypeConfig for mt.
func (c DatabaseConfig) TypeConfig(mt MediaType) MediaTypeConfig {
	switch mt {
	case MediaTypeImage:
		return c.Image
	case MediaTypeAudio:
		return c.Audio
	case MediaTypeVideo:
		return c.Video
	case MediaTypeGeneric:
		return MediaTypeConfig{Allowed: c.Generic.Allowed}
	default:
		return MediaTypeConfig{}
	}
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
	MediaType    MediaType
	Status       EntryStatus // "processing" 0x01 or "ready" 0x00 for now
	MediaFields  MediaFields // typed, nullable media metadata fields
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

// FilterGroup allows chaining multiple conditions and nested sub-groups together.
type FilterGroup struct {
	Operator   string        `json:"operator,omitempty"`   // e.g., "and", "or"
	Conditions []Condition   `json:"conditions,omitempty"` // The individual rules
	Groups     []FilterGroup `json:"groups,omitempty"`     // Optional nested sub-groups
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

const (
	// ShareLinkPrefix identifies public read-only database share link tokens on the wire.
	ShareLinkPrefix = "shr_"
	// ShareLinkSecretBytes is the number of random bytes encoded into the 64-char hex secret.
	ShareLinkSecretBytes = 32
	// ShareLinkTokenLen is the exact wire length of a share link token ("shr_" + 64 hex chars).
	ShareLinkTokenLen = len(ShareLinkPrefix) + ShareLinkSecretBytes*2
)

// DatabaseShareLink represents a single-database public read-only share link.
type DatabaseShareLink struct {
	ID         ULID
	DatabaseID ULID
	Name       string
	Token      string // 64 lowercase hex chars (without "shr_" prefix)
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time
}

type AuditLog struct {
	ID        int64     // created by the database upon writing
	Timestamp time.Time // timestamp created by the database upon writing
	Action    string
	Actor     string
	Resource  string
	Details   map[string]any
}
