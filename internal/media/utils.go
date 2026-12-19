package media

import (
	"path/filepath"
	"slices"
	"strings"

	repo "mediahub_oss/internal/repository"
)

// ClassifyMimeType determines the canonical MediaType using strict allowlist
// matching (image, audio, video) and classifies all other formats (including
// image/svg+xml or arbitrary binary formats) as MediaTypeGeneric.
func ClassifyMimeType(mimeType string) repo.MediaType {
	normType := NormalizeMimeType(mimeType)

	switch {
	case slices.Contains(imageMimeTypes, normType):
		return repo.MediaTypeImage
	case slices.Contains(audioMimeTypes, normType):
		return repo.MediaTypeAudio
	case slices.Contains(videoMimeTypes, normType):
		return repo.MediaTypeVideo
	default:
		return repo.MediaTypeGeneric
	}
}

// convert mime aliases into a common type
func NormalizeMimeType(rawMime string) string {
	clean := strings.ToLower(strings.TrimSpace(rawMime))
	if idx := strings.IndexByte(clean, ';'); idx >= 0 {
		clean = strings.TrimSpace(clean[:idx])
	}
	clean = strings.TrimPrefix(clean, ".")

	switch clean {
	// Images
	case "webp", "image/webp":
		return "image/webp"
	case "jpg", "jpeg", "image/jpg", "image/jpeg":
		return "image/jpeg"
	case "avif", "image/avif":
		return "image/avif"
	case "png", "image/png":
		return "image/png"
	case "gif", "image/gif":
		return "image/gif"

	// Audio
	case "flac", "audio/x-flac", "audio/flac":
		return "audio/flac"
	case "opus", "audio/opus":
		return "audio/opus"
	case "mp3", "audio/mp3", "audio/mpeg":
		return "audio/mpeg"
	case "m4a", "audio/m4a", "audio/x-m4a", "audio/mp4":
		return "audio/mp4"
	case "wav", "wave", "audio/wav", "audio/wave", "audio/x-wav":
		return "audio/wav"
	case "ogg", "oga", "audio/ogg", "audio/x-ogg", "application/ogg":
		return "audio/ogg"

	// Video
	case "mp4", "video/mp4":
		return "video/mp4"
	case "webm", "video/webm":
		return "video/webm"
	case "ogv", "video/ogg":
		return "video/ogg"
	case "mkv", "video/x-matroska":
		return "video/x-matroska"
	case "avi", "video/x-msvideo", "video/avi", "video/msvideo":
		return "video/x-msvideo"
	case "flv", "video/x-flv":
		return "video/x-flv"
	case "mov", "video/quicktime":
		return "video/quicktime"

	default:
		return clean
	}
}

// ResolveUploadMimeType normalizes rawMime and, when rawMime is empty or the
// generic fallback "application/octet-stream", infers a known media MIME type
// from filename's extension so direct API clients (e.g. multipart.CreateFormFile
// or browsers leaving File.type empty) classify media consistently with the UI.
func ResolveUploadMimeType(rawMime string, filename string) string {
	norm := NormalizeMimeType(rawMime)
	if (norm == "" || norm == "application/octet-stream") && filename != "" {
		if ext := filepath.Ext(filename); ext != "" {
			extNorm := NormalizeMimeType(ext)
			if ClassifyMimeType(extNorm) != repo.MediaTypeGeneric {
				return extNorm
			}
		}
	}
	return norm
}
