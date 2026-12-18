package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"strings"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared"
	"mediahub_oss/internal/shared/customerrors"
	"mediahub_oss/internal/shared/outbound"
)

var multipartFilenameReplacer = strings.NewReplacer(`\`, "_", `"`, "_", "\r", "", "\n", "")

type uploadMetadataPayload struct {
	Timestamp    int64          `json:"timestamp"`
	FileName     string         `json:"filename"`
	CustomFields map[string]any `json:"custom_fields,omitempty"`
}

type centralUploadResponse struct {
	ID        int64  `json:"id"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
	Error     string `json:"error"`
}

func (w *Worker) refreshEnabledRule(ctx context.Context, dbID, syncID repo.ULID) (repo.DatabaseSync, bool, error) {
	freshRule, err := w.repo.GetDatabaseSync(ctx, dbID, syncID)
	if err != nil {
		if errors.Is(err, customerrors.ErrNotFound) {
			return repo.DatabaseSync{}, false, nil
		}
		return repo.DatabaseSync{}, false, err
	}
	return freshRule, freshRule.Enabled, nil
}

func (w *Worker) processRule(ctx context.Context, rule repo.DatabaseSync) {
	for {
		if ctx.Err() != nil || w.shuttingDown.Load() {
			return
		}

		// Re-check rule state before claiming next item so disabling pauses promptly.
		freshRule, enabled, err := w.refreshEnabledRule(ctx, rule.DatabaseID, rule.ID)
		if err != nil {
			if ctx.Err() == nil {
				w.logger.Warn("Failed to refresh sync rule state", "sync_id", rule.ID, "error", err)
			}
			return
		}
		if !enabled {
			return
		}
		rule = freshRule

		claimed, ok, err := w.repo.ClaimNextSyncEntry(ctx, rule.ID)
		if err != nil {
			if ctx.Err() == nil {
				w.logger.Warn("Failed to claim next sync entry", "sync_id", rule.ID, "error", err)
			}
			return
		}
		if !ok {
			queued, scanErr := w.advanceCursorUntilQueued(ctx, rule)
			if scanErr != nil {
				if !errors.Is(scanErr, customerrors.ErrNotFound) && ctx.Err() == nil {
					w.logger.Warn("Failed to advance sync cursor", "sync_id", rule.ID, "error", scanErr)
				}
				return
			}
			if queued {
				continue
			}
			return
		}

		// Scale up sibling workers up to maxPerTarget when backlog items exist.
		w.trySpawnTargetWorker(rule, false)

		w.syncSingleEntry(ctx, rule, claimed)
	}
}

func (w *Worker) advanceCursorUntilQueued(ctx context.Context, rule repo.DatabaseSync) (bool, error) {
	if !w.tryBeginScan(rule.ID) {
		return false, nil
	}
	defer w.endScan(rule.ID)

	db, err := w.repo.GetDatabase(ctx, rule.DatabaseID)
	if err != nil {
		if errors.Is(err, customerrors.ErrNotFound) {
			return false, nil
		}
		return false, err
	}

	firstIter := true
	for {
		if ctx.Err() != nil || w.shuttingDown.Load() {
			return false, nil
		}
		if !firstIter {
			freshRule, enabled, err := w.refreshEnabledRule(ctx, rule.DatabaseID, rule.ID)
			if err != nil {
				return false, err
			}
			if !enabled {
				return false, nil
			}
			rule = freshRule
		}
		firstIter = false

		res, err := w.repo.AdvanceSyncCursor(ctx, rule, db.CustomFields, w.cursorWindowSize, w.cursorBatchLimit)
		if err != nil {
			return false, err
		}
		if res.QueuedCount > 0 {
			return true, nil
		}
		if !res.HasMore {
			return false, nil
		}

		if !outbound.SleepContext(ctx, defaultEmptyWindowYield, w.stopPollCh) {
			return false, nil
		}
	}
}

func (w *Worker) syncSingleEntry(ctx context.Context, rule repo.DatabaseSync, claimed repo.SyncOutEntry) {
	if err := w.hostPolicy.ValidateURL(rule.RemoteURL); err != nil {
		w.recordFailure(ctx, rule.ID, claimed, err.Error(), false)
		return
	}

	entry, err := w.repo.GetEntry(ctx, rule.DatabaseID, claimed.LocalEntryID)
	if err != nil {
		if errors.Is(err, customerrors.ErrNotFound) {
			w.logAndDeleteMissing(ctx, rule.ID, claimed.LocalEntryID, "local entry no longer exists in DB")
			return
		}
		w.recordFailure(ctx, rule.ID, claimed, fmt.Sprintf("failed to load local entry: %v", err), true)
		return
	}

	fileReader, err := w.storage.Read(ctx, rule.DatabaseID, entry.ID, 0, -1)
	if err != nil {
		if errors.Is(err, customerrors.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			w.logAndDeleteMissing(ctx, rule.ID, claimed.LocalEntryID, "local entry binary missing in storage")
			return
		}
		w.recordFailure(ctx, rule.ID, claimed, fmt.Sprintf("failed to open stored file stream: %v", err), true)
		return
	}
	defer fileReader.Close()

	var previewReader io.ReadCloser
	if entry.PreviewSize > 0 {
		pr, prErr := w.storage.ReadPreview(ctx, rule.DatabaseID, entry.ID)
		if prErr == nil {
			previewReader = pr
			defer previewReader.Close()
		} else if !errors.Is(prErr, customerrors.ErrNotFound) && !errors.Is(prErr, os.ErrNotExist) {
			w.logger.Warn("Could not read local preview for sync upload; continuing without preview",
				"sync_id", rule.ID, "entry_id", entry.ID, "error", prErr)
		}
	}

	statusCode, centralResp, reqErr := w.streamMultipartUpload(ctx, rule, entry, fileReader, previewReader)
	if reqErr != nil {
		retriable := !errors.Is(reqErr, outbound.ErrHostNotAllowed)
		w.recordFailure(ctx, rule.ID, claimed, reqErr.Error(), retriable)
		return
	}

	switch statusCode {
	case http.StatusOK, http.StatusCreated, http.StatusAccepted:
		remoteStatus := strings.ToLower(strings.TrimSpace(centralResp.Status))
		if remoteStatus == "error" {
			w.recordFailure(ctx, rule.ID, claimed, "central entry entered 'error' processing state", false)
			return
		}
		if remoteStatus != "ready" && remoteStatus != "processing" && remoteStatus != "queued" {
			w.recordFailure(ctx, rule.ID, claimed, fmt.Sprintf("central returned unexpected entry status %q", centralResp.Status), true)
			return
		}
		if centralResp.ID <= 0 {
			w.recordFailure(ctx, rule.ID, claimed, fmt.Sprintf("central returned HTTP %d without a valid entry id", statusCode), true)
			return
		}
		var remoteCreated time.Time
		if centralResp.CreatedAt > 0 {
			remoteCreated = time.UnixMilli(centralResp.CreatedAt)
		}
		markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		err := w.repo.MarkSyncEntrySynced(markCtx, rule.ID, entry.ID, centralResp.ID, remoteCreated)
		cancel()
		if err != nil {
			w.logger.Warn("Failed to mark sync entry as synced", "sync_id", rule.ID, "entry_id", entry.ID, "error", err)
		}

	default:
		msg := fmt.Sprintf("central responded with HTTP %d", statusCode)
		if centralResp.Error != "" {
			msg += ": " + centralResp.Error
		}
		retriable := statusCode >= 500 ||
			statusCode == http.StatusRequestTimeout ||
			statusCode == http.StatusConflict ||
			statusCode == http.StatusTooManyRequests
		w.recordFailure(ctx, rule.ID, claimed, msg, retriable)
	}
}

func (w *Worker) logAndDeleteMissing(ctx context.Context, syncID repo.ULID, localEntryID int64, reason string) {
	w.logger.Warn("Aborting sync upload because local entry disappeared; removing entries_sync_out row",
		"sync_id", syncID, "local_entry_id", localEntryID, "reason", reason)
	delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	_, _ = w.repo.DeleteSyncOutEntry(delCtx, syncID, localEntryID)
	cancel()
}

func (w *Worker) recordFailure(ctx context.Context, syncID repo.ULID, claimed repo.SyncOutEntry, errMsg string, retriable bool) {
	nextAttempts := claimed.Attempts + 1
	var nextRetry time.Time
	if retriable {
		delay := outbound.NextBackoff(claimed.Attempts, w.baseBackoff, w.maxBackoff, 0.2)
		nextRetry = time.Now().Add(delay)
	}
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	err := w.repo.MarkSyncEntryFailed(markCtx, syncID, claimed.LocalEntryID, nextAttempts, nextRetry, errMsg)
	cancel()
	if err != nil {
		w.logger.Warn("Failed to record sync entry failure", "sync_id", syncID, "entry_id", claimed.LocalEntryID, "error", err)
	}
}

func (w *Worker) streamMultipartUpload(
	ctx context.Context,
	rule repo.DatabaseSync,
	entry repo.Entry,
	fileReader io.Reader,
	previewReader io.Reader,
) (int, centralUploadResponse, error) {
	mergedCustom := mergeStaticAndEntryFields(rule.StaticFields, entry.CustomFields)
	ts := shared.MissingTimestamp
	if !entry.Timestamp.IsZero() {
		ts = entry.Timestamp.UnixMilli()
	}
	metaPayload := uploadMetadataPayload{
		Timestamp:    ts,
		FileName:     entry.FileName,
		CustomFields: mergedCustom,
	}
	metaJSON, err := json.Marshal(metaPayload)
	if err != nil {
		return 0, centralUploadResponse{}, fmt.Errorf("failed to marshal upload metadata: %w", err)
	}

	pipeReader, pipeWriter := io.Pipe()
	mw := multipart.NewWriter(pipeWriter)
	contentType := mw.FormDataContentType()

	writerDone := make(chan struct{})
	defer func() {
		_ = pipeReader.Close()
		<-writerDone
	}()

	go func() {
		defer close(writerDone)
		var writeErr error
		defer func() {
			if writeErr != nil {
				_ = pipeWriter.CloseWithError(writeErr)
				return
			}
			if closeErr := mw.Close(); closeErr != nil {
				_ = pipeWriter.CloseWithError(closeErr)
				return
			}
			_ = pipeWriter.Close()
		}()

		if err := mw.WriteField("metadata", string(metaJSON)); err != nil {
			writeErr = err
			return
		}

		mimeType := strings.TrimSpace(entry.MimeType)
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		fileName := sanitizeMultipartFilename(entry.FileName, fmt.Sprintf("entry_%d", entry.ID))
		if err := writeMultipartPart(mw, "file", fileName, mimeType, fileReader); err != nil {
			writeErr = err
			return
		}
		if previewReader != nil {
			if err := writeMultipartPart(mw, "preview", "preview.webp", "image/webp", previewReader); err != nil {
				writeErr = err
				return
			}
		}
	}()

	targetURL := strings.TrimRight(rule.RemoteURL, "/") + "/api/database/" + rule.RemoteDatabaseID.String() + "/entry"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, pipeReader)
	if err != nil {
		_ = pipeReader.CloseWithError(err)
		return 0, centralUploadResponse{}, fmt.Errorf("failed to build sync upload request: %w", err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+rule.APIKey)
	req.Header.Set("Idempotency-Key", fmt.Sprintf("%s:%s:%d", w.instanceID, rule.DatabaseID.String(), entry.ID))

	resp, err := w.httpClient.Do(req)
	if err != nil {
		_ = pipeReader.CloseWithError(err)
		return 0, centralUploadResponse{}, err
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var parsed centralUploadResponse
	_ = json.Unmarshal(bodyBytes, &parsed)
	return resp.StatusCode, parsed, nil
}

// mergeStaticAndEntryFields merges rule static_fields (defaults) with entry CustomFields
// (taking precedence on key collisions).
func mergeStaticAndEntryFields(staticFields, entryFields map[string]any) map[string]any {
	if len(staticFields) == 0 && len(entryFields) == 0 {
		return nil
	}
	out := make(map[string]any, len(staticFields)+len(entryFields))
	for k, v := range staticFields {
		out[k] = v
	}
	for k, v := range entryFields {
		if v != nil {
			out[k] = v
		}
	}
	return out
}

func writeMultipartPart(mw *multipart.Writer, fieldName, fileName, contentType string, r io.Reader) error {
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, fileName))
	hdr.Set("Content-Type", contentType)
	part, err := mw.CreatePart(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(part, r)
	return err
}

func sanitizeMultipartFilename(name, fallback string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		trimmed = fallback
	}
	sanitized := multipartFilenameReplacer.Replace(trimmed)
	if sanitized == "" {
		return fallback
	}
	return sanitized
}
