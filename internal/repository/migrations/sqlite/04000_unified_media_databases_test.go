package sqlitemigrations

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func seedLegacyDB3007(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dbID, name, contentType string,
	createPreview bool,
	autoConversion string,
	entriesDDL string,
	insertEntrySQL string,
) {
	t.Helper()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO databases (id, name, content_type, create_preview, auto_conversion, queued_count)
		VALUES (?, ?, ?, ?, ?, 0);`,
		dbID, name, contentType, createPreview, autoConversion,
	); err != nil {
		t.Fatalf("failed to insert legacy db %s: %v", name, err)
	}
	if _, err := db.ExecContext(ctx, entriesDDL); err != nil {
		t.Fatalf("failed to create entries table for %s: %v", name, err)
	}
	if insertEntrySQL != "" {
		if _, err := db.ExecContext(ctx, insertEntrySQL); err != nil {
			t.Fatalf("failed to seed entry for %s: %v", name, err)
		}
	}
}

func TestMigration04000_UnifiedMediaDatabases(t *testing.T) {
	ctx := context.Background()

	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatalf("failed to open in-memory db: %v", err)
	}
	defer db.Close()

	provider, err := NewProvider(db)
	if err != nil {
		t.Fatalf("failed to create migration provider: %v", err)
	}

	if _, err := provider.UpTo(ctx, 3007); err != nil {
		t.Fatalf("failed to migrate up to 3007: %v", err)
	}

	const (
		imgDB = "01HGFB9Z5W7ABCDEFGHJKMNP01"
		audDB = "01HGFB9Z5W7ABCDEFGHJKMNP02"
		vidDB = "01HGFB9Z5W7ABCDEFGHJKMNP03"
		filDB = "01HGFB9Z5W7ABCDEFGHJKMNP04"
	)

	seedLegacyDB3007(t, ctx, db, imgDB, "legacy_img", "image", true, "none",
		`CREATE TABLE "entries_`+imgDB+`" (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			timestamp BIGINT NOT NULL,
			created_at BIGINT NOT NULL,
			updated_at BIGINT NOT NULL,
			filesize INTEGER NOT NULL,
			preview_filesize INTEGER NOT NULL,
			filename TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1 CHECK(status IN (0, 1, 2, 3, 4)),
			width INTEGER NOT NULL,
			height INTEGER NOT NULL,
			mime_type TEXT NOT NULL,
			cf_0 TEXT,
			cf_1_lat REAL,
			cf_1_lng REAL
		);`,
		`INSERT INTO "entries_`+imgDB+`" (id, timestamp, created_at, updated_at, filesize, preview_filesize, filename, status, width, height, mime_type, cf_0, cf_1_lat, cf_1_lng)
		 VALUES (1, 1000, 1000, 1000, 500, 50, 'pic.jpg', 1, 1920, 1080, 'image/jpeg', 'sunset', 48.1, 11.5);`,
	)
	if _, err := db.ExecContext(ctx, `INSERT INTO database_custom_fields (database_id, field_id, name, type, is_indexed) VALUES (?, 0, 'caption', 'TEXT', 1), (?, 1, 'loc', 'COORDINATE', 1);`, imgDB, imgDB); err != nil {
		t.Fatalf("failed to seed custom fields for imgDB: %v", err)
	}

	seedLegacyDB3007(t, ctx, db, audDB, "legacy_aud", "audio", true, "audio/flac",
		`CREATE TABLE "entries_`+audDB+`" (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			timestamp BIGINT NOT NULL,
			created_at BIGINT NOT NULL,
			updated_at BIGINT NOT NULL,
			filesize INTEGER NOT NULL,
			preview_filesize INTEGER NOT NULL,
			filename TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1 CHECK(status IN (0, 1, 2, 3, 4)),
			duration REAL NOT NULL,
			channels INTEGER NOT NULL,
			mime_type TEXT NOT NULL
		);`,
		`INSERT INTO "entries_`+audDB+`" (id, timestamp, created_at, updated_at, filesize, preview_filesize, filename, status, duration, channels, mime_type)
		 VALUES (1, 2000, 2000, 2000, 900, 0, 'track.flac', 1, 123.5, 2, 'audio/flac');`,
	)

	seedLegacyDB3007(t, ctx, db, vidDB, "legacy_vid", "video", false, "video/mp4",
		`CREATE TABLE "entries_`+vidDB+`" (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			timestamp BIGINT NOT NULL,
			created_at BIGINT NOT NULL,
			updated_at BIGINT NOT NULL,
			filesize INTEGER NOT NULL,
			preview_filesize INTEGER NOT NULL,
			filename TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1 CHECK(status IN (0, 1, 2, 3, 4)),
			width INTEGER NOT NULL,
			height INTEGER NOT NULL,
			duration REAL NOT NULL,
			mime_type TEXT NOT NULL
		);`,
		`INSERT INTO "entries_`+vidDB+`" (id, timestamp, created_at, updated_at, filesize, preview_filesize, filename, status, width, height, duration, mime_type)
		 VALUES (1, 3000, 3000, 3000, 2048, 0, 'clip.mp4', 1, 1280, 720, 42.0, 'video/mp4');`,
	)

	seedLegacyDB3007(t, ctx, db, filDB, "legacy_file", "file", false, "",
		`CREATE TABLE "entries_`+filDB+`" (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			timestamp BIGINT NOT NULL,
			created_at BIGINT NOT NULL,
			updated_at BIGINT NOT NULL,
			filesize INTEGER NOT NULL,
			preview_filesize INTEGER NOT NULL,
			filename TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1 CHECK(status IN (0, 1, 2, 3, 4)),
			mime_type TEXT NOT NULL
		);`,
		`INSERT INTO "entries_`+filDB+`" (id, timestamp, created_at, updated_at, filesize, preview_filesize, filename, status, mime_type)
		 VALUES (1, 4000, 4000, 4000, 64, 0, 'doc.pdf', 1, 'application/pdf');`,
	)

	// Run 04000 migration
	if _, err := provider.UpTo(ctx, 4000); err != nil {
		t.Fatalf("failed to migrate up to 4000: %v", err)
	}

	// Verify legacy columns dropped from databases
	for _, legacyCol := range []string{"content_type", "create_preview", "auto_conversion"} {
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('databases') WHERE name = ?`, legacyCol).Scan(&count); err != nil {
			t.Fatalf("pragma_table_info failed: %v", err)
		}
		if count != 0 {
			t.Errorf("legacy column %q still exists on databases table", legacyCol)
		}
	}

	// Verify per-database config backfill
	checkDBConfig := func(id string, want [10]any) {
		t.Helper()
		var imgA, imgP, audA, audP, vidA, vidP, genA bool
		var imgC, audC, vidC string
		err := db.QueryRowContext(ctx, `
			SELECT image_allowed, image_create_preview, image_auto_conversion,
			       audio_allowed, audio_create_preview, audio_auto_conversion,
			       video_allowed, video_create_preview, video_auto_conversion,
			       generic_allowed
			FROM databases WHERE id = ?`, id).
			Scan(&imgA, &imgP, &imgC, &audA, &audP, &audC, &vidA, &vidP, &vidC, &genA)
		if err != nil {
			t.Fatalf("failed querying migrated db %s: %v", id, err)
		}
		got := [10]any{imgA, imgP, imgC, audA, audP, audC, vidA, vidP, vidC, genA}
		if got != want {
			t.Errorf("db %s config mismatch: got %+v, want %+v", id, got, want)
		}
	}

	checkDBConfig(imgDB, [10]any{true, true, "", false, false, "", false, false, "", false})
	checkDBConfig(audDB, [10]any{false, false, "", true, true, "audio/flac", false, false, "", false})
	checkDBConfig(vidDB, [10]any{false, false, "", false, false, "", true, false, "video/mp4", false})
	checkDBConfig(filDB, [10]any{false, false, "", false, false, "", false, false, "", true})

	// Verify migrated image entry (media_type=1, NULL duration/channels, preserved cf_0 & cf_1 coords)
	var mt int
	var w, h, ch sql.NullInt64
	var dur sql.NullFloat64
	var caption string
	var lat, lng float64
	if err := db.QueryRowContext(ctx, `SELECT media_type, width, height, duration, channels, cf_0, cf_1_lat, cf_1_lng FROM "entries_`+imgDB+`" WHERE id = 1`).
		Scan(&mt, &w, &h, &dur, &ch, &caption, &lat, &lng); err != nil {
		t.Fatalf("failed querying migrated img entry: %v", err)
	}
	if mt != 1 || !w.Valid || w.Int64 != 1920 || !h.Valid || h.Int64 != 1080 || dur.Valid || ch.Valid || caption != "sunset" || lat != 48.1 || lng != 11.5 {
		t.Errorf("unexpected migrated img entry: mt=%d w=%v h=%v dur=%v ch=%v caption=%q lat=%v lng=%v", mt, w, h, dur, ch, caption, lat, lng)
	}

	// Verify composite index (media_type, timestamp) and custom field indexes exist
	for _, dbID := range []string{imgDB, audDB, vidDB, filDB} {
		idxName := "idx_entries_" + dbID + "_media_type_time"
		var idxExists bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = ?)`, idxName).Scan(&idxExists); err != nil {
			t.Fatalf("index check failed: %v", err)
		}
		if !idxExists {
			t.Errorf("missing composite index %s", idxName)
		}
	}

	// Verify aud=2, vid=3, file=4 media_types and nullable fields
	for _, tc := range []struct {
		id     string
		wantMT int
	}{
		{audDB, 2},
		{vidDB, 3},
		{filDB, 4},
	} {
		var gotMT int
		if err := db.QueryRowContext(ctx, `SELECT media_type FROM "entries_`+tc.id+`" WHERE id = 1`).Scan(&gotMT); err != nil {
			t.Fatalf("failed querying media_type for %s: %v", tc.id, err)
		}
		if gotMT != tc.wantMT {
			t.Errorf("db %s media_type = %d, want %d", tc.id, gotMT, tc.wantMT)
		}
	}

	// Verify unified nullable insertion works on migrated table (e.g. inserting a generic entry into legacy_img)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO "entries_`+imgDB+`" (timestamp, created_at, updated_at, filesize, preview_filesize, filename, status, media_type, mime_type)
		VALUES (5000, 5000, 5000, 10, 0, 'readme.txt', 1, 4, 'text/plain');`); err != nil {
		t.Fatalf("failed inserting mixed-media generic row into migrated table: %v", err)
	}

	// Verify 04000 downgrade refuses when databases exist
	if _, err := provider.Down(ctx); err == nil {
		t.Fatalf("expected 04000 downgrade to fail on non-empty databases")
	}
}

