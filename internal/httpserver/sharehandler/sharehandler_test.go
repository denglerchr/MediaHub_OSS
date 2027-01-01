package sharehandler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"mediahub_oss/internal/httpserver/sharehandler"
	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
)

type captureAuditLogger struct {
	entries []capturedAudit
}

type capturedAudit struct {
	action   string
	actor    string
	resource string
	details  map[string]any
}

func (c *captureAuditLogger) Log(_ context.Context, action, actor, resource string, details map[string]any) {
	c.entries = append(c.entries, capturedAudit{
		action:   action,
		actor:    actor,
		resource: resource,
		details:  details,
	})
}

func setupShareHandlerTest(t *testing.T) (*sharehandler.ShareHandler, *captureAuditLogger, repo.Database) {
	t.Helper()
	ctx := context.Background()
	r, err := sqlite.NewRepository(":memory:")
	if err != nil {
		t.Fatalf("failed to create sqlite repo: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if err := r.MigrateUp(ctx); err != nil {
		t.Fatalf("failed to migrate up: %v", err)
	}
	db, err := r.CreateDatabase(ctx, repo.Database{
		Name:   "birdcam",
		Config: repo.DefaultDatabaseConfig(),
	})
	if err != nil {
		t.Fatalf("failed to create db: %v", err)
	}
	aud := &captureAuditLogger{}
	h := &sharehandler.ShareHandler{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auditor: aud,
		Repo:    r,
	}
	return h, aud, db
}

func withAdminUser(req *http.Request) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), utils.UserKey, &repo.User{
		Username: "admin",
		IsAdmin:  true,
	}))
}

