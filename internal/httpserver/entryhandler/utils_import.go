package entryhandler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

const (
	maxImportUploadBytes            int64 = 2 << 30  // 2 GiB
	maxImportCSVBytes               int64 = 64 << 20 // 64 MiB
	maxImportMemberBytes            int64 = 2 << 30  // 2 GiB
	maxImportPreviewBytes           int64 = 16 << 20 // 16 MiB
	maxImportTotalUncompressedBytes int64 = 10 << 30 // 10 GiB
)

var (
	errImportLimitExceeded        = errors.New("import member uncompressed size limit exceeded")
	errImportArchiveLimitExceeded = errors.New("import archive total uncompressed size limit exceeded")
)

type importSizeLimits struct {
	csvBytes               int64
	memberBytes            int64
	previewBytes           int64
	totalUncompressedBytes int64
}

func defaultImportSizeLimits() importSizeLimits {
	return importSizeLimits{
		csvBytes:               maxImportCSVBytes,
		memberBytes:            maxImportMemberBytes,
		previewBytes:           maxImportPreviewBytes,
		totalUncompressedBytes: maxImportTotalUncompressedBytes,
	}
}

type boundedArchiveReader struct {
	r          io.Reader
	maxMember  int64
	memberRead int64
	totalRead  *int64
	maxTotal   int64
}

func (b *boundedArchiveReader) Read(p []byte) (int, error) {
	if b.memberRead >= b.maxMember {
		var probe [1]byte
		for range 8 {
			n, err := b.r.Read(probe[:])
			if n > 0 {
				return 0, fmt.Errorf("%w: member exceeds %d bytes", errImportLimitExceeded, b.maxMember)
			}
			if err != nil {
				return 0, err
			}
		}
		return 0, io.EOF
	}
	remainingTotal := b.maxTotal - *b.totalRead
	if remainingTotal <= 0 {
		var probe [1]byte
		for range 8 {
			n, err := b.r.Read(probe[:])
			if n > 0 {
				return 0, fmt.Errorf("%w: archive exceeds %d total bytes", errImportArchiveLimitExceeded, b.maxTotal)
			}
			if err != nil {
				return 0, err
			}
		}
		return 0, io.EOF
	}
	allowed := b.maxMember - b.memberRead
	if remainingTotal < allowed {
		allowed = remainingTotal
	}
	if int64(len(p)) > allowed {
		p = p[:allowed]
	}
	n, err := b.r.Read(p)
	b.memberRead += int64(n)
	*b.totalRead += int64(n)
	return n, err
}

// processImportJob handles the asynchronous extraction and database insertion for bulk imports.
func (h *EntryHandler) processImportJob(ctx context.Context, db repo.Database, username string, tempZipPath string, config ImportConfigPayload) {
	h.processImportJobWithLimits(ctx, db, username, tempZipPath, config, defaultImportSizeLimits())
}

