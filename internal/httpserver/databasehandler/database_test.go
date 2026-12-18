package databasehandler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mediahub_oss/internal/httpserver/utils"
	"mediahub_oss/internal/media"
	"mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
	"mediahub_oss/internal/shared/ulid"
	"mediahub_oss/internal/storage"
)

type spyDatabaseRepo struct {
	repository.Repository
	called bool
}

func (r *spyDatabaseRepo) GetDatabase(ctx context.Context, dbID repository.ULID) (repository.Database, error) {
	r.called = true
	return repository.Database{}, nil
}

func (r *spyDatabaseRepo) DeleteDatabase(ctx context.Context, dbID repository.ULID) error {
	r.called = true
	return nil
}

type spyDatabaseStorage struct {
	storage.StorageProvider
	called bool
}

func (s *spyDatabaseStorage) DeleteDatabase(ctx context.Context, dbID ulid.ULID) error {
	s.called = true
	return nil
}

func TestDeleteDatabase_InvalidDatabaseIDReturns400WithoutTouchingStorageOrRepo(t *testing.T) {
	for _, badID := range []string{"previews", "..", ".", `foo\bar`} {
		t.Run(badID, func(t *testing.T) {
			spyRepo := &spyDatabaseRepo{}
			spyStorage := &spyDatabaseStorage{}
			h := &DatabaseHandler{
				Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
				Repo:    spyRepo,
				Storage: spyStorage,
			}

			req := httptest.NewRequest(http.MethodDelete, "/api/database/invalid", nil)
			req.SetPathValue("database_id", badID)
			req = req.WithContext(context.WithValue(req.Context(), utils.UserKey, &repository.User{Username: "admin", IsAdmin: true}))
			rec := httptest.NewRecorder()

			h.DeleteDatabase(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400 for %q, got %d: %s", badID, rec.Code, rec.Body.String())
			}
			var errResp utils.ErrorResponse
			if err := json.NewDecoder(rec.Body).Decode(&errResp); err != nil {
				t.Fatalf("failed to decode JSON error response for %q: %v", badID, err)
			}
			if errResp.Error != "Invalid database_id path parameter" {
				t.Fatalf("unexpected error message for %q: %q", badID, errResp.Error)
			}
			if spyRepo.called {
				t.Fatalf("expected repo not to be called for invalid database_id %q", badID)
			}
			if spyStorage.called {
				t.Fatalf("expected storage not to be called for invalid database_id %q", badID)
			}
		})
	}
}

