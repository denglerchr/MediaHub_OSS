// The repository package implements the interface to communicate
// with the database (SQLite, PostgreSQL, in the future maybe MSSQL)
// Some standards:
// - timestamps are passed as time.Time and handled as Int64 representing millisecond precision unix epochs internally
// - the zero value (time.Time{}) is used to specify an undefined/missing timestamp
// - omitting a timestamp (by passing time.Time{}) can be used to have the server create a default timestamp entry
// - timestamps should use the server time, thus the client should avoid passing timestamps created using time.now()
// - the interface uses time.Duration instead of timestamps where possible to avoid passing client timestamp
package repository

import (
	"context"
	"fmt"
	"time"
)

type Repository interface {
	// General
	Close() error
	GetDBTime(ctx context.Context) (time.Time, error)

	// Database
	CreateDatabase(ctx context.Context, db Database) (Database, error)
	GetDatabase(ctx context.Context, dbID ULID) (Database, error)
	GetDatabases(ctx context.Context) ([]Database, error)
	GetDatabaseULIDsWithQueuedEntries(ctx context.Context) ([]ULID, error)
	// UpdateDatabase updates the configuration fields of a database. Denormalized
	// statistics (entry_count, total_disk_space_bytes, queued_count) are NOT
	// written by this method; use UpdateDatabaseStats for deliberate stat
	// reconciliation so concurrent entry operations cannot lose their deltas.
	UpdateDatabase(ctx context.Context, db Database) (Database, error)
	// UpdateDatabaseStats overwrites the denormalized statistics of a database.
	// It is intended for reconciliation tooling (e.g. 'mediahub recovery') only.
	UpdateDatabaseStats(ctx context.Context, dbID ULID, stats DatabaseStats) error
	DeleteDatabase(ctx context.Context, dbID ULID) error
	GetDatabaseStats(ctx context.Context, dbID ULID) (DatabaseStats, error)

	// Custom Fields
	AddCustomField(ctx context.Context, dbID ULID, field CustomFieldDef) (CustomFieldDef, error)
	UpdateCustomField(ctx context.Context, dbID ULID, fieldID int, name *string, isIndexed *bool) (CustomFieldDef, error)
	DeleteCustomField(ctx context.Context, dbID ULID, fieldID int) error
	GetCustomFields(ctx context.Context, dbID ULID) ([]CustomFieldDef, error)

	// Housekeeping
	HouseKeepingRequired(ctx context.Context) ([]Database, error)            // return all databases where the last housekeeping run was longer ago than the provided interval
	HouseKeepingWasCalled(ctx context.Context, dbID ULID) (time.Time, error) // set the LastHkRun to now (server timestamp), used by housekeeping to track when the last run was

	// Entry
	// Deleting or creating entries will also update the database statistics
	CreateEntry(ctx context.Context, db Database, entry Entry) (Entry, error)
	GetEntry(ctx context.Context, dbID ULID, id int64) (Entry, error)
	GetEntries(ctx context.Context, dbID ULID, opts QueryOptions) ([]Entry, error)
	// UpdateEntry updates the processing-owned fields of an entry (status, file
	// and preview size, mime type, file name, media fields) and maintains the
	// denormalized database statistics accordingly. It deliberately does NOT
	// write the user-editable metadata (timestamp, custom fields) so a background
	// processing update can never revert a concurrent metadata edit; use
	// UpdateEntryMetadata for those fields.
	UpdateEntry(ctx context.Context, dbID ULID, entry Entry) (Entry, error)
	// UpdateEntryMetadata updates only the user-editable metadata of an entry
	// (file name, timestamp, custom fields). It never touches the
	// processing-owned columns, so it is safe to use while a background worker
	// is still processing the entry.
	UpdateEntryMetadata(ctx context.Context, dbID ULID, entry Entry) (Entry, error)
	// EnqueueEntry atomically transitions an existing preliminary entry (created in
	// processing status) to EntryStatusQueued, updates its processing-owned fields
	// (filesize, preview_filesize, filename, mime_type, media fields), and increments
	// the database's queued_count — but only if queued_count is currently strictly
	// less than maxQueued. Returns customerrors.ErrUnavailable if maxQueued <= 0 or
	// the queue limit has been reached.
	EnqueueEntry(ctx context.Context, dbID ULID, entry Entry, maxQueued int) (Entry, error)
	UpdateEntriesStatus(ctx context.Context, dbID ULID, entryIDs []int64, status EntryStatus) error
	ClaimQueuedEntry(ctx context.Context, dbID ULID, entryID int64) (bool, error)
	CountEntriesByStatus(ctx context.Context, dbID ULID, status EntryStatus) (int64, error)
	// GetEntryPreviewState retrieves the current status, preview size, and updated timestamp of an entry.
	GetEntryPreviewState(ctx context.Context, dbID ULID, id int64) (PreviewState, error)
	// UpdateEntryPreviewSize atomically validates entry status and preview update mode,
	// updates preview_filesize and updated_at, and adjusts total_disk_space_bytes.
	UpdateEntryPreviewSize(ctx context.Context, dbID ULID, id int64, newPreviewSize uint64, mode PreviewUpdateMode) (state PreviewState, oldPreviewSize uint64, err error)
	DeleteEntry(ctx context.Context, dbID ULID, id int64) (DeletedEntryMeta, error)
	DeleteEntries(ctx context.Context, dbID ULID, entryIDs []int64) ([]DeletedEntryMeta, error)
	SearchEntries(ctx context.Context, dbID ULID, req SearchRequest, customFields []CustomFieldDef) ([]Entry, error)

	// User
	CreateUser(ctx context.Context, user User) (User, error)
	CountAdminUsers(ctx context.Context) (int64, error)
	DeleteUser(ctx context.Context, id ULID) error
	UpdateUser(ctx context.Context, user User) (User, error)
	GetUsers(ctx context.Context, accountType *AccountType) ([]User, error)
	GetUserByID(ctx context.Context, id ULID) (User, error)
	GetUserByUsername(ctx context.Context, username string) (User, error)
	SetUserPermissions(ctx context.Context, permissions UserPermissions) error // create or update or delete (in case of empty Roles)
	GetAllUserPermissions(ctx context.Context, userID ULID) ([]UserPermissions, error)

	// OIDC
	GetUserByOIDCIdentity(ctx context.Context, issuer, subject string) (User, error)
	CreateOIDCUser(ctx context.Context, params CreateOIDCUserParams) (User, error)

	// Token
	StoreRefreshToken(ctx context.Context, userID ULID, tokenHash string, validDuration time.Duration) error // TODO adapt implementations
	ValidateRefreshToken(ctx context.Context, tokenHash string) (ULID, error)
	ConsumeRefreshToken(ctx context.Context, tokenHash string) (ULID, error)
	DeleteRefreshToken(ctx context.Context, tokenHash string) error
	DeleteExpiredRefreshTokens(ctx context.Context) (int64, error)
	DeleteAllRefreshTokensForUser(ctx context.Context, userID ULID) error

	// API Key
	CreateAPIKey(ctx context.Context, apiKey APIKey) (APIKey, error)
	GetAPIKeyByID(ctx context.Context, id ULID) (APIKey, error)
	GetAPIKeyWithOwnerByHash(ctx context.Context, keyHash string) (APIKey, User, error)
	GetAPIKeysByUserID(ctx context.Context, userID ULID) ([]APIKey, error)
	GetAllAPIKeys(ctx context.Context) ([]APIKey, error)
	UpdateAPIKey(ctx context.Context, apiKey APIKey) (APIKey, error)
	DeleteAPIKey(ctx context.Context, id ULID) error
	DeleteExpiredAPIKeys(ctx context.Context) (int64, error)
	UpdateAPIKeyLastUsed(ctx context.Context, id ULID, lastUsed time.Duration) error // duration is elapsed time since usage. TIme is calculated on the server side to avoid client time sync issues.

	// Share Links
	CreateDatabaseShareLink(ctx context.Context, link DatabaseShareLink) (DatabaseShareLink, error)
	GetDatabaseShareLink(ctx context.Context, dbID, shareID ULID) (DatabaseShareLink, error)
	GetDatabaseShareLinkByToken(ctx context.Context, token string) (DatabaseShareLink, error)
	ListDatabaseShareLinks(ctx context.Context, dbID ULID) ([]DatabaseShareLink, error)
	UpdateDatabaseShareLink(ctx context.Context, link DatabaseShareLink) (DatabaseShareLink, error)
	DeleteDatabaseShareLink(ctx context.Context, dbID, shareID ULID) error
	DeleteExpiredDatabaseShareLinks(ctx context.Context) (int64, error)
	UpdateDatabaseShareLinkLastUsed(ctx context.Context, id ULID, lastUsed time.Duration) error

	// Logging
	LogAudit(ctx context.Context, log AuditLog) error
	GetLogs(ctx context.Context, opts QueryOptions) ([]AuditLog, error)
	DeleteLogs(ctx context.Context, maxAge time.Duration) error // delete all logs where the timestamp (checked again server time) is too old // TODO adapt implementations

	// Distributed Locking
	AcquireLock(ctx context.Context, lockName string, ownerID string, ttl time.Duration) (bool, error)
	ReleaseLock(ctx context.Context, lockName string, ownerID string) (bool, error)

	// Migration
	GetMigrationVersion(ctx context.Context) (int, error) // integer is 1000*major version + minor version
	MigrateUp(ctx context.Context) error
	MigrateDown(ctx context.Context) error

	// Webhooks
	CreateDatabaseWebhook(ctx context.Context, wh DatabaseWebhook) (DatabaseWebhook, error)
	GetDatabaseWebhook(ctx context.Context, dbID, webhookID ULID) (DatabaseWebhook, error)
	ListDatabaseWebhooks(ctx context.Context, dbID ULID) ([]DatabaseWebhook, error)
	UpdateDatabaseWebhook(ctx context.Context, wh DatabaseWebhook) (DatabaseWebhook, error)
	DeleteDatabaseWebhook(ctx context.Context, dbID, webhookID ULID) error

	// Sync Rules & Outbound Queue
	CreateDatabaseSync(ctx context.Context, s DatabaseSync) (DatabaseSync, error)
	GetDatabaseSync(ctx context.Context, dbID, syncID ULID) (DatabaseSync, error)
	ListDatabaseSyncs(ctx context.Context, dbID ULID) ([]DatabaseSync, error)
	ListAllEnabledSyncs(ctx context.Context) ([]DatabaseSync, error)
	UpdateDatabaseSync(ctx context.Context, s DatabaseSync) (DatabaseSync, error)
	DeleteDatabaseSync(ctx context.Context, dbID, syncID ULID) error
	GetSyncQueueStats(ctx context.Context, syncID ULID) (SyncQueueStats, error)
	EnqueueSyncEntry(ctx context.Context, syncID ULID, localEntryID int64) error
	ClaimNextSyncEntry(ctx context.Context, syncID ULID) (SyncOutEntry, bool, error)
	MarkSyncEntrySynced(ctx context.Context, syncID ULID, localEntryID, remoteEntryID int64, remoteCreatedAt time.Time) error
	MarkSyncEntryFailed(ctx context.Context, syncID ULID, localEntryID int64, attempts int, nextRetryAt time.Time, lastError string) error
	DeleteSyncOutEntry(ctx context.Context, syncID ULID, localEntryID int64) (bool, error)
	ListSyncOutEntries(ctx context.Context, syncID ULID, opts SyncOutQueryOptions) ([]SyncOutEntry, error)
	GetMaxEntryID(ctx context.Context, dbID ULID) (int64, error)
	ResetSyncCursor(ctx context.Context, dbID, syncID ULID, cursorID int64, retryFailed bool) (int, error)
	AdvanceSyncCursor(ctx context.Context, sync DatabaseSync, customFields []CustomFieldDef, windowSize int64, batchLimit int) (SyncScanResult, error)

	// Inbound Idempotency
	ClaimIdempotencyKey(ctx context.Context, dbID ULID, key string) (IdempotencyClaimResult, error)
	BindIdempotencyKey(ctx context.Context, dbID ULID, key string, entryID int64) error
	ReleaseIdempotencyKey(ctx context.Context, dbID ULID, key string, expectedEntryID int64) error

	// Outbound Table Reconciliation (Recovery Phase 3)
	ReconcileOutboundTables(ctx context.Context, dryRun bool) (OutboundRecoveryReport, error)
}

// FormatVersion converts the packed integer (e.g., 2001) into a readable string (e.g., "2.1")
func FormatVersion(v int) string {
	major := v / 1000
	minor := v % 1000
	return fmt.Sprintf("%d.%d", major, minor)
}