func (h *EntryHandler) processImportJobWithLimits(ctx context.Context, db repo.Database, username string, tempZipPath string, config ImportConfigPayload, limits importSizeLimits) {
	defer os.Remove(tempZipPath)

	h.Logger.Info("Background import job started", "database_id", db.ID, "user", username, "mode", config.Mode)

	// 1. Open the ZIP archive
	zr, err := zip.OpenReader(tempZipPath)
	if err != nil {
		h.Logger.Error("Import failed: Could not open ZIP archive", "database_id", db.ID, "error", err)
		return
	}
	defer zr.Close()

	// 2. Index the ZIP contents and find CSV
	zipFiles, csvZipFile, err := h.indexZipContents(zr)
	if err != nil {
		h.Logger.Error("Import failed", "database_id", db.ID, "error", err)
		return
	}

	// 3. Open and Parse entries.csv with bounded streaming reader
	csvFile, err := csvZipFile.Open()
	if err != nil {
		h.Logger.Error("Import failed: Could not read entries.csv", "database_id", db.ID, "error", err)
		return
	}
	defer csvFile.Close()

	var totalBytesRead int64
	boundedCSV := &boundedArchiveReader{
		r:         csvFile,
		maxMember: limits.csvBytes,
		totalRead: &totalBytesRead,
		maxTotal:  limits.totalUncompressedBytes,
	}

	csvReader := csv.NewReader(boundedCSV)
	headers, err := csvReader.Read()
	if err != nil {
		h.Logger.Error("Import failed: Could not read CSV headers", "database_id", db.ID, "error", err)
		return
	}

	// 4. Validate Headers
	if err := h.validateCSVHeaders(headers); err != nil {
		h.Logger.Error("Import failed: CSV header validation", "database_id", db.ID, "error", err)
		return
	}

	// 5. Process Rows
	var successCount, skipCount, errorCount int
	defer func() {
		if successCount > 0 && ctx.Err() == nil && h.SyncNotifier != nil {
			h.SyncNotifier.Notify()
		}
	}()

	for rowNum := 2; ; rowNum++ {
		if ctx.Err() != nil {
			h.Logger.Info("Background import job cancelled", "database_id", db.ID, "error", ctx.Err())
			return
		}

		row, err := csvReader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, errImportLimitExceeded) || errors.Is(err, errImportArchiveLimitExceeded) {
				h.Logger.Error("Import aborted: entries.csv exceeded size limit", "database_id", db.ID, "row", rowNum, "error", err)
				return
			}
			h.Logger.Warn("Import warning: Could not read CSV row", "row", rowNum, "error", err)
			errorCount++
			continue
		}

		skipped, err := h.processImportRowWithLimits(ctx, db, rowNum, row, headers, config, zipFiles, &totalBytesRead, limits)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				h.Logger.Info("Background import job cancelled during row processing", "database_id", db.ID, "row", rowNum, "error", err)
				return
			}
			if errors.Is(err, errImportArchiveLimitExceeded) {
				h.Logger.Error("Import aborted: archive exceeded total uncompressed size limit", "database_id", db.ID, "row", rowNum, "error", err)
				return
			}
			// Check if we need a hard abort due to unmapped fields
			if errors.Is(err, customerrors.ErrUnmappedFieldAbort) {
				h.Logger.Error("Import aborted: Unmapped field encountered", "database_id", db.ID, "row", rowNum)
				return
			}
			h.Logger.Warn("Import warning: Failed to process row", "row", rowNum, "error", err)
			errorCount++
		} else if skipped {
			skipCount++
		} else {
			successCount++
		}
	}

	// 6. Log Summary
	h.Logger.Info("Background import job completed",
		"database_id", db.ID,
		"successful", successCount,
		"skipped", skipCount,
		"errors", errorCount,
	)
}

// -----------------------------------------------------------------------------
// Helper Functions
// -----------------------------------------------------------------------------

// indexZipContents maps the ZIP contents for O(1) lookups and locates the entries.csv file.
func (h *EntryHandler) indexZipContents(zr *zip.ReadCloser) (map[string]*zip.File, *zip.File, error) {
	zipFiles := make(map[string]*zip.File)
	var csvZipFile *zip.File

	for _, f := range zr.File {
		zipFiles[f.Name] = f
		if f.Name == "entries.csv" {
			csvZipFile = f
		}
	}

	if csvZipFile == nil {
		return nil, nil, errors.New("entries.csv not found in archive")
	}

	return zipFiles, csvZipFile, nil
}

// validateCSVHeaders ensures the standard headers exist in either the unified v4.0
// layout (with media_type) or the legacy v3.4 layout (without media_type).
func (h *EntryHandler) validateCSVHeaders(headers []string) error {
	prefix := []string{"id", "filename", "timestamp", "filesize", "previewsize", "mime_type"}
	if len(headers) < len(prefix)+1 {
		return errors.New("CSV has missing standard headers")
	}
	for i, expected := range prefix {
		if headers[i] != expected {
			return fmt.Errorf("invalid standard header format. Expected '%s', got '%s'", expected, headers[i])
		}
	}
	if len(headers) >= 8 && headers[6] == "media_type" && headers[7] == "status" {
		return nil
	}
	if headers[6] == "status" {
		return nil
	}
	return fmt.Errorf("invalid standard header format. Expected 'media_type' or 'status', got '%s'", headers[6])
}

// processImportRow coordinates the database and storage insertions for a single CSV row.
func (h *EntryHandler) processImportRow(ctx context.Context, db repo.Database, rowNum int, row []string, headers []string, config ImportConfigPayload, zipFiles map[string]*zip.File) (bool, error) {
	var totalBytesRead int64
	return h.processImportRowWithLimits(ctx, db, rowNum, row, headers, config, zipFiles, &totalBytesRead, defaultImportSizeLimits())
}

