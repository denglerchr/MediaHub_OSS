package sqlite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

func setupShareLinkTestDB(t *testing.T) (*SQLiteRepository, repo.Database) {
	t.Helper()
	ctx := context.Background()
	r, err := NewRepository(":memory:")
	if err != nil {
		t.Fatalf("failed to create sqlite repo: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	if err := r.MigrateUp(ctx); err != nil {
		t.Fatalf("failed to migrate up: %v", err)
	}

	db, err := r.CreateDatabase(ctx, repo.Database{
		Name:   "share_test_db",
		Config: repo.DefaultDatabaseConfig(),
	})
	if err != nil {
		t.Fatalf("failed to create db: %v", err)
	}
	return r, db
}

func TestShareLinks_CRUDExpiryAndCascade(t *testing.T) {
	ctx := context.Background()
	r, db := setupShareLinkTestDB(t)

	tok1 := strings.Repeat("a", 64)
	tok2 := strings.Repeat("b", 64)
	future := time.Now().Add(24 * time.Hour).Truncate(time.Millisecond)
	past := time.Now().Add(-time.Hour).Truncate(time.Millisecond)

	// 1. Create active share link
	created, err := r.CreateDatabaseShareLink(ctx, repo.DatabaseShareLink{
		DatabaseID: db.ID,
		Name:       "Birdcam",
		Token:      tok1,
		ExpiresAt:  future,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseShareLink failed: %v", err)
	}
	if created.ID.IsZero() || created.CreatedAt.IsZero() || !created.LastUsedAt.IsZero() {
		t.Fatalf("unexpected created link metadata: %+v", created)
	}

	// 2. Duplicate active name returns ErrConflict
	_, err = r.CreateDatabaseShareLink(ctx, repo.DatabaseShareLink{
		DatabaseID: db.ID,
		Name:       "Birdcam",
		Token:      tok2,
		ExpiresAt:  future,
	})
	if !errors.Is(err, customerrors.ErrConflict) {
		t.Fatalf("expected ErrConflict for duplicate active name, got %v", err)
	}

	// 3. Get by ID and by token succeed
	got, err := r.GetDatabaseShareLink(ctx, db.ID, created.ID)
	if err != nil || got.Token != tok1 {
		t.Fatalf("GetDatabaseShareLink failed: got=%+v err=%v", got, err)
	}
	gotTok, err := r.GetDatabaseShareLinkByToken(ctx, tok1)
	if err != nil || gotTok.ID != created.ID {
		t.Fatalf("GetDatabaseShareLinkByToken failed: got=%+v err=%v", gotTok, err)
	}

	// 4. Create expired link directly; Get/List must exclude it and housekeeping deletes it
	expired, err := r.CreateDatabaseShareLink(ctx, repo.DatabaseShareLink{
		DatabaseID: db.ID,
		Name:       "ExpiredOne",
		Token:      tok2,
		ExpiresAt:  past,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseShareLink(expired) failed: %v", err)
	}
	if _, err := r.GetDatabaseShareLink(ctx, db.ID, expired.ID); !errors.Is(err, customerrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for expired share link, got %v", err)
	}
	if _, err := r.GetDatabaseShareLinkByToken(ctx, tok2); !errors.Is(err, customerrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for expired token, got %v", err)
	}
	list, err := r.ListDatabaseShareLinks(ctx, db.ID)
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("expected only active link in list, got %+v err=%v", list, err)
	}

	// 5. Reusing an expired link's name succeeds because Create purges expired links for the DB
	reused, err := r.CreateDatabaseShareLink(ctx, repo.DatabaseShareLink{
		DatabaseID: db.ID,
		Name:       "ExpiredOne",
		Token:      strings.Repeat("c", 64),
		ExpiresAt:  future,
	})
	if err != nil {
		t.Fatalf("expected expired name reuse to succeed, got %v", err)
	}

	// 6. UpdateDatabaseShareLink updates name and expires_at, rejects duplicate active name
	reused.Name = "Birdcam"
	if _, err := r.UpdateDatabaseShareLink(ctx, reused); !errors.Is(err, customerrors.ErrConflict) {
		t.Fatalf("expected ErrConflict on rename collision, got %v", err)
	}
	newExp := time.Now().Add(48 * time.Hour).Truncate(time.Millisecond)
	reused.Name = "Renamed"
	reused.ExpiresAt = newExp
	updated, err := r.UpdateDatabaseShareLink(ctx, reused)
	if err != nil || updated.Name != "Renamed" || !updated.ExpiresAt.Equal(newExp) {
		t.Fatalf("UpdateDatabaseShareLink failed: got=%+v err=%v", updated, err)
	}

	// 7. UpdateDatabaseShareLinkLastUsed sets last_used_at monotonically (older timestamp does not regress)
	if err := r.UpdateDatabaseShareLinkLastUsed(ctx, created.ID, 5*time.Second); err != nil {
		t.Fatalf("UpdateDatabaseShareLinkLastUsed failed: %v", err)
	}
	gotAfterUse, err := r.GetDatabaseShareLink(ctx, db.ID, created.ID)
	if err != nil || gotAfterUse.LastUsedAt.IsZero() {
		t.Fatalf("expected non-zero LastUsedAt, got %+v err=%v", gotAfterUse, err)
	}
	if err := r.UpdateDatabaseShareLinkLastUsed(ctx, created.ID, 60*time.Second); err != nil {
		t.Fatalf("UpdateDatabaseShareLinkLastUsed (older) failed: %v", err)
	}
	gotAfterOlder, err := r.GetDatabaseShareLink(ctx, db.ID, created.ID)
	if err != nil || !gotAfterOlder.LastUsedAt.Equal(gotAfterUse.LastUsedAt) {
		t.Fatalf("expected LastUsedAt not to regress: before=%v after=%v err=%v", gotAfterUse.LastUsedAt, gotAfterOlder.LastUsedAt, err)
	}

	// 8. DeleteExpiredDatabaseShareLinks purges expired rows globally
	_, err = r.CreateDatabaseShareLink(ctx, repo.DatabaseShareLink{
		DatabaseID: db.ID,
		Name:       "SweepMe",
		Token:      strings.Repeat("d", 64),
		ExpiresAt:  past,
	})
	if err != nil {
		t.Fatalf("create SweepMe failed: %v", err)
	}
	swept, err := r.DeleteExpiredDatabaseShareLinks(ctx)
	if err != nil || swept != 1 {
		t.Fatalf("expected 1 swept link, got %d err=%v", swept, err)
	}

	// 9. DeleteDatabaseShareLink removes single link
	if err := r.DeleteDatabaseShareLink(ctx, db.ID, updated.ID); err != nil {
		t.Fatalf("DeleteDatabaseShareLink failed: %v", err)
	}
	if err := r.DeleteDatabaseShareLink(ctx, db.ID, updated.ID); !errors.Is(err, customerrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound deleting already-deleted link, got %v", err)
	}

	// 10. Deleting the database cascades and deletes remaining share links
	if err := r.DeleteDatabase(ctx, db.ID); err != nil {
		t.Fatalf("DeleteDatabase failed: %v", err)
	}
	if _, err := r.GetDatabaseShareLinkByToken(ctx, tok1); !errors.Is(err, customerrors.ErrNotFound) {
		t.Fatalf("expected cascaded delete for tok1, got %v", err)
	}
}
