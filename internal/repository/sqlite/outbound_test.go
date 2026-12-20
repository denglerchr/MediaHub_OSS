package sqlite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
	"mediahub_oss/internal/shared/customerrors"
	"mediahub_oss/internal/shared/ulid"
)

func setupMigratedSQLiteRepo(t *testing.T) *sqlite.SQLiteRepository {
	t.Helper()
	r, err := sqlite.NewRepository(":memory:")
	if err != nil {
		t.Fatalf("failed to create sqlite repo: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp failed: %v", err)
	}
	return r
}

func TestOutboundWebhooksCRUDAndCascade(t *testing.T) {
	ctx := context.Background()
	r := setupMigratedSQLiteRepo(t)

	db, err := r.CreateDatabase(ctx, repo.Database{Name: "wh_db", Config: repo.DefaultDatabaseConfig()})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}

	whID := ulid.New()
	created, err := r.CreateDatabaseWebhook(ctx, repo.DatabaseWebhook{
		ID:         whID,
		DatabaseID: db.ID,
		Name:       "Hook 1",
		URL:        "https://hooks.internal/a",
		Events:     repo.WebhookEventEntryReady | repo.WebhookEventEntryUpdated,
		Headers:    map[string]string{"X-Token": "abc"},
		Filter: &repo.FilterGroup{
			Operator:   "and",
			Conditions: []repo.Condition{{Field: "filesize", Operator: ">", Value: 10}},
		},
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseWebhook failed: %v", err)
	}
	if created.Headers["X-Token"] != "abc" || !created.Events.HasEvent(repo.WebhookEventEntryReady) {
		t.Fatalf("unexpected webhook created: %+v", created)
	}

	// Duplicate name in same DB -> ErrConflict
	if _, err := r.CreateDatabaseWebhook(ctx, repo.DatabaseWebhook{
		ID:         ulid.New(),
		DatabaseID: db.ID,
		Name:       "Hook 1",
		URL:        "https://hooks.internal/b",
		Events:     repo.WebhookEventEntryReady,
		Enabled:    true,
	}); !errors.Is(err, customerrors.ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate name, got: %v", err)
	}

	fetched, err := r.GetDatabaseWebhook(ctx, db.ID, whID)
	if err != nil || fetched.Name != "Hook 1" || fetched.Filter == nil {
		t.Fatalf("GetDatabaseWebhook failed: fetched=%+v err=%v", fetched, err)
	}

	list, err := r.ListDatabaseWebhooks(ctx, db.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListDatabaseWebhooks failed: len=%d err=%v", len(list), err)
	}

	fetched.Filter = nil
	fetched.Enabled = false
	fetched.Events = repo.WebhookEventEntryFailed
	updated, err := r.UpdateDatabaseWebhook(ctx, fetched)
	if err != nil || updated.Enabled || updated.Filter != nil || updated.Events != repo.WebhookEventEntryFailed {
		t.Fatalf("UpdateDatabaseWebhook failed: %+v err=%v", updated, err)
	}

	if err := r.DeleteDatabaseWebhook(ctx, db.ID, whID); err != nil {
		t.Fatalf("DeleteDatabaseWebhook failed: %v", err)
	}
	if _, err := r.GetDatabaseWebhook(ctx, db.ID, whID); !errors.Is(err, customerrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got: %v", err)
	}
}

