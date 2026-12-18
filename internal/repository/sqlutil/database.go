package sqlutil

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

// DatabaseSelectColumns lists the databases table columns matching ScanDatabaseRow.
var DatabaseSelectColumns = []string{
	"id", "name",
	"hk_interval", "hk_disk_space", "hk_max_age",
	"image_allowed", "image_create_preview", "image_auto_conversion",
	"audio_allowed", "audio_create_preview", "audio_auto_conversion",
	"video_allowed", "video_create_preview", "video_auto_conversion",
	"generic_allowed",
	"n_max_queued", "hk_last_run",
	"entry_count", "total_disk_space_bytes", "queued_count",
}

// ScanDatabaseRow maps a row from the databases table into a repository.Database.
func ScanDatabaseRow(s RowScanner) (repo.Database, error) {
	var db repo.Database
	var intervalMs, maxAgeMs, hkLastRun int64

	err := s.Scan(
		&db.ID,
		&db.Name,
		&intervalMs,
		&db.Housekeeping.DiskSpace,
		&maxAgeMs,
		&db.Config.Image.Allowed,
		&db.Config.Image.CreatePreview,
		&db.Config.Image.AutoConversion,
		&db.Config.Audio.Allowed,
		&db.Config.Audio.CreatePreview,
		&db.Config.Audio.AutoConversion,
		&db.Config.Video.Allowed,
		&db.Config.Video.CreatePreview,
		&db.Config.Video.AutoConversion,
		&db.Config.Generic.Allowed,
		&db.NMaxQueued,
		&hkLastRun,
		&db.Stats.EntryCount,
		&db.Stats.TotalDiskSpaceBytes,
		&db.Stats.QueuedCount,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repo.Database{}, customerrors.ErrNotFound
		}
		return repo.Database{}, fmt.Errorf("failed to scan row: %w", err)
	}

	db.Housekeeping.Interval = time.Duration(intervalMs) * time.Millisecond
	db.Housekeeping.MaxAge = time.Duration(maxAgeMs) * time.Millisecond
	if hkLastRun > 0 {
		db.Housekeeping.LastHkRun = time.UnixMilli(hkLastRun)
	}

	return db, nil
}
