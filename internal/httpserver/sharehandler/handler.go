package sharehandler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"mediahub_oss/internal/httpserver/utils"
	repo "mediahub_oss/internal/repository"
)

func (h *ShareHandler) validateShareExpiry(ctx context.Context, expiresAtMs int64) (time.Time, int, string) {
	now, err := h.Repo.GetDBTime(ctx)
	if err != nil {
		h.Logger.Error("Failed to read database time for share expiry validation", "error", err)
		return time.Time{}, http.StatusInternalServerError, "Failed to validate expiry time"
	}
	exp := time.UnixMilli(expiresAtMs)
	if !exp.After(now) {
		return time.Time{}, http.StatusBadRequest, "expires_at must be in the future"
	}
	if exp.After(now.Add(MaxShareLinkLifetime)) {
		return time.Time{}, http.StatusBadRequest, "expires_at must not exceed 365 days from now"
	}
	return exp, 0, ""
}

func generateShareSecret() (string, error) {
	secretBytes := make([]byte, repo.ShareLinkSecretBytes)
	if _, err := rand.Read(secretBytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(secretBytes), nil
}

// ListShares godoc
// @Summary List database share links
// @Description Retrieves all active (non-expired) public read-only share links for a database, including tokens so admins can re-copy full share URLs.
// @Tags share
// @Produce json
// @Param database_id path string true "Database ID"
// @Success 200 {array} ShareLinkResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/shares [get]
func (h *ShareHandler) ListShares(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}
	if _, ok := utils.GetDatabaseForRule(ctx, w, h.Repo, h.Logger, dbID); !ok {
		return
	}

	items, err := h.Repo.ListDatabaseShareLinks(ctx, dbID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Database not found.", "", "Failed to list share links")
		return
	}

	resp := make([]ShareLinkResponse, 0, len(items))
	for _, item := range items {
		resp = append(resp, mapShareLinkResponse(item))
	}
	utils.RespondWithJSON(w, http.StatusOK, resp)
}

// GetShare godoc
// @Summary Get a database share link
// @Description Retrieves a single active share link by ID for a database, including its token.
// @Tags share
// @Produce json
// @Param database_id path string true "Database ID"
// @Param share_id path string true "Share Link ID"
// @Success 200 {object} ShareLinkResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id or share_id"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or share link not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/share/{share_id} [get]
func (h *ShareHandler) GetShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, shareID, ok := utils.ParseRuleIDs(w, r, "share_id")
	if !ok {
		return
	}

	link, err := h.Repo.GetDatabaseShareLink(ctx, dbID, shareID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Share link or database not found.", "", "Failed to retrieve share link")
		return
	}

	utils.RespondWithJSON(w, http.StatusOK, mapShareLinkResponse(link))
}

// CreateShare godoc
// @Summary Create a database share link
// @Description Creates a new public read-only share link for a database with a mandatory expiry date (maximum 365 days).
// @Tags share
// @Accept json
// @Produce json
// @Param database_id path string true "Database ID"
// @Param payload body ShareLinkCreatePayload true "Share link configuration"
// @Success 201 {object} ShareLinkResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid payload, name, or expires_at"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database not found"
// @Failure 409 {object} utils.ErrorResponse "Share link name already exists in database"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/share [post]
func (h *ShareHandler) CreateShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, ok := utils.ParseULIDParam(w, r, "database_id")
	if !ok {
		return
	}

	var payload ShareLinkCreatePayload
	if status, msg := utils.DecodeJSONBody(w, r, &payload); status != 0 {
		utils.RespondWithError(w, status, msg)
		return
	}

	name, err := utils.ValidateRuleName(payload.Name)
	if err != nil {
		utils.RespondWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	if payload.ExpiresAt == nil {
		utils.RespondWithError(w, http.StatusBadRequest, "expires_at is required")
		return
	}
	expiresAt, status, msg := h.validateShareExpiry(ctx, *payload.ExpiresAt)
	if status != 0 {
		utils.RespondWithError(w, status, msg)
		return
	}
	if _, ok := utils.GetDatabaseForRule(ctx, w, h.Repo, h.Logger, dbID); !ok {
		return
	}

	secret, err := generateShareSecret()
	if err != nil {
		h.Logger.Error("Failed to generate share link token", "error", err)
		utils.RespondWithError(w, http.StatusInternalServerError, "Failed to generate share link token")
		return
	}

	created, err := h.Repo.CreateDatabaseShareLink(ctx, repo.DatabaseShareLink{
		DatabaseID: dbID,
		Name:       name,
		Token:      secret,
		ExpiresAt:  expiresAt,
	})
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Database not found.", "A share link with this name already exists in this database.", "Failed to create share link")
		return
	}

	utils.LogRuleAudit(h.Auditor, r, "database.share_create", dbID, created.ID, map[string]any{
		"name":       created.Name,
		"expires_at": created.ExpiresAt.UnixMilli(),
	})

	utils.RespondWithJSON(w, http.StatusCreated, mapShareLinkResponse(created))
}

