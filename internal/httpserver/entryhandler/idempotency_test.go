package entryhandler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"testing"

	"mediahub_oss/internal/httpserver/entryhandler"
	"mediahub_oss/internal/httpserver/utils"
	"mediahub_oss/internal/processing"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
	"mediahub_oss/internal/storage/localstorage"
)

func setupIdempotencyTest(t *testing.T) (*entryhandler.EntryHandler, *sqlite.SQLiteRepository, repo.Database) {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	r, err := sqlite.NewRepository(":memory:")
	if err != nil {
		t.Fatalf("failed to create repo: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	if err := r.MigrateUp(ctx); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	storageRoot := filepath.Join(t.TempDir(), "storage")
	if err := os.MkdirAll(storageRoot, 0o755); err != nil {
		t.Fatalf("mkdir storage: %v", err)
	}
	store := &localstorage.LocalStorage{RootPath: storageRoot}

	db, err := r.CreateDatabase(ctx, repo.Database{
		Name:   "idem_images",
		Config: repo.DefaultDatabaseConfig(),
	})
	if err != nil {
		t.Fatalf("create db: %v", err)
	}

	conv := &mockMediaConverter{}
	proc := processing.NewProcessor(r, store, conv, 1, 4, logger)

	h := &entryhandler.EntryHandler{
		Repo:                   r,
		Storage:                store,
		MediaConverter:         conv,
		Processor:              proc,
		Auditor:                &mockAuditor{},
		Logger:                 logger,
		MaxSyncUploadSizeBytes: 1 << 20,
	}
	return h, r, db
}

func makeMultipartUploadRequest(t *testing.T, dbID repo.ULID, filename, idemKey string) *http.Request {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", `form-data; name="file"; filename="`+filename+`"`)
	partHeader.Set("Content-Type", "image/jpeg")
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		t.Fatalf("CreatePart: %v", err)
	}
	if _, err := part.Write([]byte("fake-jpeg-payload")); err != nil {
		t.Fatalf("part.Write: %v", err)
	}
	if err := writer.WriteField("metadata", `{"filename":"`+filename+`"}`); err != nil {
		t.Fatalf("WriteField: %v", err)
	}
	_ = writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/database/"+dbID.String()+"/entry", body)
	req.SetPathValue("database_id", dbID.String())
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	ctx := context.WithValue(req.Context(), utils.UserKey, &repo.User{Username: "tester"})
	return req.WithContext(ctx)
}

func TestPostEntry_IdempotencyKey_CreateAndReplay(t *testing.T) {
	h, r, db := setupIdempotencyTest(t)

	// 1. Initial upload with Idempotency-Key -> 201 Created
	req1 := makeMultipartUploadRequest(t, db.ID, "photo1.jpg", `"edge1:db1:101"`)
	rec1 := httptest.NewRecorder()
	h.PostEntry(rec1, req1)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rec1.Code, rec1.Body.String())
	}
	if rec1.Header().Get("X-MediaHub-Idempotency-Replayed") != "" {
		t.Fatalf("expected no replay header on first upload, got %q", rec1.Header().Get("X-MediaHub-Idempotency-Replayed"))
	}

	var first entryhandler.EntryResponse
	if err := json.NewDecoder(rec1.Body).Decode(&first); err != nil {
		t.Fatalf("decode first: %v", err)
	}

	// 2. Duplicate upload with same Idempotency-Key (unquoted equivalent) -> 200 OK + Replay header
	req2 := makeMultipartUploadRequest(t, db.ID, "photo1.jpg", "edge1:db1:101")
	rec2 := httptest.NewRecorder()
	h.PostEntry(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on replay, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if rec2.Header().Get("X-MediaHub-Idempotency-Replayed") != "true" {
		t.Fatalf("expected X-MediaHub-Idempotency-Replayed=true, got %q", rec2.Header().Get("X-MediaHub-Idempotency-Replayed"))
	}

	var second entryhandler.EntryResponse
	if err := json.NewDecoder(rec2.Body).Decode(&second); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if second.EntryID != first.EntryID {
		t.Fatalf("expected replayed entry_id %d, got %d", first.EntryID, second.EntryID)
	}

	// 3. Invalid header value -> 400 Bad Request
	reqBad := makeMultipartUploadRequest(t, db.ID, "bad.jpg", "has space")
	recBad := httptest.NewRecorder()
	h.PostEntry(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d", recBad.Code)
	}

	// 4. Empty header value -> 400 Bad Request
	reqEmpty := makeMultipartUploadRequest(t, db.ID, "empty.jpg", "")
	reqEmpty.Header.Set("Idempotency-Key", "   ")
	recEmpty := httptest.NewRecorder()
	h.PostEntry(recEmpty, reqEmpty)
	if recEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for blank header, got %d", recEmpty.Code)
	}

	// 5. In-flight placeholder -> 409 Conflict
	claim, err := r.ClaimIdempotencyKey(context.Background(), db.ID, "in-flight-key")
	if err != nil || !claim.Claimed {
		t.Fatalf("ClaimIdempotencyKey: %+v, err=%v", claim, err)
	}
	reqFlight := makeMultipartUploadRequest(t, db.ID, "flight.jpg", "in-flight-key")
	recFlight := httptest.NewRecorder()
	h.PostEntry(recFlight, reqFlight)
	if recFlight.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for in-flight key, got %d: %s", recFlight.Code, recFlight.Body.String())
	}

	// 6. Stale binding after deleting bound entry -> re-claims and creates a new entry (201)
	if _, err := r.DeleteEntry(context.Background(), db.ID, first.EntryID); err != nil {
		t.Fatalf("DeleteEntry: %v", err)
	}
	reqReclaim := makeMultipartUploadRequest(t, db.ID, "recreated.jpg", "edge1:db1:101")
	recReclaim := httptest.NewRecorder()
	h.PostEntry(recReclaim, reqReclaim)
	if recReclaim.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created after stale entry deletion, got %d: %s", recReclaim.Code, recReclaim.Body.String())
	}
}