func TestOutboundSyncQueueBackfillAndScopedDelete(t *testing.T) {
	ctx := context.Background()
	r := setupMigratedSQLiteRepo(t)

	db1, err := r.CreateDatabase(ctx, repo.Database{
		Name:   "edge_1",
		Config: repo.DefaultDatabaseConfig(),
		CustomFields: []repo.CustomFieldDef{
			{Name: "anomaly", Type: repo.CustomFieldTypeBoolean, IsIndexed: true},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabase 1 failed: %v", err)
	}
	db2, err := r.CreateDatabase(ctx, repo.Database{Name: "edge_2", Config: repo.DefaultDatabaseConfig()})
	if err != nil {
		t.Fatalf("CreateDatabase 2 failed: %v", err)
	}

	// Insert matching + non-matching ready entries in db1, and entry ID 1 in db2.
	imgMeta := repo.MediaFields{Width: 100, Height: 100}
	e1, err := r.CreateEntry(ctx, db1, repo.Entry{
		FileName: "a.jpg", Size: 100, MimeType: "image/jpeg", Status: repo.EntryStatusReady,
		MediaType:    repo.MediaTypeImage,
		Timestamp:    time.UnixMilli(1000),
		MediaFields:  imgMeta,
		CustomFields: map[string]any{"anomaly": true},
	})
	if err != nil {
		t.Fatalf("CreateEntry 1 failed: %v", err)
	}
	e2, err := r.CreateEntry(ctx, db1, repo.Entry{
		FileName: "b.jpg", Size: 100, MimeType: "image/jpeg", Status: repo.EntryStatusReady,
		MediaType:    repo.MediaTypeImage,
		Timestamp:    time.UnixMilli(2000),
		MediaFields:  imgMeta,
		CustomFields: map[string]any{"anomaly": false},
	})
	if err != nil {
		t.Fatalf("CreateEntry 2 failed: %v", err)
	}
	e3, err := r.CreateEntry(ctx, db1, repo.Entry{
		FileName: "c.jpg", Size: 100, MimeType: "image/jpeg", Status: repo.EntryStatusReady,
		MediaType:    repo.MediaTypeImage,
		Timestamp:    time.UnixMilli(3000),
		MediaFields:  imgMeta,
		CustomFields: map[string]any{"anomaly": true},
	})
	if err != nil {
		t.Fatalf("CreateEntry 3 failed: %v", err)
	}
	otherE1, err := r.CreateEntry(ctx, db2, repo.Entry{
		FileName: "other.jpg", Size: 50, MimeType: "image/jpeg", Status: repo.EntryStatusReady,
		MediaType:   repo.MediaTypeImage,
		MediaFields: imgMeta,
	})
	if err != nil {
		t.Fatalf("CreateEntry db2 failed: %v", err)
	}

	sync1 := repo.DatabaseSync{
		ID:               ulid.New(),
		DatabaseID:       db1.ID,
		Name:             "Central 1",
		RemoteURL:        "https://central.internal",
		RemoteDatabaseID: ulid.New(),
		APIKey:           "srv_secret1234",
		Filter: &repo.FilterGroup{
			Operator:   "and",
			Conditions: []repo.Condition{{Field: "anomaly", Operator: "=", Value: true}},
		},
		StaticFields: map[string]any{"site": "plant-1"},
		Enabled:      true,
		SyncCursorID: 0,
	}
	sync1, err = r.CreateDatabaseSync(ctx, sync1)
	if err != nil {
		t.Fatalf("CreateDatabaseSync 1 failed: %v", err)
	}
	max1, err := r.GetMaxEntryID(ctx, db1.ID)
	if err != nil || max1 != e3.ID {
		t.Fatalf("GetMaxEntryID expected %d, got %d err=%v", e3.ID, max1, err)
	}
	sync2, err := r.CreateDatabaseSync(ctx, repo.DatabaseSync{
		ID:               ulid.New(),
		DatabaseID:       db2.ID,
		Name:             "Central 2",
		RemoteURL:        "https://central.internal",
		RemoteDatabaseID: ulid.New(),
		APIKey:           "srv_secret5678",
		Enabled:          true,
		SyncCursorID:     otherE1.ID,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseSync 2 failed: %v", err)
	}
	if err := r.EnqueueSyncEntry(ctx, sync2.ID, otherE1.ID); err != nil {
		t.Fatalf("EnqueueSyncEntry db2 failed: %v", err)
	}

	// Bounded cursor scan with windowSize=1 must advance through e1, skip e2 (anomaly=false), and queue e3.
	scan1, err := r.AdvanceSyncCursor(ctx, sync1, db1.CustomFields, 1, 10)
	if err != nil {
		t.Fatalf("AdvanceSyncCursor 1 failed: %v", err)
	}
	if scan1.QueuedCount != 1 || scan1.NewCursorID != e1.ID || !scan1.HasMore {
		t.Fatalf("unexpected scan1 result: %+v", scan1)
	}

	// Second window scans e2 (does not match filter -> QueuedCount=0, cursor=e2.ID, HasMore=true).
	scan2, err := r.AdvanceSyncCursor(ctx, sync1, db1.CustomFields, 1, 10)
	if err != nil {
		t.Fatalf("AdvanceSyncCursor 2 failed: %v", err)
	}
	if scan2.QueuedCount != 0 || scan2.NewCursorID != e2.ID || !scan2.HasMore {
		t.Fatalf("unexpected scan2 result: %+v", scan2)
	}

	// Third window scans e3 -> queues e3, cursor=e3.ID, HasMore=false.
	scan3, err := r.AdvanceSyncCursor(ctx, sync1, db1.CustomFields, 5, 10)
	if err != nil {
		t.Fatalf("AdvanceSyncCursor 3 failed: %v", err)
	}
	if scan3.QueuedCount != 1 || scan3.NewCursorID != e3.ID || scan3.HasMore {
		t.Fatalf("unexpected scan3 result: %+v (e3 id=%d)", scan3, e3.ID)
	}

	// FIFO claim gets e1 first.
	claimed, ok, err := r.ClaimNextSyncEntry(ctx, sync1.ID)
	if err != nil || !ok || claimed.LocalEntryID != e1.ID || claimed.Status != repo.SyncStatusInProgress {
		t.Fatalf("ClaimNextSyncEntry failed: claimed=%+v ok=%v err=%v", claimed, ok, err)
	}

	// Deleting e1 from db1 cleans up sync1's in_progress row cleanly without touching sync2's otherE1 row (same integer ID 1)!
	delMeta, err := r.DeleteEntry(ctx, db1.ID, e1.ID)
	if err != nil {
		t.Fatalf("DeleteEntry failed: %v", err)
	}
	if delMeta.UnsyncedSyncDeleted != 1 {
		t.Fatalf("expected UnsyncedSyncDeleted=1, got %d", delMeta.UnsyncedSyncDeleted)
	}
	stats2, err := r.GetSyncQueueStats(ctx, sync2.ID)
	if err != nil || stats2.PendingCount != 1 {
		t.Fatalf("expected db2 sync2 pending row to remain untouched, got %+v err=%v", stats2, err)
	}

	// Fail then retry e3 via backfill?retry_failed=true and mark synced.
	claimed3, ok, err := r.ClaimNextSyncEntry(ctx, sync1.ID)
	if err != nil || !ok || claimed3.LocalEntryID != e3.ID {
		t.Fatalf("expected e3 claim, got %+v ok=%v err=%v", claimed3, ok, err)
	}
	if err := r.MarkSyncEntryFailed(ctx, sync1.ID, e3.ID, 1, time.Time{}, "permanent 400"); err != nil {
		t.Fatalf("MarkSyncEntryFailed failed: %v", err)
	}
	fetchedSync, err := r.GetDatabaseSync(ctx, db1.ID, sync1.ID)
	if err != nil || fetchedSync.LastError != "permanent 400" || fetchedSync.LastErrorAt.IsZero() {
		t.Fatalf("expected last_error and last_error_at populated, got %+v err=%v", fetchedSync, err)
	}

	// ResetSyncCursor with retryFailed=true resets cursor to 0 and resets e3 to pending;
	// subsequent AdvanceSyncCursor skips e3 because it is already in entries_sync_out (NOT EXISTS).
	retried, err := r.ResetSyncCursor(ctx, db1.ID, sync1.ID, 0, true)
	if err != nil || retried != 1 {
		t.Fatalf("expected 1 retried failed row, got retried=%d err=%v", retried, err)
	}
	fetchedSync2, err := r.GetDatabaseSync(ctx, db1.ID, sync1.ID)
	if err != nil || fetchedSync2.SyncCursorID != 0 {
		t.Fatalf("expected SyncCursorID=0 after ResetSyncCursor, got %+v err=%v", fetchedSync2, err)
	}
	rescan, err := r.AdvanceSyncCursor(ctx, sync1, db1.CustomFields, 100, 10)
	if err != nil || rescan.QueuedCount != 0 || rescan.NewCursorID != e3.ID || rescan.HasMore {
		t.Fatalf("expected rescan to skip already-tracked rows cleanly, got %+v err=%v", rescan, err)
	}
	claimed3b, ok, err := r.ClaimNextSyncEntry(ctx, sync1.ID)
	if err != nil || !ok || claimed3b.LocalEntryID != e3.ID {
		t.Fatalf("expected reclaimed e3, got %+v ok=%v err=%v", claimed3b, ok, err)
	}
	if err := r.MarkSyncEntrySynced(ctx, sync1.ID, e3.ID, 9001, time.Now()); err != nil {
		t.Fatalf("MarkSyncEntrySynced failed: %v", err)
	}
	stats1, err := r.GetSyncQueueStats(ctx, sync1.ID)
	if err != nil || stats1.SyncedCount != 1 || stats1.PendingCount != 0 {
		t.Fatalf("unexpected final stats1: %+v err=%v", stats1, err)
	}
}

func TestIdempotencyLifecycleAndRecovery(t *testing.T) {
	ctx := context.Background()
	r := setupMigratedSQLiteRepo(t)

	db, err := r.CreateDatabase(ctx, repo.Database{Name: "idem_db", Config: repo.DefaultDatabaseConfig()})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}

	// First claim wins placeholder
	res1, err := r.ClaimIdempotencyKey(ctx, db.ID, "sha256:abc")
	if err != nil || !res1.Claimed || res1.InFlight {
		t.Fatalf("expected fresh claim, got %+v err=%v", res1, err)
	}
	// Concurrent second caller sees InFlight
	res2, err := r.ClaimIdempotencyKey(ctx, db.ID, "sha256:abc")
	if err != nil || res2.Claimed || !res2.InFlight {
		t.Fatalf("expected InFlight=true, got %+v err=%v", res2, err)
	}

	entry, err := r.CreateEntry(ctx, db, repo.Entry{FileName: "data.bin", Size: 10, MimeType: "application/octet-stream", Status: repo.EntryStatusReady})
	if err != nil {
		t.Fatalf("CreateEntry failed: %v", err)
	}
	if err := r.BindIdempotencyKey(ctx, db.ID, "sha256:abc", entry.ID); err != nil {
		t.Fatalf("BindIdempotencyKey failed: %v", err)
	}

	// Subsequent caller sees bound EntryID
	res3, err := r.ClaimIdempotencyKey(ctx, db.ID, "sha256:abc")
	if err != nil || res3.Claimed || res3.InFlight || res3.EntryID != entry.ID {
		t.Fatalf("expected replay entry_id=%d, got %+v err=%v", entry.ID, res3, err)
	}

	// Inject stale placeholder, orphaned bound idempotency row, and orphaned/stuck sync rows, then run recovery dryRun & real.
	if _, err := r.ClaimIdempotencyKey(ctx, db.ID, "stale-inflight"); err != nil {
		t.Fatalf("claim stale-inflight failed: %v", err)
	}
	if _, err := r.ClaimIdempotencyKey(ctx, db.ID, "orphan-bound"); err != nil {
		t.Fatalf("claim orphan-bound failed: %v", err)
	}
	if err := r.BindIdempotencyKey(ctx, db.ID, "orphan-bound", 999999); err != nil {
		t.Fatalf("bind orphan-bound failed: %v", err)
	}

	sRule, err := r.CreateDatabaseSync(ctx, repo.DatabaseSync{
		ID: ulid.New(), DatabaseID: db.ID, Name: "S", RemoteURL: "https://c.internal", RemoteDatabaseID: ulid.New(), APIKey: "srv_12345678", Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseSync failed: %v", err)
	}
	if err := r.EnqueueSyncEntry(ctx, sRule.ID, entry.ID); err != nil {
		t.Fatalf("enqueue valid entry failed: %v", err)
	}
	if _, ok, err := r.ClaimNextSyncEntry(ctx, sRule.ID); err != nil || !ok {
		t.Fatalf("claim valid entry failed: ok=%v err=%v", ok, err)
	}
	if err := r.EnqueueSyncEntry(ctx, sRule.ID, 888888); err != nil {
		t.Fatalf("enqueue orphan entry failed: %v", err)
	}
	// Inject an orphaned in_progress row to verify dryRun matches realRep without double counting.
	if _, err := r.DB.ExecContext(ctx, `INSERT INTO entries_sync_out (sync_id, local_entry_id, status, attempts, last_error) VALUES (?, 777777, 'in_progress', 1, '')`, sRule.ID); err != nil {
		t.Fatalf("insert orphaned in_progress row failed: %v", err)
	}

	dryRep, err := r.ReconcileOutboundTables(ctx, true)
	if err != nil {
		t.Fatalf("ReconcileOutboundTables dryRun failed: %v", err)
	}
	if dryRep.OrphanedSyncRowsRemoved != 2 || dryRep.StuckInProgressReset != 1 || dryRep.StalePlaceholdersRemoved != 1 || dryRep.OrphanedIdempotencyRows != 1 {
		t.Fatalf("unexpected dryRun report: %+v", dryRep)
	}

	realRep, err := r.ReconcileOutboundTables(ctx, false)
	if err != nil {
		t.Fatalf("ReconcileOutboundTables failed: %v", err)
	}
	if realRep != dryRep {
		t.Fatalf("expected real report %+v to match dryRun %+v", realRep, dryRep)
	}

	// Re-check yields zeroes
	zeroRep, err := r.ReconcileOutboundTables(ctx, true)
	if err != nil {
		t.Fatalf("ReconcileOutboundTables second pass failed: %v", err)
	}
	if zeroRep != (repo.OutboundRecoveryReport{}) {
		t.Fatalf("expected clean report on second pass, got %+v", zeroRep)
	}

	// Missing DB on ClaimIdempotencyKey -> ErrNotFound
	if _, err := r.ClaimIdempotencyKey(ctx, ulid.New(), "missing-db"); !errors.Is(err, customerrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing DB claim, got: %v", err)
	}

	// Scoped ReleaseIdempotencyKey must not delete an active in-flight claim when given a stale entry ID
	if _, err := r.ClaimIdempotencyKey(ctx, db.ID, "race-key"); err != nil {
		t.Fatalf("claim race-key failed: %v", err)
	}
	wrongID := int64(999)
	if err := r.ReleaseIdempotencyKey(ctx, db.ID, "race-key", wrongID); err != nil {
		t.Fatalf("scoped ReleaseIdempotencyKey failed: %v", err)
	}
	stillFlight, err := r.ClaimIdempotencyKey(ctx, db.ID, "race-key")
	if err != nil || !stillFlight.InFlight {
		t.Fatalf("expected race-key to remain InFlight after wrong-entry release, got %+v err=%v", stillFlight, err)
	}
	if err := r.ReleaseIdempotencyKey(ctx, db.ID, "race-key", repo.NoEntryID); err != nil {
		t.Fatalf("nil-scoped ReleaseIdempotencyKey failed: %v", err)
	}

	// Deleted custom field in sync rule filter during AdvanceSyncCursor evaluates branch to FALSE instead of validation error
	deletedFieldRule, err := r.CreateDatabaseSync(ctx, repo.DatabaseSync{
		ID: ulid.New(), DatabaseID: db.ID, Name: "DeletedCF", RemoteURL: "https://c.internal",
		RemoteDatabaseID: ulid.New(), APIKey: "srv_12345678", Enabled: true,
		Filter: &repo.FilterGroup{Operator: "and", Conditions: []repo.Condition{{Field: "removed_field", Operator: "=", Value: true}}},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseSync DeletedCF failed: %v", err)
	}
	scanDeleted, err := r.AdvanceSyncCursor(ctx, deletedFieldRule, db.CustomFields, 100, 10)
	if err != nil || scanDeleted.QueuedCount != 0 || scanDeleted.NewCursorID != entry.ID || scanDeleted.HasMore {
		t.Fatalf("expected cursor scan with deleted custom field to match 0 rows cleanly, got %+v err=%v", scanDeleted, err)
	}

	// DeleteDatabase cascades cleanly to database_syncs, database_webhooks, entries_sync_out, entries_idempotency
	if _, err := r.CreateDatabaseWebhook(ctx, repo.DatabaseWebhook{
		ID: ulid.New(), DatabaseID: db.ID, Name: "CascadeHook", URL: "https://c.internal/h", Events: repo.WebhookEventEntryReady, Enabled: true,
	}); err != nil {
		t.Fatalf("CreateDatabaseWebhook: %v", err)
	}
	if err := r.DeleteDatabase(ctx, db.ID); err != nil {
		t.Fatalf("DeleteDatabase failed: %v", err)
	}
	var whCount, syncCount, idemCount int
	_ = r.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM database_webhooks WHERE database_id = ?`, db.ID).Scan(&whCount)
	_ = r.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM database_syncs WHERE database_id = ?`, db.ID).Scan(&syncCount)
	_ = r.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM entries_idempotency WHERE database_id = ?`, db.ID).Scan(&idemCount)
	if whCount != 0 || syncCount != 0 || idemCount != 0 {
		t.Fatalf("expected DeleteDatabase cascade to clear all rows, got wh=%d sync=%d idem=%d", whCount, syncCount, idemCount)
	}
}

func TestSyncCursorDenseBatchingAndEdgeCases(t *testing.T) {
	ctx := context.Background()
	r := setupMigratedSQLiteRepo(t)

	db, err := r.CreateDatabase(ctx, repo.Database{Name: "dense_db", Config: repo.DefaultDatabaseConfig()})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}

	// Empty DB -> GetMaxEntryID == 0
	maxEmpty, err := r.GetMaxEntryID(ctx, db.ID)
	if err != nil || maxEmpty != 0 {
		t.Fatalf("expected GetMaxEntryID=0 on empty db, got %d err=%v", maxEmpty, err)
	}
	if _, err := r.GetMaxEntryID(ctx, ulid.New()); !errors.Is(err, customerrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing db GetMaxEntryID, got %v", err)
	}

	// Create 5 ready entries (IDs 1..5)
	var ids []int64
	for i := 0; i < 5; i++ {
		e, err := r.CreateEntry(ctx, db, repo.Entry{
			FileName: "f.bin", Size: 10, MimeType: "application/octet-stream", Status: repo.EntryStatusReady,
		})
		if err != nil {
			t.Fatalf("CreateEntry %d failed: %v", i, err)
		}
		ids = append(ids, e.ID)
	}

	rule, err := r.CreateDatabaseSync(ctx, repo.DatabaseSync{
		ID: ulid.New(), DatabaseID: db.ID, Name: "Dense", RemoteURL: "https://c.internal",
		RemoteDatabaseID: ulid.New(), APIKey: "srv_12345678", Enabled: true, SyncCursorID: 0,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseSync failed: %v", err)
	}

	// Large window (100) but batchLimit=2 -> must advance cursor only to ID 2, HasMore=true
	scan1, err := r.AdvanceSyncCursor(ctx, rule, nil, 100, 2)
	if err != nil || scan1.QueuedCount != 2 || scan1.NewCursorID != ids[1] || !scan1.HasMore {
		t.Fatalf("expected scan1 cursor=%d queued=2 hasMore=true, got %+v err=%v", ids[1], scan1, err)
	}

	// Patch/Update rule must preserve sync_cursor_id
	rule.Name = "DenseRenamed"
	if _, err := r.UpdateDatabaseSync(ctx, rule); err != nil {
		t.Fatalf("UpdateDatabaseSync failed: %v", err)
	}
	reloaded, err := r.GetDatabaseSync(ctx, db.ID, rule.ID)
	if err != nil || reloaded.SyncCursorID != ids[1] {
		t.Fatalf("expected UpdateDatabaseSync to preserve SyncCursorID=%d, got %d err=%v", ids[1], reloaded.SyncCursorID, err)
	}

	// Next batchLimit=2 -> cursor=4, HasMore=true
	scan2, err := r.AdvanceSyncCursor(ctx, reloaded, nil, 100, 2)
	if err != nil || scan2.QueuedCount != 2 || scan2.NewCursorID != ids[3] || !scan2.HasMore {
		t.Fatalf("expected scan2 cursor=%d queued=2 hasMore=true, got %+v err=%v", ids[3], scan2, err)
	}

	// Final batchLimit=2 -> queues 1 (id 5), cursor=5, HasMore=false
	scan3, err := r.AdvanceSyncCursor(ctx, reloaded, nil, 100, 2)
	if err != nil || scan3.QueuedCount != 1 || scan3.NewCursorID != ids[4] || scan3.HasMore {
		t.Fatalf("expected scan3 cursor=%d queued=1 hasMore=false, got %+v err=%v", ids[4], scan3, err)
	}

	// Negative cursor rejected by ResetSyncCursor
	if _, err := r.ResetSyncCursor(ctx, db.ID, rule.ID, -1, false); !errors.Is(err, customerrors.ErrValidation) {
		t.Fatalf("expected ErrValidation for negative cursor, got %v", err)
	}

	// Missing rule rejected by ResetSyncCursor
	if _, err := r.ResetSyncCursor(ctx, db.ID, ulid.New(), 0, false); !errors.Is(err, customerrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing rule ResetSyncCursor, got %v", err)
	}

	// ValidateStaticFields rejects leading/trailing whitespace keys
	if err := repo.ValidateStaticFields(map[string]any{" site ": "plant-1"}); !errors.Is(err, customerrors.ErrValidation) {
		t.Fatalf("expected ErrValidation for padded static field key, got %v", err)
	}

	// UpdateDatabaseSync returns authoritative SyncCursorID even if caller passed a stale struct value
	staleRule := rule
	staleRule.SyncCursorID = 1
	staleRule.Name = "DenseAuthoritative"
	updatedRule, err := r.UpdateDatabaseSync(ctx, staleRule)
	if err != nil || updatedRule.SyncCursorID != ids[4] {
		t.Fatalf("expected UpdateDatabaseSync to return authoritative SyncCursorID=%d, got %d err=%v", ids[4], updatedRule.SyncCursorID, err)
	}

	// In-flight Processing entry stalls cursor before that ID, then resumes once Ready.
	eInFlight, err := r.CreateEntry(ctx, db, repo.Entry{
		FileName: "inflight.bin", Size: 10, MimeType: "application/octet-stream", Status: repo.EntryStatusProcessing,
	})
	if err != nil {
		t.Fatalf("CreateEntry inflight failed: %v", err)
	}
	eAfter, err := r.CreateEntry(ctx, db, repo.Entry{
		FileName: "after.bin", Size: 10, MimeType: "application/octet-stream", Status: repo.EntryStatusReady,
	})
	if err != nil {
		t.Fatalf("CreateEntry after failed: %v", err)
	}
	scanStalled, err := r.AdvanceSyncCursor(ctx, updatedRule, nil, 100, 10)
	if err != nil || scanStalled.QueuedCount != 0 || scanStalled.NewCursorID != ids[4] || scanStalled.HasMore {
		t.Fatalf("expected cursor to stall at %d before in-flight id=%d, got %+v err=%v", ids[4], eInFlight.ID, scanStalled, err)
	}

	// Transition eInFlight -> Ready; next scan picks up both eInFlight and eAfter.
	eInFlight.Status = repo.EntryStatusReady
	if _, err := r.UpdateEntry(ctx, db.ID, eInFlight); err != nil {
		t.Fatalf("UpdateEntry failed: %v", err)
	}
	scanResumed, err := r.AdvanceSyncCursor(ctx, updatedRule, nil, 100, 10)
	if err != nil || scanResumed.QueuedCount != 2 || scanResumed.NewCursorID != eAfter.ID || scanResumed.HasMore {
		t.Fatalf("expected cursor to queue 2 entries up to %d, got %+v err=%v", eAfter.ID, scanResumed, err)
	}
}
