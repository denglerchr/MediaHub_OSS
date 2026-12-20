package syncer

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/shared/ulid"
	"mediahub_oss/internal/storage/localstorage"
)

func setupSyncTestEnv(t *testing.T) (*sqlite.SQLiteRepository, *localstorage.LocalStorage, repo.Database) {
	t.Helper()
	r, err := sqlite.NewRepository(":memory:")
	if err != nil {
		t.Fatalf("failed to create sqlite repo: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp failed: %v", err)
	}

	store := &localstorage.LocalStorage{RootPath: t.TempDir()}
	db, err := r.CreateDatabase(context.Background(), repo.Database{
		Name:   "edge_db",
		Config: repo.DefaultDatabaseConfig(),
		CustomFields: []repo.CustomFieldDef{
			{Name: "anomaly", Type: repo.CustomFieldTypeBoolean, IsIndexed: true},
			{Name: "site", Type: repo.CustomFieldTypeText},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabase failed: %v", err)
	}
	return r, store, db
}

func TestWorker_StreamsUploadPreviewStaticFieldsAndRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	r, store, db := setupSyncTestEnv(t)

	var attempts atomic.Int32
	var mu sync.Mutex
	var receivedAuth string
	var receivedIdemKeys []string
	var receivedMeta map[string]any
	var receivedFile []byte
	var receivedPreview []byte
	syncedDone := make(chan struct{}, 1)

	remoteDBID := ulid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n := attempts.Add(1)
		mu.Lock()
		receivedAuth = req.Header.Get("Authorization")
		receivedIdemKeys = append(receivedIdemKeys, req.Header.Get("Idempotency-Key"))
		mu.Unlock()

		if err := req.ParseMultipartForm(4 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var meta map[string]any
		_ = json.Unmarshal([]byte(req.FormValue("metadata")), &meta)

		f, _, _ := req.FormFile("file")
		fileBytes, _ := io.ReadAll(f)
		_ = f.Close()

		pf, _, pErr := req.FormFile("preview")
		var prevBytes []byte
		if pErr == nil {
			prevBytes, _ = io.ReadAll(pf)
			_ = pf.Close()
		}

		// Fail attempt 1 with 503 to verify retry keeps identical Idempotency-Key.
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"temporary overload"}`))
			return
		}

		mu.Lock()
		receivedMeta = meta
		receivedFile = fileBytes
		receivedPreview = prevBytes
		mu.Unlock()

		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":777,"status":"ready","created_at":1780713699000}`))
		select {
		case syncedDone <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()

	// Create matching & non-matching entries
	eNonMatch, err := r.CreateEntry(ctx, db, repo.Entry{
		FileName: "skip.bin", Size: 4, MimeType: "application/octet-stream", Status: repo.EntryStatusReady,
		CustomFields: map[string]any{"anomaly": false},
	})
	if err != nil {
		t.Fatalf("CreateEntry 1 failed: %v", err)
	}
	eMatch, err := r.CreateEntry(ctx, db, repo.Entry{
		FileName: "payload.bin", Size: 9, PreviewSize: 6, MimeType: "application/octet-stream", Status: repo.EntryStatusReady,
		Timestamp:    time.UnixMilli(1780713653000),
		CustomFields: map[string]any{"anomaly": true},
	})
	if err != nil {
		t.Fatalf("CreateEntry 2 failed: %v", err)
	}
	if _, err := store.Write(ctx, db.ID, eMatch.ID, strings.NewReader("RAW-BYTES")); err != nil {
		t.Fatalf("store.Write failed: %v", err)
	}
	if _, err := store.WritePreview(ctx, db.ID, eMatch.ID, strings.NewReader("WEBP99")); err != nil {
		t.Fatalf("store.WritePreview failed: %v", err)
	}

	syncID := ulid.New()
	_, err = r.CreateDatabaseSync(ctx, repo.DatabaseSync{
		ID:               syncID,
		DatabaseID:       db.ID,
		Name:             "Central Test",
		RemoteURL:        srv.URL,
		RemoteDatabaseID: remoteDBID,
		APIKey:           "srv_edgekey9999",
		Filter: &repo.FilterGroup{
			Operator:   "and",
			Conditions: []repo.Condition{{Field: "anomaly", Operator: "=", Value: true}},
		},
		StaticFields: map[string]any{"site": "plant-2"},
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseSync failed: %v", err)
	}

	policy, _ := outbound.NewHostPolicy([]string{"127.0.0.1"})
	worker := NewWorker(r, store, slog.Default(), Config{
		HostPolicy:              policy,
		InstanceID:              "hw_test1234",
		Timeout:                 2 * time.Second,
		MaxConcurrencyPerTarget: 1,
		PollInterval:            50 * time.Millisecond,
		BaseBackoff:             15 * time.Millisecond,
		MaxBackoff:              50 * time.Millisecond,
	})
	worker.Start(ctx)
	t.Cleanup(func() {
		sCtx, sCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer sCancel()
		_ = worker.Shutdown(sCtx)
	})

	worker.OnEntryReady(ctx, db, eNonMatch)
	worker.OnEntryReady(ctx, db, eMatch)

	select {
	case <-syncedDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for sync upload")
	}

	waitUntil(t, time.Second, func() bool {
		st, _ := r.GetSyncQueueStats(ctx, syncID)
		return st.SyncedCount == 1 && st.PendingCount == 0
	})

	mu.Lock()
	defer mu.Unlock()
	if receivedAuth != "Bearer srv_edgekey9999" {
		t.Fatalf("unexpected auth header: %q", receivedAuth)
	}
	if len(receivedIdemKeys) != 2 || receivedIdemKeys[0] != receivedIdemKeys[1] || !strings.HasPrefix(receivedIdemKeys[0], "hw_test1234:") {
		t.Fatalf("unexpected Idempotency-Keys: %+v", receivedIdemKeys)
	}
	if string(receivedFile) != "RAW-BYTES" || string(receivedPreview) != "WEBP99" {
		t.Fatalf("unexpected streamed file/preview: file=%q preview=%q", string(receivedFile), string(receivedPreview))
	}
	cf, _ := receivedMeta["custom_fields"].(map[string]any)
	if cf["site"] != "plant-2" || cf["anomaly"] != true {
		t.Fatalf("expected merged static+entry custom fields, got: %+v", cf)
	}
}

func TestWorker_TestConnectionChecksMeAndDatabase(t *testing.T) {
	r, store, localDB := setupSyncTestEnv(t)
	remoteDBID := ulid.New()
	var remoteVersion atomic.Value
	remoteVersion.Store("3.1.0")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/info":
			ver, _ := remoteVersion.Load().(string)
			if ver == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"version":"` + ver + `"}`))
		case "/api/me":
			_, _ = w.Write([]byte(`{
				"is_admin": false,
				"permissions": [{"database_id": "` + remoteDBID.String() + `", "can_create": true}]
			}`))
		case "/api/database/" + remoteDBID.String():
			_, _ = w.Write([]byte(`{
				"id": "` + remoteDBID.String() + `",
				"name": "CentralFiles",
				"config": {
					"image": {"allowed": true, "create_preview": true, "auto_conversion": ""},
					"audio": {"allowed": true, "create_preview": true, "auto_conversion": ""},
					"video": {"allowed": true, "create_preview": true, "auto_conversion": ""},
					"generic": {"allowed": true}
				},
				"custom_fields": [{"name": "anomaly", "type": "BOOLEAN"}]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	policy, _ := outbound.NewHostPolicy([]string{"127.0.0.1"})
	worker := NewWorker(r, store, slog.Default(), Config{
		HostPolicy:   policy,
		LocalVersion: "3.4.0",
		Timeout:      2 * time.Second,
	})

	rule := repo.DatabaseSync{
		RemoteURL:        srv.URL,
		RemoteDatabaseID: remoteDBID,
		APIKey:           "srv_testkey1234",
		StaticFields:     map[string]any{"extra_tag": "plant-9"}, // missing on remote -> warning!
	}

	// Same major version (3.4.0 vs 3.1.0) -> no version warning
	res, err := worker.TestConnection(context.Background(), localDB, rule)
	if err != nil {
		t.Fatalf("TestConnection returned unexpected error: %v", err)
	}
	if !res.Success || !res.CanCreate || res.RemoteDatabaseName != "CentralFiles" || res.RemoteVersion != "3.1.0" {
		t.Fatalf("unexpected TestConnection result: %+v", res)
	}
	if len(res.Warnings) != 2 {
		// 1 for local custom field "site" missing on Central, 1 for static_field "extra_tag" missing on Central.
		t.Fatalf("expected 2 warnings for missing custom/static fields (no version warning), got: %+v", res.Warnings)
	}

	// Different major version (3.4.0 vs 2.5.1) -> includes major version mismatch warning
	remoteVersion.Store("2.5.1")
	resMismatch, err := worker.TestConnection(context.Background(), localDB, rule)
	if err != nil {
		t.Fatalf("TestConnection mismatch returned unexpected error: %v", err)
	}
	if !resMismatch.Success || resMismatch.RemoteVersion != "2.5.1" {
		t.Fatalf("unexpected mismatch result: %+v", resMismatch)
	}
	if len(resMismatch.Warnings) != 3 || !strings.Contains(resMismatch.Warnings[2], "major version (2.5.1) differs") {
		t.Fatalf("expected 3 warnings including major version mismatch, got: %+v", resMismatch.Warnings)
	}

	// Per-media-type config warnings (disallowed remote type suppressed if excluded by filter; differing auto_conversion warned)
	srvCfg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/info":
			_, _ = w.Write([]byte(`{"version":"4.0.0"}`))
		case "/api/me":
			_, _ = w.Write([]byte(`{"is_admin": false, "permissions": [{"database_id": "` + remoteDBID.String() + `", "can_create": true}]}`))
		case "/api/database/" + remoteDBID.String():
			_, _ = w.Write([]byte(`{
				"id": "` + remoteDBID.String() + `",
				"name": "CentralMedia",
				"config": {
					"image": {"allowed": true, "create_preview": true, "auto_conversion": "image/jpeg"},
					"audio": {"allowed": false, "create_preview": false, "auto_conversion": ""},
					"video": {"allowed": true, "create_preview": true, "auto_conversion": ""},
					"generic": {"allowed": true}
				},
				"custom_fields": [{"name": "anomaly", "type": "BOOLEAN"}, {"name": "site", "type": "TEXT"}]
			}`))
		}
	}))
	defer srvCfg.Close()

	workerV4 := NewWorker(r, store, slog.Default(), Config{
		HostPolicy:   policy,
		LocalVersion: "4.0.0",
		Timeout:      2 * time.Second,
	})
	edgeDB := localDB
	edgeDB.Config.Image.AutoConversion = "image/webp"
	ruleCfg := repo.DatabaseSync{
		RemoteURL:        srvCfg.URL,
		RemoteDatabaseID: remoteDBID,
		APIKey:           "srv_testkey1234",
	}
	resWarn, err := workerV4.TestConnection(context.Background(), edgeDB, ruleCfg)
	if err != nil {
		t.Fatalf("TestConnection v4 warnings failed: %v", err)
	}
	if !resWarn.Success || len(resWarn.Warnings) != 2 {
		t.Fatalf("expected 2 warnings (image auto_conversion + audio disallowed), got: %+v", resWarn.Warnings)
	}

	// Filter excluding audio & image suppresses both audio-disallowed and image auto_conversion warnings
	ruleCfg.Filter = &repo.FilterGroup{
		Operator:   "and",
		Conditions: []repo.Condition{{Field: "media_type", Operator: "=", Value: "video"}},
	}
	resFiltered, err := workerV4.TestConnection(context.Background(), edgeDB, ruleCfg)
	if err != nil {
		t.Fatalf("TestConnection filtered failed: %v", err)
	}
	if !resFiltered.Success || len(resFiltered.Warnings) != 0 {
		t.Fatalf("expected excluded image/audio warnings suppressed by filter, got: %+v", resFiltered.Warnings)
	}

	// Missing /api/info (404) -> still succeeds with empty RemoteVersion and no error
	remoteVersion.Store("")
	resNoInfo, err := worker.TestConnection(context.Background(), localDB, rule)
	if err != nil {
		t.Fatalf("TestConnection without /api/info returned unexpected error: %v", err)
	}
	if !resNoInfo.Success || resNoInfo.RemoteVersion != "" || len(resNoInfo.Warnings) != 2 {
		t.Fatalf("unexpected result without /api/info: %+v", resNoInfo)
	}

	// Verify nil and coordinate alias compatibility helpers
	if !isStaticValueCompatible(nil, "TEXT") {
		t.Fatal("expected nil static_field value to be compatible")
	}
	if !isStaticValueCompatible(map[string]any{"lat": 48.1, "lng": 11.5}, "COORDINATE") {
		t.Fatal("expected lat/lng coordinate alias to be compatible with COORDINATE")
	}
}