func TestDatabaseHousekeepingValidationAndBodyLimits(t *testing.T) {
	dbID := "01HGFB9Z5W7ABCDEFGHJKMNPQR"
	spyRepo := &spyDatabaseRepo{}
	h := &DatabaseHandler{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Repo:   spyRepo,
	}

	malformedPayloads := []struct {
		name string
		hk   HousekeepingPayload
	}{
		{"invalid interval", HousekeepingPayload{Interval: "bad", DiskSpace: "100G", MaxAge: "30d"}},
		{"invalid disk_space unit", HousekeepingPayload{Interval: "1h", DiskSpace: "100XB", MaxAge: "30d"}},
		{"invalid max_age unit", HousekeepingPayload{Interval: "1h", DiskSpace: "100G", MaxAge: "30weeks"}},
	}

	for _, tc := range malformedPayloads {
		t.Run("CreateDatabase "+tc.name+" returns 400", func(t *testing.T) {
			spyRepo.called = false
			payload := DatabaseCreatePayload{
				Name:         "test_db",
				Housekeeping: tc.hk,
			}
			body, _ := json.Marshal(payload)
			req := httptest.NewRequest(http.MethodPost, "/api/database", bytes.NewReader(body))
			req = req.WithContext(context.WithValue(req.Context(), utils.UserKey, &repository.User{Username: "admin", IsAdmin: true}))
			rec := httptest.NewRecorder()

			h.CreateDatabase(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 Bad Request, got %d: %s", rec.Code, rec.Body.String())
			}
		})

		t.Run("UpdateDatabase "+tc.name+" returns 400", func(t *testing.T) {
			payload := DatabaseUpdatePayload{
				Name:         "test_db",
				Housekeeping: tc.hk,
			}
			body, _ := json.Marshal(payload)
			req := httptest.NewRequest(http.MethodPut, "/api/database/"+dbID, bytes.NewReader(body))
			req.SetPathValue("database_id", dbID)
			req = req.WithContext(context.WithValue(req.Context(), utils.UserKey, &repository.User{Username: "admin", IsAdmin: true}))
			rec := httptest.NewRecorder()

			h.UpdateDatabase(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 Bad Request, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}

	t.Run("valid housekeeping aliases 100GB and 30days parse cleanly", func(t *testing.T) {
		hk, err := (HousekeepingPayload{Interval: "1h", DiskSpace: "100GB", MaxAge: "30days"}).toModel()
		if err != nil {
			t.Fatalf("expected valid aliases to succeed, got %v", err)
		}
		if hk.DiskSpace != 100*(1<<30) {
			t.Fatalf("unexpected disk space: %d", hk.DiskSpace)
		}
	})

	t.Run("oversized JSON bodies return 413 across database endpoints", func(t *testing.T) {
		oversized := strings.Repeat("a", int(utils.MaxJSONBodyBytes)+16)
		bigBody := `{"name":"` + oversized + `"}`

		req1 := httptest.NewRequest(http.MethodPost, "/api/database", strings.NewReader(bigBody))
		req1 = req1.WithContext(context.WithValue(req1.Context(), utils.UserKey, &repository.User{Username: "admin", IsAdmin: true}))
		rec1 := httptest.NewRecorder()
		h.CreateDatabase(rec1, req1)
		if rec1.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("CreateDatabase expected 413, got %d", rec1.Code)
		}

		req2 := httptest.NewRequest(http.MethodPut, "/api/database/"+dbID, strings.NewReader(bigBody))
		req2.SetPathValue("database_id", dbID)
		req2 = req2.WithContext(context.WithValue(req2.Context(), utils.UserKey, &repository.User{Username: "admin", IsAdmin: true}))
		rec2 := httptest.NewRecorder()
		h.UpdateDatabase(rec2, req2)
		if rec2.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("UpdateDatabase expected 413, got %d", rec2.Code)
		}

		req3 := httptest.NewRequest(http.MethodPost, "/api/database/"+dbID+"/field", strings.NewReader(bigBody))
		req3.SetPathValue("database_id", dbID)
		rec3 := httptest.NewRecorder()
		h.AddField(rec3, req3)
		if rec3.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("AddField expected 413, got %d", rec3.Code)
		}

		req4 := httptest.NewRequest(http.MethodPatch, "/api/database/"+dbID+"/field/1", strings.NewReader(bigBody))
		req4.SetPathValue("database_id", dbID)
		req4.SetPathValue("field_id", "1")
		rec4 := httptest.NewRecorder()
		h.UpdateField(rec4, req4)
		if rec4.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("UpdateField expected 413, got %d", rec4.Code)
		}
	})
}

type noopDatabaseAuditor struct{}

func (n *noopDatabaseAuditor) Log(_ context.Context, _, _, _ string, _ map[string]any) {}
func (n *noopDatabaseAuditor) Close() error                                            { return nil }

type mockDBMediaConverter struct {
	media.MediaConverter
	ffmpegAvailable bool
}

func (m *mockDBMediaConverter) IsFFmpegAvailable() bool {
	return m.ffmpegAvailable
}

func (m *mockDBMediaConverter) GetOutputMimeTypes(mt repository.MediaType) []string {
	switch mt {
	case repository.MediaTypeImage:
		return []string{"image/webp", "image/jpeg"}
	case repository.MediaTypeAudio:
		return []string{"audio/flac", "audio/mpeg"}
	case repository.MediaTypeVideo:
		return []string{"video/mp4"}
	default:
		return nil
	}
}

