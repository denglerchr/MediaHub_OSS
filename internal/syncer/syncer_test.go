package syncer

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
		Name:        "edge_db",
		ContentType: "file",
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

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		st, _ := r.GetSyncQueueStats(ctx, syncID)
		if st.SyncedCount == 1 && st.PendingCount == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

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

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/me":
			_, _ = w.Write([]byte(`{
				"is_admin": false,
				"permissions": [{"database_id": "` + remoteDBID.String() + `", "can_create": true}]
			}`))
		case "/api/database/" + remoteDBID.String():
			_, _ = w.Write([]byte(`{
				"id": "` + remoteDBID.String() + `",
				"name": "CentralFiles",
				"content_type": "file",
				"custom_fields": [{"name": "anomaly", "type": "BOOLEAN"}]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	policy, _ := outbound.NewHostPolicy([]string{"127.0.0.1"})
	worker := NewWorker(r, store, slog.Default(), Config{HostPolicy: policy, Timeout: 2 * time.Second})

	res, err := worker.TestConnection(context.Background(), localDB, repo.DatabaseSync{
		RemoteURL:        srv.URL,
		RemoteDatabaseID: remoteDBID,
		APIKey:           "srv_testkey1234",
		StaticFields:     map[string]any{"extra_tag": "plant-9"}, // missing on remote -> warning!
	})
	if err != nil {
		t.Fatalf("TestConnection returned unexpected error: %v", err)
	}
	if !res.Success || !res.CanCreate || !res.ContentTypeMatch || res.RemoteDatabaseName != "CentralFiles" {
		t.Fatalf("unexpected TestConnection result: %+v", res)
	}
	if len(res.Warnings) != 2 {
		// 1 for local custom field "site" missing on Central, 1 for static_field "extra_tag" missing on Central.
		t.Fatalf("expected 2 warnings for missing custom/static fields, got: %+v", res.Warnings)
	}
}
