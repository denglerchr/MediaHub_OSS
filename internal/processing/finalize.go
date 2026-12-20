package processing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

// finalizeEntryFile runs the finalization pipeline for a background-processed
// entry (async upload or claimed queued entry):
//
//  1. Convert the temp file if the plan requires it.
//  2. Extract media metadata if the database content type defines fields.
//  3. Generate and store the preview if configured.
//  4. Write the final file to storage.
//  5. Update the entry (size, MIME type, file name) and mark it ready.
//
// It takes ownership of originalTempPath and removes it (plus any intermediate
// conversion output) when done. On failure the entry is marked as erroneous via
// failProcessedEntry and the error is returned; the previously stored original
// file (for queued entries) is preserved.
func (p *Processor) finalizeEntryFile(
	ctx context.Context,
	db repo.Database,
	entry repo.Entry,
	originalTempPath string,
	plan ProcessingPlan,
) error {
	return p.finalizeEntryFileWithCancelMode(ctx, db, entry, originalTempPath, plan, false)
}

func (p *Processor) finalizeEntryFileWithCancelMode(
	ctx context.Context,
	db repo.Database,
	entry repo.Entry,
	originalTempPath string,
	plan ProcessingPlan,
	requeueOnCancel bool,
) (retErr error) {
	p.Logger.Debug("Worker: Starting finalization pipeline", "entry", entry.ID)

	var processErr error
	storageOverwritten := false
	cleanupPaths := []string{originalTempPath}

	defer func() {
		for _, path := range cleanupPaths {
			os.Remove(path)
		}
		if processErr != nil {
			if requeueOnCancel && !storageOverwritten && (ctx.Err() != nil || p.isShuttingDown()) {
				p.Logger.Info("Worker: Requeuing claimed entry interrupted by shutdown", "entry", entry.ID)
				cleanupCtx, cancel := cleanupContext(ctx)
				defer cancel()
				entry.Status = repo.EntryStatusQueued
				if _, err := p.Repo.UpdateEntry(cleanupCtx, db.ID, entry); err != nil {
					p.Logger.Error("Worker: CRITICAL: Failed to requeue interrupted entry", "entry", entry.ID, "error", err)
				}
			} else {
				p.Logger.Error("Worker: Processing failed", "entry", entry.ID, "error", processErr)
				p.failProcessedEntry(ctx, db, entry)
			}
		}
		retErr = processErr
	}()

	currentPath := originalTempPath

	// 1. Convert
	if plan.WantsConversion && plan.NeedsConversion {
		if !plan.CanConvert {
			processErr = fmt.Errorf("cannot convert %v to target mime type %v", plan.InitMimeType, plan.TargetMimeType)
			return
		}

		convertedFile, err := os.CreateTemp(os.TempDir(), "mh-converted-*")
		if err != nil {
			processErr = fmt.Errorf("failed to create converted temp file: %w", err)
			return
		}
		convertedPath := convertedFile.Name()
		convertedFile.Close()
		cleanupPaths = append(cleanupPaths, convertedPath)

		if err := p.MediaConverter.ConvertFile(ctx, currentPath, convertedPath, plan.InitMimeType, media.ConversionOptions{
			TargetMimeType: plan.TargetMimeType,
		}); err != nil {
			processErr = fmt.Errorf("conversion to file failed: %w", err)
			return
		}
		currentPath = convertedPath
	}

	// 2. Extract metadata
	if plan.MediaType.SupportsAutoProcessing() {
		if extractedMeta, err := p.MediaConverter.ReadMediaFieldsFromFile(ctx, currentPath, plan.MediaType); err != nil {
			p.Logger.Warn("Worker: Failed to extract metadata", "entry", entry.ID, "error", err)
		} else {
			entry.MediaFields = extractedMeta
		}
	}

	// 3. Generate preview
	if plan.WantsPreview && plan.CanGenPreview && entry.PreviewSize == 0 {
		previewSize, err := p.generateAndStorePreview(ctx, db, entry.ID, func(ctx context.Context, w io.Writer) error {
			return p.MediaConverter.CreatePreviewFromFile(ctx, currentPath, w, plan.ResultMimeType)
		})
		if err != nil {
			p.Logger.Error("Worker: Failed to generate or store preview", "entry", entry.ID, "error", err)
		} else {
			entry.PreviewSize = previewSize
		}
	}

	// 4. Store the final file
	finalFile, err := os.Open(currentPath)
	if err != nil {
		processErr = fmt.Errorf("failed to open final file for storage: %w", err)
		return
	}
	fileSize, err := p.Storage.Write(ctx, db.ID, entry.ID, finalFile)
	finalFile.Close()
	if err != nil {
		processErr = fmt.Errorf("failed to stream file to storage: %w", err)
		return
	}
	storageOverwritten = true

	// 5. Finalize the entry
	entry.Status = repo.EntryStatusReady
	entry.MediaType = plan.MediaType
	entry.Size = uint64(fileSize)
	entry.MimeType = plan.ResultMimeType
	entry.FileName = p.resolveFinalFileName(ctx, db.ID, entry, plan)

	finalEntry, err := p.Repo.UpdateEntry(ctx, db.ID, entry)
	if err != nil {
		if errors.Is(err, customerrors.ErrNotFound) {
			_ = p.Storage.Delete(ctx, db.ID, entry.ID)
			_ = p.Storage.DeletePreview(ctx, db.ID, entry.ID)
		}
		processErr = fmt.Errorf("failed to update final database stats: %w", err)
		return
	}
	p.notifyReady(ctx, db, finalEntry)

	p.Logger.Info("Worker: Successfully processed entry", "entry", entry.ID)
	return
}

func (p *Processor) resolveFinalFileName(ctx context.Context, dbID repo.ULID, entry repo.Entry, plan ProcessingPlan) string {
	currentFileName := entry.FileName
	if currentEntry, getErr := p.Repo.GetEntry(ctx, dbID, entry.ID); getErr == nil && currentEntry.FileName != "" {
		currentFileName = currentEntry.FileName
	}
	if currentFileName == "" {
		currentFileName = plan.FinalFileName
	}
	if plan.NeedsConversion && plan.CanConvert {
		targetExt := GetExtensionForMimeType(plan.ResultMimeType)
		if targetExt == "" {
			targetExt = GetExtensionForMimeType(plan.TargetMimeType)
		}
		return ReplaceExtension(currentFileName, targetExt)
	}
	return currentFileName
}