func TestDatabaseConfigDefaultsAndValidation(t *testing.T) {
	ctx := context.Background()
	r, err := sqlite.NewRepository(":memory:")
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}
	defer r.Close()
	if err := r.MigrateUp(ctx); err != nil {
		t.Fatalf("MigrateUp: %v", err)
	}

	h := &DatabaseHandler{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auditor:        &noopDatabaseAuditor{},
		Repo:           r,
		MediaConverter: &mockDBMediaConverter{ffmpegAvailable: true},
	}

	postDB := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/database", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), utils.UserKey, &repository.User{Username: "admin", IsAdmin: true}))
		rec := httptest.NewRecorder()
		h.CreateDatabase(rec, req)
		return rec
	}

	// 1. Omitted config applies defaults (all allowed=true, create_preview=true, auto_conversion="")
	rec := postDB(`{"name":"defaults_db"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for defaults_db, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp DatabaseResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.Config.Image.Allowed || !resp.Config.Image.CreatePreview || resp.Config.Image.AutoConversion != "" ||
		!resp.Config.Audio.Allowed || !resp.Config.Audio.CreatePreview ||
		!resp.Config.Video.Allowed || !resp.Config.Video.CreatePreview ||
		!resp.Config.Generic.Allowed {
		t.Fatalf("unexpected default config response: %+v", resp.Config)
	}

	// 2. Partial config overrides + normalized auto_conversion succeed
	recValid := postDB(`{
		"name":"partial_db",
		"config":{
			"image":{"allowed":true,"create_preview":false,"auto_conversion":"webp"},
			"audio":{"auto_conversion":"audio/flac"},
			"generic":{"allowed":false}
		}
	}`)
	if recValid.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for partial_db, got %d: %s", recValid.Code, recValid.Body.String())
	}
	var partialResp DatabaseResponse
	_ = json.NewDecoder(recValid.Body).Decode(&partialResp)
	if partialResp.Config.Image.AutoConversion != "image/webp" || partialResp.Config.Image.CreatePreview ||
		partialResp.Config.Audio.AutoConversion != "audio/flac" || !partialResp.Config.Audio.Allowed ||
		partialResp.Config.Generic.Allowed {
		t.Fatalf("unexpected partial config response: %+v", partialResp.Config)
	}

	// 3. Invalid config validation cases -> 400 Bad Request
	invalidPayloads := map[string]string{
		"unknown config key":            `{"name":"bad1","config":{"unknown":{"allowed":true}}}`,
		"unknown sub-key in image":      `{"name":"bad2","config":{"image":{"bogus":true}}}`,
		"generic create_preview=true":   `{"name":"bad3","config":{"generic":{"create_preview":true}}}`,
		"generic auto_conversion nonmt": `{"name":"bad4","config":{"generic":{"auto_conversion":"image/webp"}}}`,
		"unsupported mime for audio":    `{"name":"bad5","config":{"audio":{"auto_conversion":"image/webp"}}}`,
	}
	for label, body := range invalidPayloads {
		badRec := postDB(body)
		if badRec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400 Bad Request, got %d: %s", label, badRec.Code, badRec.Body.String())
		}
	}

	// 4. Non-empty auto_conversion rejected when FFmpeg unavailable
	h.MediaConverter = &mockDBMediaConverter{ffmpegAvailable: false}
	noFfmpegRec := postDB(`{"name":"no_ffmpeg","config":{"image":{"auto_conversion":"image/webp"}}}`)
	if noFfmpegRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request when FFmpeg unavailable, got %d: %s", noFfmpegRec.Code, noFfmpegRec.Body.String())
	}

	// 5. UpdateDatabase preserves omitted config blocks/fields on existing DB
	h.MediaConverter = &mockDBMediaConverter{ffmpegAvailable: true}
	putReq := httptest.NewRequest(http.MethodPut, "/api/database/"+partialResp.ID, strings.NewReader(`{
		"name":"partial_db",
		"config":{"video":{"allowed":false}}
	}`))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.SetPathValue("database_id", partialResp.ID)
	putReq = putReq.WithContext(context.WithValue(putReq.Context(), utils.UserKey, &repository.User{Username: "admin", IsAdmin: true}))
	putRec := httptest.NewRecorder()
	h.UpdateDatabase(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on UpdateDatabase, got %d: %s", putRec.Code, putRec.Body.String())
	}
	var updatedResp DatabaseResponse
	_ = json.NewDecoder(putRec.Body).Decode(&updatedResp)
	if updatedResp.Config.Image.AutoConversion != "image/webp" || updatedResp.Config.Image.CreatePreview ||
		updatedResp.Config.Audio.AutoConversion != "audio/flac" || updatedResp.Config.Generic.Allowed ||
		updatedResp.Config.Video.Allowed {
		t.Fatalf("expected UpdateDatabase to preserve omitted fields while disabling video: %+v", updatedResp.Config)
	}

	// 6. Duplicate custom field names in CreateDatabase rejected with 400 Bad Request
	dupCFRec := postDB(`{
		"name":"dup_cf_db",
		"custom_fields":[
			{"name":"Tag","type":"TEXT"},
			{"name":"tag","type":"TEXT"}
		]
	}`)
	if dupCFRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for duplicate custom_fields, got %d: %s", dupCFRec.Code, dupCFRec.Body.String())
	}
}
