package sharehandler

import (
	"log/slog"
	"time"

	"mediahub_oss/internal/logging/audit"
	repo "mediahub_oss/internal/repository"
)

// MaxShareLinkLifetime caps share link expiration at 1 year (365 days).
const MaxShareLinkLifetime = 365 * 24 * time.Hour

// ShareHandler serves CRUD management endpoints for per-database public share links.
type ShareHandler struct {
	Logger  *slog.Logger
	Auditor audit.AuditLogger
	Repo    repo.Repository
}

// ShareLinkResponse represents a share link returned by the management API.
type ShareLinkResponse struct {
	ID         repo.ULID `json:"id" swaggertype:"string"`
	DatabaseID repo.ULID `json:"database_id" swaggertype:"string"`
	Name       string    `json:"name"`
	Token      string    `json:"token"`
	CreatedAt  int64     `json:"created_at"`
	ExpiresAt  int64     `json:"expires_at"`
	LastUsedAt *int64    `json:"last_used_at"`
}

// ShareLinkCreatePayload defines the JSON body for POST /api/database/{database_id}/share.
type ShareLinkCreatePayload struct {
	Name      string `json:"name"`
	ExpiresAt *int64 `json:"expires_at"`
}

// ShareLinkPatchPayload defines the JSON body for PATCH /api/database/{database_id}/share/{share_id}.
type ShareLinkPatchPayload struct {
	Name      *string `json:"name"`
	ExpiresAt *int64  `json:"expires_at"`
}

func mapShareLinkResponse(link repo.DatabaseShareLink) ShareLinkResponse {
	var lastUsedAt *int64
	if !link.LastUsedAt.IsZero() {
		ms := link.LastUsedAt.UnixMilli()
		lastUsedAt = &ms
	}
	return ShareLinkResponse{
		ID:         link.ID,
		DatabaseID: link.DatabaseID,
		Name:       link.Name,
		Token:      repo.ShareLinkPrefix + link.Token,
		CreatedAt:  link.CreatedAt.UnixMilli(),
		ExpiresAt:  link.ExpiresAt.UnixMilli(),
		LastUsedAt: lastUsedAt,
	}
}