func TestMigration04000_RejectsMediaTypeCustomFieldCollision(t *testing.T) {
	ctx := context.Background()

	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatalf("failed to open in-memory db: %v", err)
	}
	defer db.Close()

	provider, err := NewProvider(db)
	if err != nil {
		t.Fatalf("failed to create migration provider: %v", err)
	}

	if _, err := provider.UpTo(ctx, 3007); err != nil {
		t.Fatalf("failed to migrate up to 3007: %v", err)
	}

	const dbID = "01HGFB9Z5W7ABCDEFGHJKMNP99"
	seedLegacyDB3007(t, ctx, db, dbID, "colliding_db", "image", true, "",
		`CREATE TABLE "entries_`+dbID+`" (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			timestamp BIGINT NOT NULL,
			created_at BIGINT NOT NULL,
			updated_at BIGINT NOT NULL,
			filesize INTEGER NOT NULL,
			preview_filesize INTEGER NOT NULL,
			filename TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL DEFAULT 1,
			width INTEGER NOT NULL,
			height INTEGER NOT NULL,
			mime_type TEXT NOT NULL,
			cf_0 TEXT
		);`,
		"",
	)
	if _, err := db.ExecContext(ctx, `INSERT INTO database_custom_fields (database_id, field_id, name, type, is_indexed) VALUES (?, 0, ' Media_Type ', 'TEXT', 0);`, dbID); err != nil {
		t.Fatalf("failed inserting colliding custom field: %v", err)
	}

	_, err = provider.UpTo(ctx, 4000)
	if err == nil {
		t.Fatalf("expected 04000 migration to fail on media_type custom field collision, got nil")
	}
	if !strings.Contains(err.Error(), "media_type") {
		t.Errorf("unexpected error message: %v", err)
	}
}