// PatchShare godoc
// @Summary Update a database share link
// @Description Updates an active share link's name or expiry date (maximum 365 days from now) without rotating its token.
// @Tags share
// @Accept json
// @Produce json
// @Param database_id path string true "Database ID"
// @Param share_id path string true "Share Link ID"
// @Param payload body ShareLinkPatchPayload true "Fields to update"
// @Success 200 {object} ShareLinkResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid payload, name, or expires_at"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or share link not found"
// @Failure 409 {object} utils.ErrorResponse "Share link name already exists in database"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/share/{share_id} [patch]
func (h *ShareHandler) PatchShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, shareID, ok := utils.ParseRuleIDs(w, r, "share_id")
	if !ok {
		return
	}

	var payload ShareLinkPatchPayload
	if status, msg := utils.DecodeJSONBody(w, r, &payload); status != 0 {
		utils.RespondWithError(w, status, msg)
		return
	}

	if payload.Name == nil && payload.ExpiresAt == nil {
		utils.RespondWithError(w, http.StatusBadRequest, "Empty update payload")
		return
	}

	var newName string
	if payload.Name != nil {
		var err error
		newName, err = utils.ValidateRuleName(*payload.Name)
		if err != nil {
			utils.RespondWithError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	var newExpiresAt time.Time
	if payload.ExpiresAt != nil {
		var status int
		var msg string
		newExpiresAt, status, msg = h.validateShareExpiry(ctx, *payload.ExpiresAt)
		if status != 0 {
			utils.RespondWithError(w, status, msg)
			return
		}
	}

	existing, err := h.Repo.GetDatabaseShareLink(ctx, dbID, shareID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Share link or database not found.", "", "Failed to retrieve share link")
		return
	}

	if payload.Name != nil {
		existing.Name = newName
	}
	if payload.ExpiresAt != nil {
		existing.ExpiresAt = newExpiresAt
	}

	updated, err := h.Repo.UpdateDatabaseShareLink(ctx, existing)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Share link or database not found.", "A share link with this name already exists in this database.", "Failed to update share link")
		return
	}

	utils.LogRuleAudit(h.Auditor, r, "database.share_update", dbID, updated.ID, map[string]any{
		"name":       updated.Name,
		"expires_at": updated.ExpiresAt.UnixMilli(),
	})

	utils.RespondWithJSON(w, http.StatusOK, mapShareLinkResponse(updated))
}

// DeleteShare godoc
// @Summary Delete a database share link
// @Description Permanently revokes and deletes a share link from a database.
// @Tags share
// @Produce json
// @Param database_id path string true "Database ID"
// @Param share_id path string true "Share Link ID"
// @Success 200 {object} utils.MessageResponse
// @Failure 400 {object} utils.ErrorResponse "Invalid database_id or share_id"
// @Failure 401 {object} utils.ErrorResponse "Unauthorized"
// @Failure 403 {object} utils.ErrorResponse "Forbidden"
// @Failure 404 {object} utils.ErrorResponse "Database or share link not found"
// @Failure 500 {object} utils.ErrorResponse "Internal server error"
// @Security BasicAuth
// @Security BearerAuth
// @Router /database/{database_id}/share/{share_id} [delete]
func (h *ShareHandler) DeleteShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dbID, shareID, ok := utils.ParseRuleIDs(w, r, "share_id")
	if !ok {
		return
	}

	existing, err := h.Repo.GetDatabaseShareLink(ctx, dbID, shareID)
	if err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Share link or database not found.", "", "Failed to retrieve share link")
		return
	}

	if err := h.Repo.DeleteDatabaseShareLink(ctx, dbID, shareID); err != nil {
		utils.RespondRuleRepoError(w, h.Logger, err, "Share link or database not found.", "", "Failed to delete share link")
		return
	}

	utils.LogRuleAudit(h.Auditor, r, "database.share_delete", dbID, shareID, map[string]any{
		"name": existing.Name,
	})

	utils.RespondWithJSON(w, http.StatusOK, utils.MessageResponse{Message: fmt.Sprintf("Share link %q deleted successfully.", existing.Name)})
}