func TestPostEntry_IdempotencyKey_ReleaseOnErrorAndDeletingConflict(t *testing.T) {
	h, r, db := setupIdempotencyTest(t)

	// 1. Failing multipart upload releases claim so key can be retried
	badReq := httptest.NewRequest(http.MethodPost, "/api/database/"+db.ID.String()+"/entry", bytes.NewBufferString("not-multipart"))
	badReq.SetPathValue("database_id", db.ID.String())
	badReq.Header.Set("Content-Type", "multipart/form-data; boundary=missing")
	badReq.Header.Set("Idempotency-Key", "retry-after-fail")
	badReq = badReq.WithContext(context.WithValue(badReq.Context(), utils.UserKey, &repo.User{Username: "tester"}))

	recBad := httptest.NewRecorder()
	h.PostEntry(recBad, badReq)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d", recBad.Code)
	}

	// Same key should succeed cleanly now because defer released it
	goodReq := makeMultipartUploadRequest(t, db.ID, "ok.jpg", "retry-after-fail")
	recGood := httptest.NewRecorder()
	h.PostEntry(recGood, goodReq)
	if recGood.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created after released claim, got %d: %s", recGood.Code, recGood.Body.String())
	}

	var created entryhandler.EntryResponse
	if err := json.NewDecoder(recGood.Body).Decode(&created); err != nil {
		t.Fatalf("decode: %v", err)
	}

	// 2. Entry in deleting state -> 409 Conflict
	if err := r.UpdateEntriesStatus(context.Background(), db.ID, []int64{created.EntryID}, repo.EntryStatusDeleting); err != nil {
		t.Fatalf("UpdateEntriesStatus: %v", err)
	}
	replayDeleting := makeMultipartUploadRequest(t, db.ID, "ok.jpg", "retry-after-fail")
	recDeleting := httptest.NewRecorder()
	h.PostEntry(recDeleting, replayDeleting)
	if recDeleting.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when entry is deleting, got %d: %s", recDeleting.Code, recDeleting.Body.String())
	}

	// 3. Entry in processing state -> 200 PartialEntryResponse (no filesize/media_fields)
	if err := r.UpdateEntriesStatus(context.Background(), db.ID, []int64{created.EntryID}, repo.EntryStatusProcessing); err != nil {
		t.Fatalf("UpdateEntriesStatus processing: %v", err)
	}
	replayProc := makeMultipartUploadRequest(t, db.ID, "ok.jpg", "retry-after-fail")
	recProc := httptest.NewRecorder()
	h.PostEntry(recProc, replayProc)
	if recProc.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for processing replay, got %d: %s", recProc.Code, recProc.Body.String())
	}
	if recProc.Header().Get("X-MediaHub-Idempotency-Replayed") != "true" {
		t.Fatalf("expected X-MediaHub-Idempotency-Replayed=true on partial replay")
	}
	var rawMap map[string]any
	if err := json.NewDecoder(recProc.Body).Decode(&rawMap); err != nil {
		t.Fatalf("decode partial replay: %v", err)
	}
	if rawMap["status"] != "processing" {
		t.Fatalf("expected status=processing, got %v", rawMap["status"])
	}
	if _, hasMedia := rawMap["media_fields"]; hasMedia {
		t.Fatalf("expected PartialEntryResponse without media_fields, got %v", rawMap)
	}

	// 4. Multiple Idempotency-Key headers -> 400 Bad Request
	dupReq := makeMultipartUploadRequest(t, db.ID, "ok.jpg", "first-key")
	dupReq.Header.Add("Idempotency-Key", "second-key")
	recDup := httptest.NewRecorder()
	h.PostEntry(recDup, dupReq)
	if recDup.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for multiple Idempotency-Key headers, got %d: %s", recDup.Code, recDup.Body.String())
	}
}
