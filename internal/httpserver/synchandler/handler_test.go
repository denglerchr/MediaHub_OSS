package synchandler_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mediahub_oss/internal/httpserver/synchandler"
	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/shared/ulid"
	"mediahub_oss/internal/storage/localstorage"
	"mediahub_oss/internal/syncer"
)

type recordingAuditor struct {
	last map[string]any
}

func (a *recordingAuditor) Log(_ context.Context, _, _, _ string, details map[string]any) {
	a.last = details
}

func setupSyncHandler(t *testing.T, allowedHosts []string) (*synchandler.SyncHandler, *sqlite.SQLiteRepository, *recordingAuditor, repo.Database, *syncer.Worker) {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	r, err := sqlite.NewRepository(":memory:")
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.MigrateUp(ctx); err != nil {
		t.Fatalf("MigrateUp: %v", err)
	}

	store := &localstorage.LocalStorage{RootPath: t.TempDir()}

	db, err := r.CreateDatabase(ctx, repo.Database{
		Name:   "edge_images",
		Config: repo.DefaultDatabaseConfig(),
		CustomFields: []repo.CustomFieldDef{
			{Name: "anomaly", Type: repo.CustomFieldTypeBoolean},
			{Name: "site", Type: repo.CustomFieldTypeText},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}

	policy, err := outbound.NewHostPolicy(allowedHosts)
	if err != nil {
		t.Fatalf("NewHostPolicy: %v", err)
	}

	worker := syncer.NewWorker(r, store, logger, syncer.Config{
		HostPolicy:              policy,
		InstanceID:              "edge-test-1",
		Timeout:                 2 * time.Second,
		MaxConcurrencyPerTarget: 1,
		PollInterval:            time.Minute,
	})
	aud := &recordingAuditor{}

	h := &synchandler.SyncHandler{
		Logger:     logger,
		Auditor:    aud,
		Repo:       r,
		HostPolicy: policy,
		Worker:     worker,
	}
	return h, r, aud, db, worker
}

func reqWithUser(method, target, body string, params map[string]string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range params {
		req.SetPathValue(k, v)
	}
	return req.WithContext(context.WithValue(req.Context(), utils.UserKey, &repo.User{Username: "admin", IsAdmin: true}))
}

func TestSyncHandler_Disabled503AndReadDeleteStillWork(t *testing.T) {
	h, r, _, db, _ := setupSyncHandler(t, nil)
	remoteDB := ulid.New()

	s, err := r.CreateDatabaseSync(context.Background(), repo.DatabaseSync{
		ID:               ulid.New(),
		DatabaseID:       db.ID,
		Name:             "central-disabled",
		RemoteURL:        "https://central.internal",
		RemoteDatabaseID: remoteDB,
		APIKey:           "srv_secret_key_1234",
		APIKeyHint:       "srv_...1234",
		Enabled:          true,
	})
	if err != nil {
		t.Fatalf("seed sync: %v", err)
	}

	// GET list & GET single & GET entries -> 200
	rec := httptest.NewRecorder()
	h.ListSyncs(rec, reqWithUser(http.MethodGet, "/", "", map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET syncs when disabled, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "srv_secret_key_1234") {
		t.Fatalf("response must never expose plaintext api_key")
	}

	rec = httptest.NewRecorder()
	h.GetSync(rec, reqWithUser(http.MethodGet, "/", "", map[string]string{"database_id": db.ID.String(), "syncID": s.ID.String()}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET sync when disabled, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ListSyncEntries(rec, reqWithUser(http.MethodGet, "/", "", map[string]string{"database_id": db.ID.String(), "syncID": s.ID.String()}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET sync entries when disabled, got %d", rec.Code)
	}

	// POST/PATCH/test/backfill -> 503
	rec = httptest.NewRecorder()
	h.CreateSync(rec, reqWithUser(http.MethodPost, "/", `{}`, map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 CreateSync, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.PatchSync(rec, reqWithUser(http.MethodPatch, "/", `{"enabled":false}`, map[string]string{"database_id": db.ID.String(), "syncID": s.ID.String()}))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 PatchSync, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.TestSync(rec, reqWithUser(http.MethodPost, "/", "", map[string]string{"database_id": db.ID.String(), "syncID": s.ID.String()}))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 TestSync, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.BackfillSync(rec, reqWithUser(http.MethodPost, "/", "", map[string]string{"database_id": db.ID.String(), "syncID": s.ID.String()}))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 BackfillSync, got %d", rec.Code)
	}

	// DELETE -> 200
	rec = httptest.NewRecorder()
	h.DeleteSync(rec, reqWithUser(http.MethodDelete, "/", "", map[string]string{"database_id": db.ID.String(), "syncID": s.ID.String()}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 DeleteSync when disabled, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSyncHandler_CRUD_ImmutableFields_Test_Backfill_And_Entries(t *testing.T) {
	remoteDB := ulid.New()
	centralSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"permissions": []map[string]any{
					{"database_id": remoteDB.String(), "can_create": true},
				},
			})
		case "/api/database/" + remoteDB.String():
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   remoteDB.String(),
				"name": "Central_Quality",
				"config": map[string]any{
					"image":   map[string]any{"allowed": true, "create_preview": true, "auto_conversion": ""},
					"audio":   map[string]any{"allowed": true, "create_preview": true, "auto_conversion": ""},
					"video":   map[string]any{"allowed": true, "create_preview": true, "auto_conversion": ""},
					"generic": map[string]any{"allowed": true},
				},
				"custom_fields": []map[string]any{
					{"name": "anomaly", "type": "BOOLEAN"},
					{"name": "site", "type": "TEXT"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer centralSrv.Close()

	u, _ := url.Parse(centralSrv.URL)
	h, r, aud, db, _ := setupSyncHandler(t, []string{u.Hostname()})

	// Seed 2 ready entries (1 matching anomaly=true, 1 not matching)
	mf100 := repo.MediaFields{Width: 100, Height: 100}
	_, err := r.CreateEntry(context.Background(), db, repo.Entry{
		FileName:     "anom.jpg",
		Size:         100,
		Timestamp:    time.UnixMilli(1000),
		MediaType:    repo.MediaTypeImage,
		MimeType:     "image/jpeg",
		Status:       repo.EntryStatusReady,
		MediaFields:  mf100,
		CustomFields: map[string]any{"anomaly": true},
	})
	if err != nil {
		t.Fatalf("CreateEntry 1: %v", err)
	}
	_, err = r.CreateEntry(context.Background(), db, repo.Entry{
		FileName:     "ok.jpg",
		Size:         100,
		Timestamp:    time.UnixMilli(2000),
		MediaType:    repo.MediaTypeImage,
		MimeType:     "image/jpeg",
		Status:       repo.EntryStatusReady,
		MediaFields:  mf100,
		CustomFields: map[string]any{"anomaly": false},
	})
	if err != nil {
		t.Fatalf("CreateEntry 2: %v", err)
	}

	// 1. Create with disabled=true and backfill=true -> 201 and sets sync_cursor_id=0
	rec := httptest.NewRecorder()
	h.CreateSync(rec, reqWithUser(http.MethodPost, "/", `{
		"name":"Central Anomaly",
		"remote_url":"`+centralSrv.URL+`",
		"remote_database_id":"`+remoteDB.String()+`",
		"api_key":"srv_my_secret_api_key_9999",
		"filter":{"operator":"and","conditions":[{"field":"anomaly","operator":"=","value":true}]},
		"static_fields":{"site":"plant-1"},
		"enabled":false,
		"backfill":true
	}`, map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "srv_my_secret_api_key_9999") {
		t.Fatalf("CreateSync leaked plaintext api_key")
	}
	if _, hasSecret := aud.last["api_key"]; hasSecret {
		t.Fatalf("audit details must never include api_key")
	}

	var created synchandler.SyncResponse
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.SyncCursorID != 0 {
		t.Fatalf("expected sync_cursor_id=0 when backfill=true, got %+v", created)
	}

	// 1b. Create with backfill=false -> 201 and sets sync_cursor_id=max entry id (2)
	recNoBF := httptest.NewRecorder()
	h.CreateSync(recNoBF, reqWithUser(http.MethodPost, "/", `{
		"name":"Central Live Only",
		"remote_url":"`+centralSrv.URL+`",
		"remote_database_id":"`+remoteDB.String()+`",
		"api_key":"srv_my_secret_api_key_9999",
		"enabled":false,
		"backfill":false
	}`, map[string]string{"database_id": db.ID.String()}))
	if recNoBF.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for backfill=false, got %d: %s", recNoBF.Code, recNoBF.Body.String())
	}
	var createdNoBF synchandler.SyncResponse
	if err := json.NewDecoder(recNoBF.Body).Decode(&createdNoBF); err != nil {
		t.Fatalf("decode createNoBF: %v", err)
	}
	if createdNoBF.SyncCursorID != 2 {
		t.Fatalf("expected sync_cursor_id=2 when backfill=false, got %+v", createdNoBF)
	}

	// 2. PATCH attempting to change immutable remote_url -> 400
	rec = httptest.NewRecorder()
	h.PatchSync(rec, reqWithUser(http.MethodPatch, "/", `{"remote_url":"http://other.example"}`, map[string]string{"database_id": db.ID.String(), "syncID": created.ID}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for immutable remote_url, got %d", rec.Code)
	}

	// 3. TestConnection -> 200 success=true
	rec = httptest.NewRecorder()
	h.TestSync(rec, reqWithUser(http.MethodPost, "/", "", map[string]string{"database_id": db.ID.String(), "syncID": created.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 TestSync, got %d: %s", rec.Code, rec.Body.String())
	}
	var testResp synchandler.SyncTestResponse
	if err := json.NewDecoder(rec.Body).Decode(&testResp); err != nil {
		t.Fatalf("decode test: %v", err)
	}
	if !testResp.Success || !testResp.CanCreate {
		t.Fatalf("expected TestSync success, got %+v", testResp)
	}

	// 4. BackfillSync with idstart=2 and retry_failed=true -> 202 Accepted and cursor=1
	syncULID, _ := ulid.Parse(created.ID)
	_ = r.EnqueueSyncEntry(context.Background(), syncULID, 1)
	if _, _, err := r.ClaimNextSyncEntry(context.Background(), syncULID); err != nil {
		t.Fatalf("ClaimNextSyncEntry failed: %v", err)
	}
	if err := r.MarkSyncEntryFailed(context.Background(), syncULID, 1, 1, time.Time{}, "err"); err != nil {
		t.Fatalf("MarkSyncEntryFailed failed: %v", err)
	}

	rec = httptest.NewRecorder()
	h.BackfillSync(rec, reqWithUser(http.MethodPost, "/?idstart=2&retry_failed=true", "", map[string]string{"database_id": db.ID.String(), "syncID": createdNoBF.ID}))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for BackfillSync, got %d: %s", rec.Code, rec.Body.String())
	}
	var bfResp synchandler.SyncBackfillResponse
	if err := json.NewDecoder(rec.Body).Decode(&bfResp); err != nil {
		t.Fatalf("decode backfill: %v", err)
	}
	if bfResp.SyncCursorID != 1 || bfResp.RetriedFailedCount != 0 {
		t.Fatalf("unexpected backfill response on createdNoBF: %+v", bfResp)
	}

	// Default backfill with retry_failed=true on created rule resets failed entry & sets cursor=0
	rec = httptest.NewRecorder()
	h.BackfillSync(rec, reqWithUser(http.MethodPost, "/?retry_failed=true", "", map[string]string{"database_id": db.ID.String(), "syncID": created.ID}))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for BackfillSync retry, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.NewDecoder(rec.Body).Decode(&bfResp); err != nil {
		t.Fatalf("decode backfill retry: %v", err)
	}
	if bfResp.SyncCursorID != 0 || bfResp.RetriedFailedCount != 1 {
		t.Fatalf("expected cursor=0 retried=1, got %+v", bfResp)
	}

	// 5. Negative idstart -> 400
	rec = httptest.NewRecorder()
	h.BackfillSync(rec, reqWithUser(http.MethodPost, "/?idstart=-5", "", map[string]string{"database_id": db.ID.String(), "syncID": created.ID}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative idstart, got %d", rec.Code)
	}

	// 6. List entries filtered by status=pending -> 1 row (after retry_failed reset)
	rec = httptest.NewRecorder()
	h.ListSyncEntries(rec, reqWithUser(http.MethodGet, "/?status=pending&limit=50&offset=0", "", map[string]string{"database_id": db.ID.String(), "syncID": created.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 ListSyncEntries, got %d: %s", rec.Code, rec.Body.String())
	}
	var rows []synchandler.SyncOutEntryResponse
	if err := json.NewDecoder(rec.Body).Decode(&rows); err != nil {
		t.Fatalf("decode rows: %v", err)
	}
	if len(rows) != 1 || rows[0].Status != "pending" {
		t.Fatalf("expected 1 pending row, got %+v", rows)
	}
}