func TestWorker_AutomaticMultiChunkCursorBackfillAndPauseResume(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	r, store, db := setupSyncTestEnv(t)

	var mu sync.Mutex
	uploadedFiles := make([]string, 0)
	var failNext atomic.Bool

	remoteDBID := ulid.New()
	var remoteSeq atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if err := req.ParseMultipartForm(4 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var meta map[string]any
		_ = json.Unmarshal([]byte(req.FormValue("metadata")), &meta)
		fn, _ := meta["filename"].(string)

		if failNext.Swap(false) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"simulated transient reject"}`))
			return
		}

		mu.Lock()
		uploadedFiles = append(uploadedFiles, fn)
		mu.Unlock()

		id := remoteSeq.Add(1)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":` + strconv.FormatInt(id, 10) + `,"status":"ready","created_at":1780713699000}`))
	}))
	defer srv.Close()

	// Seed 5 entries: #1 match, #2 non-match, #3 match (pre-synced), #4 match, #5 match
	var createdEntries []repo.Entry
	for i := 1; i <= 5; i++ {
		anomaly := i != 2
		e, err := r.CreateEntry(ctx, db, repo.Entry{
			FileName:     "img_" + strconv.Itoa(i) + ".bin",
			Size:         4,
			MimeType:     "application/octet-stream",
			Status:       repo.EntryStatusReady,
			CustomFields: map[string]any{"anomaly": anomaly},
		})
		if err != nil {
			t.Fatalf("CreateEntry %d failed: %v", i, err)
		}
		if _, err := store.Write(ctx, db.ID, e.ID, strings.NewReader("DATA")); err != nil {
			t.Fatalf("store.Write %d failed: %v", i, err)
		}
		createdEntries = append(createdEntries, e)
	}

	syncID := ulid.New()
	rule, err := r.CreateDatabaseSync(ctx, repo.DatabaseSync{
		ID:               syncID,
		DatabaseID:       db.ID,
		Name:             "AutoCursor",
		RemoteURL:        srv.URL,
		RemoteDatabaseID: remoteDBID,
		APIKey:           "srv_cursor1234",
		Filter: &repo.FilterGroup{
			Operator:   "and",
			Conditions: []repo.Condition{{Field: "anomaly", Operator: "=", Value: true}},
		},
		Enabled:      true,
		SyncCursorID: 0,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseSync failed: %v", err)
	}

	// Mark #3 already synced prior to worker start to verify deduplication.
	if err := r.EnqueueSyncEntry(ctx, syncID, createdEntries[2].ID); err != nil {
		t.Fatalf("EnqueueSyncEntry failed: %v", err)
	}
	if _, _, err := r.ClaimNextSyncEntry(ctx, syncID); err != nil {
		t.Fatalf("ClaimNextSyncEntry failed: %v", err)
	}
	if err := r.MarkSyncEntrySynced(ctx, syncID, createdEntries[2].ID, 99, time.Now()); err != nil {
		t.Fatalf("MarkSyncEntrySynced failed: %v", err)
	}

	policy, _ := outbound.NewHostPolicy([]string{"127.0.0.1"})
	worker := NewWorker(r, store, slog.Default(), Config{
		HostPolicy:              policy,
		InstanceID:              "hw_cursor",
		Timeout:                 2 * time.Second,
		MaxConcurrencyPerTarget: 2,
		PollInterval:            50 * time.Millisecond,
		CursorWindowSize:        2,
		CursorBatchLimit:        1,
		BaseBackoff:             10 * time.Millisecond,
		MaxBackoff:              20 * time.Millisecond,
	})
	worker.Start(ctx)
	t.Cleanup(func() {
		sCtx, sCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer sCancel()
		_ = worker.Shutdown(sCtx)
	})

	// Wait until cursor reaches entry #5 and all 4 matching entries (#1, #3 already, #4, #5) are synced.
	waitUntil(t, 4*time.Second, func() bool {
		fresh, _ := r.GetDatabaseSync(ctx, db.ID, syncID)
		stats, _ := r.GetSyncQueueStats(ctx, syncID)
		return fresh.SyncCursorID == createdEntries[4].ID && stats.SyncedCount == 4 && stats.PendingCount == 0 && stats.InProgressCount == 0
	})
	fresh, _ := r.GetDatabaseSync(ctx, db.ID, syncID)
	stats, _ := r.GetSyncQueueStats(ctx, syncID)
	if fresh.SyncCursorID != createdEntries[4].ID || stats.SyncedCount != 4 {
		t.Fatalf("expected full cursor catch-up (cursor=%d synced=4), got cursor=%d stats=%+v", createdEntries[4].ID, fresh.SyncCursorID, stats)
	}

	// Pause rule, add #6 while paused, verify #6 is NOT uploaded and cursor stays at #5.
	rule.Enabled = false
	if _, err := r.UpdateDatabaseSync(ctx, rule); err != nil {
		t.Fatalf("pause rule failed: %v", err)
	}
	e6, err := r.CreateEntry(ctx, db, repo.Entry{
		FileName:     "img_6.bin",
		Size:         4,
		MimeType:     "application/octet-stream",
		Status:       repo.EntryStatusReady,
		CustomFields: map[string]any{"anomaly": true},
	})
	if err != nil {
		t.Fatalf("CreateEntry 6 failed: %v", err)
	}
	if _, err := store.Write(ctx, db.ID, e6.ID, strings.NewReader("DATA6")); err != nil {
		t.Fatalf("store.Write 6 failed: %v", err)
	}
	time.Sleep(120 * time.Millisecond)
	statsPaused, _ := r.GetSyncQueueStats(ctx, syncID)
	if statsPaused.SyncedCount != 4 {
		t.Fatalf("expected no uploads while paused, got stats=%+v", statsPaused)
	}

	// Re-enable rule and notify -> #6 is automatically caught up, test one permanent failure + ResetSyncCursor retry!
	failNext.Store(true)
	rule.Enabled = true
	if _, err := r.UpdateDatabaseSync(ctx, rule); err != nil {
		t.Fatalf("re-enable rule failed: %v", err)
	}
	worker.Notify()

	// Wait for #6 to land as 'failed' (HTTP 400 permanent) and cursor to reach e6.ID
	waitUntil(t, 3*time.Second, func() bool {
		fresh, _ = r.GetDatabaseSync(ctx, db.ID, syncID)
		st, _ := r.GetSyncQueueStats(ctx, syncID)
		return fresh.SyncCursorID == e6.ID && st.FailedCount == 1
	})
	st, _ := r.GetSyncQueueStats(ctx, syncID)
	if st.FailedCount != 1 {
		t.Fatalf("expected 1 failed entry (#6) before ResetSyncCursor retry, got %+v", st)
	}

	// Trigger ResetSyncCursor with idstart-1 & retryFailed=true -> #6 retries and succeeds.
	retried, err := r.ResetSyncCursor(ctx, db.ID, syncID, e6.ID-1, true)
	if err != nil || retried != 1 {
		t.Fatalf("ResetSyncCursor expected retried=1, got %d err=%v", retried, err)
	}
	worker.Notify()

	waitUntil(t, 3*time.Second, func() bool {
		st, _ = r.GetSyncQueueStats(ctx, syncID)
		return st.SyncedCount == 5 && st.FailedCount == 0 && st.PendingCount == 0
	})
	if st.SyncedCount != 5 || st.FailedCount != 0 {
		t.Fatalf("expected 5 synced entries after ResetSyncCursor retry, got %+v", st)
	}

	mu.Lock()
	defer mu.Unlock()
	// #1, #4, #5, #6 uploaded (#2 filtered out, #3 pre-synced).
	if len(uploadedFiles) != 4 {
		t.Fatalf("expected 4 HTTP uploads (#1,#4,#5,#6), got %+v", uploadedFiles)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
}