func (h *EntryHandler) processImportRowWithLimits(ctx context.Context, db repo.Database, rowNum int, row []string, headers []string, config ImportConfigPayload, zipFiles map[string]*zip.File, totalBytesRead *int64, limits importSizeLimits) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	hasMediaTypeCol := len(headers) >= 8 && headers[6] == "media_type" && headers[7] == "status"

	// 1. Parse Standard Fields
	entry, err := h.parseStandardFields(row, hasMediaTypeCol)
	if err != nil {
		return false, fmt.Errorf("invalid standard field format: %w", err)
	}
	if !db.Config.IsAllowed(entry.MediaType) {
		return false, fmt.Errorf("%w: media type %s is disallowed by database config", customerrors.ErrBadMimeType, entry.MediaType.String())
	}
	originalCSVId := entry.ID

	// 2. Determine Target ID & Mode Logic
	if config.Mode == "skip" {
		_, errCheck := h.Repo.GetEntry(ctx, db.ID, entry.ID)
		exists := errCheck == nil

		if exists {
			return true, nil // Skipped successfully
		}
	} else {
		entry.ID = 0 // Instructs the Repo to generate a new Auto-Increment ID
	}

	// 3. Map Custom Fields
	customFields, err := h.mapCustomFields(row, headers, hasMediaTypeCol, db, config)
	if err != nil {
		return false, err
	}
	entry.CustomFields = customFields

	// 4. Locate Files in ZIP (preferring sanitized export filename fallback if entry name had path separators)
	mainZipPath := fmt.Sprintf("files/%d_%s", originalCSVId, entry.FileName)
	previewZipPath := fmt.Sprintf("previews/%d.webp", originalCSVId)

	mainFileZipped, ok := zipFiles[mainZipPath]
	if !ok {
		sanitizedPath := fmt.Sprintf("files/%d_%s", originalCSVId, sanitizeZipEntryName(entry.FileName))
		if fallback, fallbackOk := zipFiles[sanitizedPath]; fallbackOk {
			mainFileZipped = fallback
			mainZipPath = sanitizedPath
			ok = true
		}
	}
	if !ok {
		return false, fmt.Errorf("main media file missing in archive: %s", mainZipPath)
	}

	// 5. Extract File to Temp Disk & Read Metadata
	// Create a temp file to allow seeking (required by ffprobe) and safe storage streaming
	tempMediaFile, err := os.CreateTemp(os.TempDir(), "mh-import-entry-*.tmp")
	if err != nil {
		return false, fmt.Errorf("failed to create temporary file for extraction: %w", err)
	}
	tempFilePath := tempMediaFile.Name()
	defer func() {
		_ = tempMediaFile.Close()
		_ = os.Remove(tempFilePath) // Ensure it is cleaned up when this row finishes
	}()

	remaining := limits.totalUncompressedBytes - *totalBytesRead
	if remaining <= 0 {
		return false, fmt.Errorf("%w: archive exceeds %d bytes", errImportArchiveLimitExceeded, limits.totalUncompressedBytes)
	}
	memberCap := limits.memberBytes
	hitArchiveCap := false
	if remaining < memberCap {
		memberCap = remaining
		hitArchiveCap = true
	}

	// Spool the zipped content into the temp file with strict size cap
	srcZipStream, err := mainFileZipped.Open()
	if err != nil {
		return false, fmt.Errorf("failed to open zip entry %s: %w", mainZipPath, err)
	}
	nCopied, err := io.Copy(tempMediaFile, io.LimitReader(srcZipStream, memberCap+1))
	_ = srcZipStream.Close()
	*totalBytesRead += nCopied
	if err != nil {
		return false, fmt.Errorf("failed to extract file from zip to disk: %w", err)
	}
	if nCopied > memberCap {
		if hitArchiveCap {
			return false, fmt.Errorf("%w: archive exceeds %d total bytes", errImportArchiveLimitExceeded, limits.totalUncompressedBytes)
		}
		return false, fmt.Errorf("%w: %s exceeds %d bytes", errImportLimitExceeded, mainZipPath, limits.memberBytes)
	}

	// Sync to disk to ensure ffprobe can read it properly
	tempMediaFile.Sync()

	// Extract Metadata using the fast disk-based method when applicable to entry's media type
	if h.MediaConverter != nil && entry.MediaType.SupportsAutoProcessing() {
		mediaFields, err := h.MediaConverter.ReadMediaFieldsFromFile(ctx, tempFilePath, entry.MediaType)
		if err != nil {
			h.Logger.Warn("Import warning: Failed to extract metadata", "file", entry.FileName, "error", err)
		} else {
			entry.MediaFields = mediaFields
		}
	}

	// 6. Write to Database initially in processing state with zero sizes
	finalStatus := entry.Status
	entry.Status = repo.EntryStatusProcessing
	entry.Size = 0
	entry.PreviewSize = 0
	savedEntry, err := h.Repo.CreateEntry(ctx, db, entry)
	if err != nil {
		return false, fmt.Errorf("failed to insert entry in database: %w", err)
	}

	// 7. Write Main File to Storage
	// Rewind the temp file so we can stream it to the final storage location
	tempMediaFile.Seek(0, io.SeekStart)
	writtenSize, err := h.Storage.Write(ctx, db.ID, savedEntry.ID, tempMediaFile)
	tempMediaFile.Close() // Close the handle now that storage has consumed it

	if err != nil {
		_ = h.Storage.Delete(ctx, db.ID, savedEntry.ID)
		_, _ = h.Repo.DeleteEntry(ctx, db.ID, savedEntry.ID) // Rollback DB on storage failure
		return false, fmt.Errorf("failed to write main file to storage: %w", err)
	}

	// 8. Write Preview to Storage (if it exists in the archive)
	var writtenPreviewSize int64 = 0
	if previewZipped, exists := zipFiles[previewZipPath]; exists {
		remaining = limits.totalUncompressedBytes - *totalBytesRead
		if remaining <= 0 {
			_ = h.Storage.Delete(ctx, db.ID, savedEntry.ID)
			_, _ = h.Repo.DeleteEntry(ctx, db.ID, savedEntry.ID)
			return false, fmt.Errorf("%w: archive exceeds %d total bytes", errImportArchiveLimitExceeded, limits.totalUncompressedBytes)
		}
		previewCap := limits.previewBytes
		hitPreviewArchiveCap := false
		if remaining < previewCap {
			previewCap = remaining
			hitPreviewArchiveCap = true
		}

		pSrcFile, err := previewZipped.Open()
		if err != nil {
			h.Logger.Warn("Import warning: Failed to open preview zip entry", "row", rowNum, "path", previewZipPath, "error", err)
		} else {
			var previewBuf bytes.Buffer
			pCopied, pErr := io.Copy(&previewBuf, io.LimitReader(pSrcFile, previewCap+1))
			_ = pSrcFile.Close()
			*totalBytesRead += pCopied
			if pErr != nil {
				h.Logger.Warn("Import warning: Failed to read preview zip entry", "row", rowNum, "path", previewZipPath, "error", pErr)
			} else if pCopied > previewCap {
				_ = h.Storage.Delete(ctx, db.ID, savedEntry.ID)
				_, _ = h.Repo.DeleteEntry(ctx, db.ID, savedEntry.ID)
				if hitPreviewArchiveCap {
					return false, fmt.Errorf("%w: archive exceeds %d total bytes", errImportArchiveLimitExceeded, limits.totalUncompressedBytes)
				}
				return false, fmt.Errorf("%w: preview %s exceeds %d bytes", errImportLimitExceeded, previewZipPath, limits.previewBytes)
			} else {
				pWritten, wErr := h.Storage.WritePreview(ctx, db.ID, savedEntry.ID, bytes.NewReader(previewBuf.Bytes()))
				if wErr != nil {
					h.Logger.Warn("Import warning: Failed to write preview file to storage", "row", rowNum, "error", wErr)
				} else {
					writtenPreviewSize = pWritten
				}
			}
		}
	}

	// 9. Finalize Entry in Database with Actual Written Sizes and Final Status
	savedEntry.Status = finalStatus
	savedEntry.Size = uint64(writtenSize)
	savedEntry.PreviewSize = uint64(writtenPreviewSize)
	if _, err := h.Repo.UpdateEntry(ctx, db.ID, savedEntry); err != nil {
		_ = h.Storage.Delete(ctx, db.ID, savedEntry.ID)
		_ = h.Storage.DeletePreview(ctx, db.ID, savedEntry.ID)
		_, _ = h.Repo.DeleteEntry(ctx, db.ID, savedEntry.ID)
		return false, fmt.Errorf("failed to finalize entry in database: %w", err)
	}

	return false, nil // Success, not skipped
}

