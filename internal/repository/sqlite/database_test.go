package sqlite_test

import (
	"context"
	"testing"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlite"
)

func TestGetDatabases_DeterministicAlphabeticalOrder(t *testing.T) {
	ctx := context.Background()

	r, err := sqlite.NewRepository(":memory:")
	if err != nil {
		t.Fatalf("failed to create repo: %v", err)
	}
	defer r.Close()

	if err := r.MigrateUp(ctx); err != nil {
		t.Fatalf("failed to run migrations: %v", err)
	}

	inputNames := []string{"zeta", "Alpha", "beta", "alpha_two"}
	var alphaDB repo.Database
	for _, name := range inputNames {
		created, err := r.CreateDatabase(ctx, repo.Database{
			Name:   name,
			Config: repo.DefaultDatabaseConfig(),
		})
		if err != nil {
			t.Fatalf("failed to create database %q: %v", name, err)
		}
		if name == "Alpha" {
			alphaDB = created
		}
	}

	expected := []string{"Alpha", "alpha_two", "beta", "zeta"}
	assertOrder := func(dbs []repo.Database) {
		t.Helper()
		if len(dbs) != len(expected) {
			t.Fatalf("expected %d databases, got %d", len(expected), len(dbs))
		}
		for i, want := range expected {
			if dbs[i].Name != want {
				t.Fatalf("index %d: expected %q, got %q", i, want, dbs[i].Name)
			}
		}
	}

	dbs, err := r.GetDatabases(ctx)
	if err != nil {
		t.Fatalf("GetDatabases failed: %v", err)
	}
	assertOrder(dbs)

	if err := r.UpdateDatabaseStats(ctx, alphaDB.ID, repo.DatabaseStats{
		EntryCount:          5,
		TotalDiskSpaceBytes: 2048,
	}); err != nil {
		t.Fatalf("UpdateDatabaseStats failed: %v", err)
	}

	dbsAfterStats, err := r.GetDatabases(ctx)
	if err != nil {
		t.Fatalf("GetDatabases after stats update failed: %v", err)
	}
	assertOrder(dbsAfterStats)
}
