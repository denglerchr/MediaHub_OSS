package entryhandler

import (
	"context"
	"errors"
	"mediahub_oss/internal/httpserver/utils"
	"mediahub_oss/internal/media"
	"mediahub_oss/internal/processing"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
	"net/http"
	"time"
)

// @Summary Upload an entry
// @Description Uploads a new entry to a specified database using multipart/form-data. The metadata part should be a JSON object containing the entry's timestamp, and any custom fields.
// @Description The 'file' part's 'filename' in the Content-Disposition header will be extracted and saved.
// @Description An optional 'preview' part containing a valid WebP image (max 128 KiB, max 200x200 px) may be provided to override automatic preview generation.
// @Description If an `Idempotency-Key` header is provided, duplicate uploads with the same key return `200 OK` with `X-MediaHub-Idempotency-Replayed: true` and the previously created entry.
// @Description
// @Description This endpoint uses a hybrid model:
// @Description - **Small files (<= Configured Limit):** Processed synchronously. Returns `201 Created` with the full entry metadata.
// @Description - **Large files (> Configured Limit):** Processed asynchronously. Returns `202 Accepted` with a partial response. The client should poll `GET /api/database/{database_id}/entry/{id}` until the `status` field is 'ready'.
// @Tags entry
// @Accept  mpfd
// @Produce  json
// @Param   database_id      path      string  true   "Database ID"
// @Param   Idempotency-Key  header    string  false  "Optional idempotency key (1-128 printable ASCII chars)"
// @Param   metadata         formData  string  true   "JSON metadata for the entry"
// @Param   file             formData  file    true   "Entry file"
// @Param   preview          formData  file    false  "Optional custom WebP preview (max 128 KiB, max 200x200 px)"
// @Success 200 {object} EntryResponse "Idempotent replay of an existing entry"
// @Success 201 {object} EntryResponse "For small files (synchronous processing)"
// @Success 202 {object} PartialEntryResponse "For large files (asynchronous processing)"
// @Failure 400 {object} utils.ErrorResponse "Invalid request"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database not found"
// @Failure 409 {object} utils.ErrorResponse "Idempotency key conflict (upload in progress or entry being deleted)"
// @Failure 413 {object} utils.ErrorResponse "Preview payload too large"
// @Failure 415 {object} utils.ErrorResponse "Unsupported entry or preview format"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Failure 503 {object} utils.ErrorResponse "Service unavailable"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/entry [post]
func (h *EntryHandler) PostEntry(w http.ResponseWriter, r *http.Request) {
	dbID, ok := parseDatabasePathParam(w, r)
	if !ok {
		return
	}

	var idempotencyKey string
	if _, hasIdemHeader := r.Header["Idempotency-Key"]; hasIdemHeader {
		var err error
		idempotencyKey, err = NormalizeAndValidateIdempotencyKey(r.Header.Get("Idempotency-Key"))
		if err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	user := utils.GetUserFromContext(r.Context())

	db, ok := h.getDatabaseOrRespond(w, r, dbID)
	if !ok {
		return
	}

	if idempotencyKey != "" {
		claimed, responded := h.claimOrReplayIdempotencyKey(w, r, dbID, idempotencyKey)
		if responded || !claimed {
			return
		}
		bound := false
		defer func() {
			if !bound {
				releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if relErr := h.Repo.ReleaseIdempotencyKey(releaseCtx, dbID, idempotencyKey, repo.NoEntryID); relErr != nil {
					h.Logger.Warn("Failed to release idempotency key", "database_id", dbID.String(), "error", relErr)
				}
			}
		}()
		bound = h.processPostEntryUpload(w, r, dbID, db, user.Username, idempotencyKey)
		return
	}

	h.processPostEntryUpload(w, r, dbID, db, user.Username, "")
}

func (h *EntryHandler) claimOrReplayIdempotencyKey(w http.ResponseWriter, r *http.Request, dbID repo.ULID, key string) (claimed bool, responded bool) {
	claim, err := h.Repo.ClaimIdempotencyKey(r.Context(), dbID, key)
	if err != nil {
		if errors.Is(err, customerrors.ErrNotFound) {
			utils.RespondWithError(w, http.StatusNotFound, "Database not found.")
			return false, true
		}
		h.Logger.Error("Failed to claim idempotency key", "database_id", dbID.String(), "error", err)
		utils.RespondWithError(w, http.StatusInternalServerError, "Internal server error")
		return false, true
	}
	if claim.InFlight {
		utils.RespondWithError(w, http.StatusConflict, "An upload with this Idempotency-Key is currently in progress.")
		return false, true
	}
	if claim.Claimed {
		return true, false
	}

	existing, err := h.Repo.GetEntry(r.Context(), dbID, claim.EntryID)
	if errors.Is(err, customerrors.ErrNotFound) {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = h.Repo.ReleaseIdempotencyKey(releaseCtx, dbID, key, claim.EntryID)
		cancel()

		retryClaim, retryErr := h.Repo.ClaimIdempotencyKey(r.Context(), dbID, key)
		if retryErr != nil {
			if errors.Is(retryErr, customerrors.ErrNotFound) {
				utils.RespondWithError(w, http.StatusNotFound, "Database not found.")
				return false, true
			}
			h.Logger.Error("Failed to re-claim stale idempotency key", "database_id", dbID.String(), "error", retryErr)
			utils.RespondWithError(w, http.StatusInternalServerError, "Internal server error")
			return false, true
		}
		if retryClaim.InFlight {
			utils.RespondWithError(w, http.StatusConflict, "An upload with this Idempotency-Key is currently in progress.")
			return false, true
		}
		if retryClaim.Claimed {
			return true, false
		}
		existing, err = h.Repo.GetEntry(r.Context(), dbID, retryClaim.EntryID)
	}

	if err != nil {
		if errors.Is(err, customerrors.ErrNotFound) {
			utils.RespondWithError(w, http.StatusConflict, "Entry for this Idempotency-Key could not be retrieved.")
			return false, true
		}
		h.Logger.Error("Failed to load entry for idempotency replay", "database_id", dbID.String(), "error", err)
		utils.RespondWithError(w, http.StatusInternalServerError, "Internal server error")
		return false, true
	}
	if existing.Status == repo.EntryStatusDeleting {
		utils.RespondWithError(w, http.StatusConflict, "Entry for this Idempotency-Key is currently being deleted.")
		return false, true
	}

	w.Header().Set("X-MediaHub-Idempotency-Replayed", "true")
	var replayResp EntryWithID
	if existing.Status == repo.EntryStatusProcessing || existing.Status == repo.EntryStatusQueued {
		replayResp = mapToPartialEntryResponse(dbID, existing)
	} else {
		replayResp = mapToEntryResponse(dbID, existing)
	}
	utils.RespondWithJSON(w, http.StatusOK, replayResp)
	return false, true
}

func (h *EntryHandler) processPostEntryUpload(w http.ResponseWriter, r *http.Request, dbID repo.ULID, db repo.Database, username, idempotencyKey string) (entryBound bool) {

	// Read file into memory or store it on the file system
	maxMemory := h.MaxSyncUploadSizeBytes
	if maxMemory <= 0 {
		maxMemory = 8 << 20
	}

	if err := r.ParseMultipartForm(maxMemory); err != nil {
		h.Logger.Warn("Failed to parse multipart form", "error", err)
		utils.RespondWithError(w, http.StatusBadRequest, "Failed to parse multipart form.")
		return false
	}
	defer func() {
		// if everyhting goes well, an appended large file is moved to a different folder for async processing
		// and this cleanup is not necessary. But in case of an issue, we need this.
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, "Missing 'file' part in multipart form.")
		return false
	}
	defer file.Close()

	// Parse and validate metadata
	metadataStr := r.FormValue("metadata")
	if metadataStr == "" {
		h.Logger.Warn("Missing 'metadata' part in multipart form")
		utils.RespondWithError(w, http.StatusBadRequest, "Missing 'metadata' part in multipart form.")
		return false
	}

	entry_request, err := parseUploadMetadata(metadataStr)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, "Error parsing file metadata: "+err.Error())
		return false
	}

	err = validateCustomFields(entry_request.CustomFields, db.CustomFields)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, "Error validating custom fields: "+err.Error())
		return false
	}

	var customPreview []byte
	previewFile, _, previewErr := r.FormFile("preview")
	if previewErr == nil {
		previewBytes, _, _, valErr := media.ReadAndValidatePreview(previewFile)
		_ = previewFile.Close()
		if valErr != nil {
			respondPreviewValidationError(w, valErr)
			return false
		}
		customPreview = previewBytes
	} else if !errors.Is(previewErr, http.ErrMissingFile) {
		utils.RespondWithError(w, http.StatusBadRequest, "Failed to read 'preview' part in multipart form.")
		return false
	}

	// Call processor
	procReq := processing.EntryRequest{
		Timestamp:     entry_request.Timestamp,
		FileName:      entry_request.FileName,
		CustomFields:  entry_request.CustomFields,
		CustomPreview: customPreview,
	}

	originalMime := header.Header.Get("Content-Type")
	originalName := header.Filename

	entry, wasSync, err := h.Processor.ProcessIncomingEntry(r.Context(), db, procReq, file, originalMime, originalName)
	if err != nil {
		if errors.Is(err, customerrors.ErrUnavailable) {
			utils.RespondWithError(w, http.StatusServiceUnavailable, "Service Unavailable: queue is full or processing capacity exhausted.")
		} else if errors.Is(err, customerrors.ErrBadMimeType) {
			utils.RespondWithError(w, http.StatusUnsupportedMediaType, err.Error())
		} else {
			h.Logger.Error("Processing failed", "error", err)
			utils.RespondWithError(w, http.StatusInternalServerError, err.Error())
		}
		return false
	}

	if idempotencyKey != "" {
		bindCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		bindErr := h.Repo.BindIdempotencyKey(bindCtx, dbID, idempotencyKey, entry.ID)
		cancel()
		if bindErr != nil {
			h.Logger.Error("Failed to bind idempotency key after entry creation", "database_id", dbID.String(), "entry_id", entry.ID, "error", bindErr)
		}
		entryBound = true
	}

	var responseObj EntryWithID
	status := http.StatusCreated
	if wasSync {
		responseObj = mapToEntryResponse(dbID, entry)
	} else {
		responseObj = mapToPartialEntryResponse(dbID, entry)
		status = http.StatusAccepted
	}

	// Audit & Response
	h.Auditor.Log(r.Context(), "entry.post", username, entryResourceID(dbID, responseObj.GetID()), map[string]any{"database_name": db.Name})

	utils.RespondWithJSON(w, status, responseObj)
	return entryBound
}