// parseStandardFields extracts and types the standard columns from the CSV.
func (h *EntryHandler) parseStandardFields(row []string, hasMediaTypeCol bool) (repo.Entry, error) {
	var entry repo.Entry
	var err error

	minCols := 7
	if hasMediaTypeCol {
		minCols = 8
	}
	if len(row) < minCols {
		return entry, fmt.Errorf("expected at least %d columns, got %d", minCols, len(row))
	}

	if entry.ID, err = strconv.ParseInt(row[0], 10, 64); err != nil {
		return entry, fmt.Errorf("invalid ID: %s", row[0])
	}

	entry.FileName = row[1]

	if entry.Timestamp, err = time.Parse(time.RFC3339, row[2]); err != nil {
		return entry, fmt.Errorf("invalid timestamp: %s", row[2])
	}

	// Columns 3 (filesize) and 4 (previewsize) are intentionally ignored: CSV sizes
	// are untrusted, and actual physical sizes are measured from storage writes.
	entry.Size = 0
	entry.PreviewSize = 0

	entry.MimeType = media.NormalizeMimeType(row[5])
	classified := media.ClassifyMimeType(entry.MimeType)

	statusIdx := 6
	if hasMediaTypeCol {
		statusIdx = 7
		rawMT := strings.TrimSpace(row[6])
		if rawMT == "" {
			entry.MediaType = classified
		} else {
			parsedMT, ok := repo.ParseMediaType(rawMT)
			if !ok {
				return entry, fmt.Errorf("invalid media_type: %s", row[6])
			}
			if parsedMT != classified {
				return entry, fmt.Errorf("media_type %q does not match classified mime_type %q (%s)", rawMT, entry.MimeType, classified.String())
			}
			entry.MediaType = parsedMT
		}
	} else {
		entry.MediaType = classified
	}

	statusVal, err := strconv.ParseUint(row[statusIdx], 10, 8)
	if err != nil {
		return entry, fmt.Errorf("invalid status: %s", row[statusIdx])
	}
	status := repo.EntryStatus(statusVal)
	switch status {
	case repo.EntryStatusReady, repo.EntryStatusError:
		entry.Status = status
	case repo.EntryStatusQueued, repo.EntryStatusProcessing, repo.EntryStatusDeleting:
		entry.Status = repo.EntryStatusReady
	default:
		return entry, fmt.Errorf("invalid status: %d", statusVal)
	}

	return entry, nil
}