func TestShareHandler_CRUDValidationAndAuditSafety(t *testing.T) {
	h, aud, db := setupShareHandlerTest(t)
	future := time.Now().Add(7 * 24 * time.Hour).UnixMilli()
	past := time.Now().Add(-time.Hour).UnixMilli()
	tooFar := time.Now().Add(366 * 24 * time.Hour).UnixMilli()

	// Validation failures on POST
	for _, tc := range []struct {
		name string
		body string
	}{
		{"blank name", `{"name":"   ","expires_at":` + int64Str(future) + `}`},
		{"too long name", `{"name":"` + strings.Repeat("x", 65) + `","expires_at":` + int64Str(future) + `}`},
		{"control char in name", `{"name":"bad\nname","expires_at":` + int64Str(future) + `}`},
		{"missing expiry", `{"name":"Birdcam"}`},
		{"past expiry", `{"name":"Birdcam","expires_at":` + int64Str(past) + `}`},
		{"over 365 days", `{"name":"Birdcam","expires_at":` + int64Str(tooFar) + `}`},
	} {
		req := withAdminUser(httptest.NewRequest(http.MethodPost, "/api/database/"+db.ID.String()+"/share", strings.NewReader(tc.body)))
		req.SetPathValue("database_id", db.ID.String())
		rec := httptest.NewRecorder()
		h.CreateShare(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Create valid share link
	createBody, _ := json.Marshal(map[string]any{
		"name":       "  Birdcam Public  ",
		"expires_at": future,
	})
	req := withAdminUser(httptest.NewRequest(http.MethodPost, "/api/database/"+db.ID.String()+"/share", bytes.NewReader(createBody)))
	req.SetPathValue("database_id", db.ID.String())
	rec := httptest.NewRecorder()
	h.CreateShare(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("CreateShare: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var created sharehandler.ShareLinkResponse
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode CreateShare response: %v", err)
	}
	if created.Name != "Birdcam Public" {
		t.Fatalf("expected trimmed name 'Birdcam Public', got %q", created.Name)
	}
	if !strings.HasPrefix(created.Token, "shr_") || len(created.Token) != 68 {
		t.Fatalf("expected 68-char shr_ token, got %q (len=%d)", created.Token, len(created.Token))
	}

	// Duplicate name -> 409
	dupReq := withAdminUser(httptest.NewRequest(http.MethodPost, "/api/database/"+db.ID.String()+"/share", bytes.NewReader(createBody)))
	dupReq.SetPathValue("database_id", db.ID.String())
	dupRec := httptest.NewRecorder()
	h.CreateShare(dupRec, dupReq)
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("duplicate CreateShare: expected 409, got %d", dupRec.Code)
	}

	// List returns the created link with token intact
	listReq := withAdminUser(httptest.NewRequest(http.MethodGet, "/api/database/"+db.ID.String()+"/shares", nil))
	listReq.SetPathValue("database_id", db.ID.String())
	listRec := httptest.NewRecorder()
	h.ListShares(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("ListShares: expected 200, got %d", listRec.Code)
	}
	var listed []sharehandler.ShareLinkResponse
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatalf("decode ListShares response: %v", err)
	}
	if len(listed) != 1 || listed[0].Token != created.Token {
		t.Fatalf("expected 1 listed link matching token, got %+v", listed)
	}

	// Get single link
	getReq := withAdminUser(httptest.NewRequest(http.MethodGet, "/api/database/"+db.ID.String()+"/share/"+created.ID.String(), nil))
	getReq.SetPathValue("database_id", db.ID.String())
	getReq.SetPathValue("share_id", created.ID.String())
	getRec := httptest.NewRecorder()
	h.GetShare(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GetShare: expected 200, got %d", getRec.Code)
	}

	// Empty PATCH payload -> 400
	emptyPatchReq := withAdminUser(httptest.NewRequest(http.MethodPatch, "/api/database/"+db.ID.String()+"/share/"+created.ID.String(), strings.NewReader(`{}`)))
	emptyPatchReq.SetPathValue("database_id", db.ID.String())
	emptyPatchReq.SetPathValue("share_id", created.ID.String())
	emptyPatchRec := httptest.NewRecorder()
	h.PatchShare(emptyPatchRec, emptyPatchReq)
	if emptyPatchRec.Code != http.StatusBadRequest {
		t.Fatalf("empty PatchShare: expected 400, got %d: %s", emptyPatchRec.Code, emptyPatchRec.Body.String())
	}

	// Patch name and expiry
	newExp := time.Now().Add(30 * 24 * time.Hour).UnixMilli()
	patchBody, _ := json.Marshal(map[string]any{
		"name":       "Garden Cam",
		"expires_at": newExp,
	})
	patchReq := withAdminUser(httptest.NewRequest(http.MethodPatch, "/api/database/"+db.ID.String()+"/share/"+created.ID.String(), bytes.NewReader(patchBody)))
	patchReq.SetPathValue("database_id", db.ID.String())
	patchReq.SetPathValue("share_id", created.ID.String())
	patchRec := httptest.NewRecorder()
	h.PatchShare(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PatchShare: expected 200, got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var patched sharehandler.ShareLinkResponse
	if err := json.NewDecoder(patchRec.Body).Decode(&patched); err != nil {
		t.Fatalf("decode PatchShare response: %v", err)
	}
	if patched.Name != "Garden Cam" || patched.ExpiresAt != newExp || patched.Token != created.Token {
		t.Fatalf("unexpected PatchShare response: %+v", patched)
	}

	// Delete link
	delReq := withAdminUser(httptest.NewRequest(http.MethodDelete, "/api/database/"+db.ID.String()+"/share/"+created.ID.String(), nil))
	delReq.SetPathValue("database_id", db.ID.String())
	delReq.SetPathValue("share_id", created.ID.String())
	delRec := httptest.NewRecorder()
	h.DeleteShare(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DeleteShare: expected 200, got %d", delRec.Code)
	}

	// Subsequent GET returns 404
	getReq2 := withAdminUser(httptest.NewRequest(http.MethodGet, "/api/database/"+db.ID.String()+"/share/"+created.ID.String(), nil))
	getReq2.SetPathValue("database_id", db.ID.String())
	getReq2.SetPathValue("share_id", created.ID.String())
	getRec2 := httptest.NewRecorder()
	h.GetShare(getRec2, getReq2)
	if getRec2.Code != http.StatusNotFound {
		t.Fatalf("GetShare after delete: expected 404, got %d", getRec2.Code)
	}

	// Audit log must contain create/update/delete and never expose raw token
	if len(aud.entries) != 3 {
		t.Fatalf("expected 3 audit entries, got %d: %+v", len(aud.entries), aud.entries)
	}
	rawSecret := strings.TrimPrefix(created.Token, "shr_")
	for _, entry := range aud.entries {
		b, _ := json.Marshal(entry.details)
		if strings.Contains(string(b), created.Token) || strings.Contains(string(b), rawSecret) {
			t.Fatalf("audit log entry %q leaked share token: %s", entry.action, string(b))
		}
	}
	if aud.entries[0].action != "database.share_create" || aud.entries[1].action != "database.share_update" || aud.entries[2].action != "database.share_delete" {
		t.Fatalf("unexpected audit actions: %+v", aud.entries)
	}

	// Unknown database returns 404 on ListShares
	unknownDB := "01HGFB9Z5W7ABCDEFGHJKMNPQR"
	unkReq := withAdminUser(httptest.NewRequest(http.MethodGet, "/api/database/"+unknownDB+"/shares", nil))
	unkReq.SetPathValue("database_id", unknownDB)
	unkRec := httptest.NewRecorder()
	h.ListShares(unkRec, unkReq)
	if unkRec.Code != http.StatusNotFound {
		t.Fatalf("ListShares unknown db: expected 404, got %d", unkRec.Code)
	}
	// Invalid ULID -> 400
	badReq := withAdminUser(httptest.NewRequest(http.MethodGet, "/api/database/not-a-ulid/shares", nil))
	badReq.SetPathValue("database_id", "not-a-ulid")
	badRec := httptest.NewRecorder()
	h.ListShares(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("ListShares invalid ulid: expected 400, got %d", badRec.Code)
	}
}

func int64Str(v int64) string {
	return strconv.FormatInt(v, 10)
}
