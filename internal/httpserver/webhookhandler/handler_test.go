package webhookhandler_test

import (
	"bytes"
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

	"mediahub_oss/internal/httpserver/utils"
	"mediahub_oss/internal/httpserver/webhookhandler"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/shared/ulid"
	"mediahub_oss/internal/webhooks"
)

type recordingAuditor struct {
	events []string
	last   map[string]any
}

func (a *recordingAuditor) Log(_ context.Context, action, _, _ string, details map[string]any) {
	a.events = append(a.events, action)
	a.last = details
}

func setupWebhookHandler(t *testing.T, allowedHosts []string) (*webhookhandler.WebhookHandler, *sqlite.SQLiteRepository, *recordingAuditor, repo.Database) {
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

	db, err := r.CreateDatabase(ctx, repo.Database{
		Name:   "inspections",
		Config: repo.DefaultDatabaseConfig(),
		CustomFields: []repo.CustomFieldDef{
			{Name: "anomaly", Type: repo.CustomFieldTypeBoolean},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}

	policy, err := outbound.NewHostPolicy(allowedHosts)
	if err != nil {
		t.Fatalf("NewHostPolicy: %v", err)
	}
	disp := webhooks.NewDispatcher(r, logger, webhooks.Config{
		HostPolicy:     policy,
		Timeout:        2 * time.Second,
		MaxConcurrency: 1,
		QueueSize:      16,
	})
	aud := &recordingAuditor{}

	h := &webhookhandler.WebhookHandler{
		Logger:     logger,
		Auditor:    aud,
		Repo:       r,
		HostPolicy: policy,
		Dispatcher: disp,
	}
	return h, r, aud, db
}

func reqWithUser(method, target, body string, params map[string]string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range params {
		req.SetPathValue(k, v)
	}
	return req.WithContext(context.WithValue(req.Context(), utils.UserKey, &repo.User{Username: "admin", IsAdmin: true}))
}

func TestWebhookHandler_DisabledReturns503ForMutationsAndTest(t *testing.T) {
	h, r, _, db := setupWebhookHandler(t, nil)

	// Seed an existing webhook directly in repo to test GET/DELETE/PATCH/test behavior when disabled
	wh, err := r.CreateDatabaseWebhook(context.Background(), repo.DatabaseWebhook{
		ID:         ulid.New(),
		DatabaseID: db.ID,
		Name:       "existing",
		URL:        "https://hooks.internal/a",
		Events:     repo.WebhookEventEntryReady,
		Headers:    map[string]string{"X-Secret": "super-secret"},
		Enabled:    true,
	})
	if err != nil {
		t.Fatalf("seed webhook: %v", err)
	}

	// GET list -> 200 OK
	rec := httptest.NewRecorder()
	h.ListWebhooks(rec, reqWithUser(http.MethodGet, "/", "", map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET list when disabled, got %d", rec.Code)
	}

	// GET single -> 200 OK
	rec = httptest.NewRecorder()
	h.GetWebhook(rec, reqWithUser(http.MethodGet, "/", "", map[string]string{"database_id": db.ID.String(), "webhookID": wh.ID.String()}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET single when disabled, got %d", rec.Code)
	}

	// POST -> 503
	rec = httptest.NewRecorder()
	h.CreateWebhook(rec, reqWithUser(http.MethodPost, "/", `{"name":"x","url":"https://hooks.internal/x"}`, map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 POST when disabled, got %d", rec.Code)
	}

	// PATCH -> 503
	rec = httptest.NewRecorder()
	h.PatchWebhook(rec, reqWithUser(http.MethodPatch, "/", `{"enabled":false}`, map[string]string{"database_id": db.ID.String(), "webhookID": wh.ID.String()}))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 PATCH when disabled, got %d", rec.Code)
	}

	// POST /test -> 503
	rec = httptest.NewRecorder()
	h.TestWebhook(rec, reqWithUser(http.MethodPost, "/", "", map[string]string{"database_id": db.ID.String(), "webhookID": wh.ID.String()}))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 test when disabled, got %d", rec.Code)
	}

	// DELETE -> 200 OK
	rec = httptest.NewRecorder()
	h.DeleteWebhook(rec, reqWithUser(http.MethodDelete, "/", "", map[string]string{"database_id": db.ID.String(), "webhookID": wh.ID.String()}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 DELETE when disabled, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestWebhookHandler_CRUD_Validation_And_Test(t *testing.T) {
	var receivedEvent string
	var receivedWebhookID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedWebhookID = r.Header.Get("webhook-id")
		var payload webhooks.Payload
		if err := json.NewDecoder(r.Body).Decode(&payload); err == nil {
			receivedEvent = payload.Event
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	h, _, aud, db := setupWebhookHandler(t, []string{u.Hostname()})

	// 1. Invalid reserved header -> 400
	rec := httptest.NewRecorder()
	h.CreateWebhook(rec, reqWithUser(http.MethodPost, "/", `{
		"name":"bad-header",
		"url":"`+srv.URL+`",
		"headers":{"webhook-id":"override"}
	}`, map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for reserved header, got %d", rec.Code)
	}

	// 2. Invalid filter field -> 400
	rec = httptest.NewRecorder()
	h.CreateWebhook(rec, reqWithUser(http.MethodPost, "/", `{
		"name":"bad-filter",
		"url":"`+srv.URL+`",
		"filter":{"operator":"and","conditions":[{"field":"nonexistent","operator":"=","value":true}]}
	}`, map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown filter field, got %d", rec.Code)
	}

	// 3. Valid create -> 201
	rec = httptest.NewRecorder()
	h.CreateWebhook(rec, reqWithUser(http.MethodPost, "/", `{
		"name":"Anomaly Hook",
		"url":"`+srv.URL+`/hook",
		"events":["entry.ready","entry.updated"],
		"headers":{"X-Hook-Secret":"very-secret-token"},
		"filter":{"operator":"and","conditions":[{"field":"anomaly","operator":"=","value":true}]}
	}`, map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rec.Code, rec.Body.String())
	}

	var created webhookhandler.WebhookResponse
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if _, ok := aud.last["headers"]; ok {
		t.Fatalf("audit details must never log headers")
	}

	// 4. Duplicate name -> 409
	rec = httptest.NewRecorder()
	h.CreateWebhook(rec, reqWithUser(http.MethodPost, "/", `{
		"name":"Anomaly Hook",
		"url":"`+srv.URL+`/hook2"
	}`, map[string]string{"database_id": db.ID.String()}))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate name, got %d", rec.Code)
	}

	// 5. PATCH clearing filter via explicit null and disabling
	rec = httptest.NewRecorder()
	h.PatchWebhook(rec, reqWithUser(http.MethodPatch, "/", `{
		"enabled": false,
		"filter": null
	}`, map[string]string{"database_id": db.ID.String(), "webhookID": created.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 PATCH, got %d: %s", rec.Code, rec.Body.String())
	}
	var patched webhookhandler.WebhookResponse
	if err := json.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&patched); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if patched.Enabled || patched.Filter != nil {
		t.Fatalf("expected enabled=false and filter=nil, got enabled=%v filter=%v", patched.Enabled, patched.Filter)
	}

	// 6. Test webhook even when disabled -> 200 with success=true
	rec = httptest.NewRecorder()
	h.TestWebhook(rec, reqWithUser(http.MethodPost, "/", "", map[string]string{"database_id": db.ID.String(), "webhookID": created.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 test, got %d: %s", rec.Code, rec.Body.String())
	}
	var testResp webhookhandler.WebhookTestResponse
	if err := json.NewDecoder(rec.Body).Decode(&testResp); err != nil {
		t.Fatalf("decode test: %v", err)
	}
	if !testResp.Success || testResp.StatusCode != http.StatusOK || receivedEvent != "webhook.test" || receivedWebhookID == "" {
		t.Fatalf("unexpected test result: %+v, event=%s, id=%s", testResp, receivedEvent, receivedWebhookID)
	}

	// 7. PATCH with explicit "events": null returns 400 (not ignored or "Empty update payload")
	for _, body := range []string{`{"events": null}`, `{"enabled": true, "events": null}`} {
		rec = httptest.NewRecorder()
		h.PatchWebhook(rec, reqWithUser(http.MethodPatch, "/", body, map[string]string{"database_id": db.ID.String(), "webhookID": created.ID}))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for PATCH %s, got %d: %s", body, rec.Code, rec.Body.String())
		}
	}
}