// mapCustomFields extracts dynamic columns, applies user mapping, and validates against the DB schema.
func (h *EntryHandler) mapCustomFields(row []string, headers []string, hasMediaTypeCol bool, db repo.Database, config ImportConfigPayload) (map[string]any, error) {
	mappedCustomFields := make(map[string]any)

	startIdx := 7
	if hasMediaTypeCol {
		startIdx = 8
	}

	for i := startIdx; i < len(headers); i++ {
		if i >= len(row) {
			break
		}

		csvHeader := headers[i]
		switch csvHeader {
		case "width", "height", "duration", "channels", "media_type":
			continue
		}

		dbField := csvHeader

		// Apply user-defined mapping if provided
		if mapped, ok := config.CustomFieldMapping[csvHeader]; ok {
			dbField = mapped
		}

		// Validate against database schema and enforce types
		validField := false
		for _, cf := range db.CustomFields {
			if cf.Name == dbField {
				validField = true
				cell := strings.TrimSpace(row[i])
				if cell == "" {
					break // Do not map empty cells; leave as NULL in database
				}
				switch cf.Type {
				case repo.CustomFieldTypeInteger:
					if val, err := strconv.ParseInt(cell, 10, 64); err == nil {
						mappedCustomFields[dbField] = val
					}
				case repo.CustomFieldTypeReal:
					if val, err := strconv.ParseFloat(cell, 64); err == nil {
						mappedCustomFields[dbField] = val
					}
				case repo.CustomFieldTypeBoolean:
					if val, err := strconv.ParseBool(cell); err == nil {
						mappedCustomFields[dbField] = val
					}
				case repo.CustomFieldTypeCoordinate:
					parts := strings.Split(cell, ",")
					if len(parts) == 2 {
						lat, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
						lng, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
						if err1 == nil && err2 == nil {
							coord, err := repo.ParseCoordinate(repo.Coordinate{Latitude: lat, Longitude: lng})
							if err == nil {
								mappedCustomFields[dbField] = coord
							}
						}
					}
				default: // TEXT
					mappedCustomFields[dbField] = cell
				}
				break
			}
		}

		if !validField {
			if config.UnmappedFields == "fail" {
				return nil, customerrors.ErrUnmappedFieldAbort
			}
			// If "ignore", we simply don't add it to mappedCustomFields
		}
	}

	return mappedCustomFields, nil
}
