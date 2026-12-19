package processing

import (
	"fmt"
	"path/filepath"
	"strings"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

// ProcessingPlan holds the details needed for file conversion and preview generation.
type ProcessingPlan struct {
	MediaType repo.MediaType // classified canonical media type

	WantsConversion bool // database is configured with an auto-conversion target for this media type
	NeedsConversion bool // the converter would actually transform the file
	CanConvert      bool // the converter is capable of performing the conversion

	WantsPreview  bool // database is configured to create previews for this media type
	CanGenPreview bool // the converter can generate a preview for the result type

	InitMimeType   string // normalized MIME type of the uploaded file
	TargetMimeType string // configured auto-conversion target (normalized)
	ResultMimeType string // MIME type of the finally stored file

	InitFileName  string // file name before conversion (user name preferred)
	FinalFileName string // file name after a potential conversion (extension adjusted)
}

// NeedsSlot reports whether executing this plan requires an FFmpeg processing slot
// (either for format conversion or for preview generation).
func (p ProcessingPlan) NeedsSlot() bool {
	return p.NeedsConversion || (p.WantsPreview && p.CanGenPreview)
}

// determinePlan computes the processing plan for a file with the given MIME type
// and file name. If userFileName is non-empty, it overrides the original file name
// (inheriting the original extension when missing).
func determinePlanForMediaType(mc media.MediaConverter, db repo.Database, mediaType repo.MediaType, originalMimeType, originalFileName, userFileName string) ProcessingPlan {
	originalMimeType = media.NormalizeMimeType(originalMimeType)

	targetMimeType := originalMimeType
	resultMimeType := originalMimeType

	configuredConv := db.Config.AutoConversionFor(mediaType)
	wantsConversion := configuredConv != ""
	var convCheck media.ConversionCheck
	if wantsConversion {
		targetMimeType = media.NormalizeMimeType(configuredConv)
		convCheck = mc.CanConvert(originalMimeType, media.ConversionOptions{TargetMimeType: targetMimeType})
		if convCheck.CanConvert && convCheck.NeedsConversion {
			// Only when a conversion will actually be performed does the stored
			// file end up in the target format.
			resultMimeType = targetMimeType
		}
	}

	initFileName := originalFileName
	if userFileName != "" {
		initFileName = userFileName
		if filepath.Ext(initFileName) == "" {
			initFileName += filepath.Ext(originalFileName)
		}
	}

	finalFileName := initFileName
	if convCheck.NeedsConversion && convCheck.CanConvert {
		finalFileName = ReplaceExtension(finalFileName, GetExtensionForMimeType(targetMimeType))
	}

	wantsPreview := db.Config.PreviewEnabled(mediaType)
	return ProcessingPlan{
		MediaType:       mediaType,
		WantsConversion: wantsConversion,
		NeedsConversion: convCheck.NeedsConversion,
		CanConvert:      convCheck.CanConvert,
		WantsPreview:    wantsPreview,
		CanGenPreview:   wantsPreview && mc.CanCreatePreview(resultMimeType),
		InitMimeType:    originalMimeType,
		TargetMimeType:  targetMimeType,
		ResultMimeType:  resultMimeType,
		InitFileName:    initFileName,
		FinalFileName:   finalFileName,
	}
}

// DetermineConversionPlan evaluates the processing plan for a newly uploaded file.
// It returns customerrors.ErrBadMimeType if the classified media type is disallowed
// by the database configuration, or an error if the required conversion is unsupported.
func DetermineConversionPlan(mc media.MediaConverter, db repo.Database, originalMimeType string, originalFileName string, userFileName string) (ProcessingPlan, error) {
	normalizedMime := media.ResolveUploadMimeType(originalMimeType, originalFileName)
	if (normalizedMime == "" || normalizedMime == "application/octet-stream") && userFileName != "" {
		normalizedMime = media.ResolveUploadMimeType(normalizedMime, userFileName)
	}
	mediaType := media.ClassifyMimeType(normalizedMime)

	if !db.Config.IsAllowed(mediaType) {
		return ProcessingPlan{MediaType: mediaType, InitMimeType: normalizedMime}, customerrors.ErrBadMimeType
	}

	plan := determinePlanForMediaType(mc, db, mediaType, normalizedMime, originalFileName, userFileName)
	if plan.NeedsConversion && !plan.CanConvert {
		return plan, fmt.Errorf("cannot convert %v to target mime type %v", plan.InitMimeType, plan.TargetMimeType)
	}
	return plan, nil
}

// DeterminePlanForEntry evaluates the processing plan for an entry that is already
// stored in the database (e.g. a queued entry picked up by a worker).
func DeterminePlanForEntry(mc media.MediaConverter, db repo.Database, entry repo.Entry) ProcessingPlan {
	mediaType := entry.MediaType
	if !mediaType.IsValid() {
		mediaType = media.ClassifyMimeType(entry.MimeType)
	}
	plan := determinePlanForMediaType(mc, db, mediaType, entry.MimeType, entry.FileName, "")
	if entry.PreviewSize > 0 {
		plan.WantsPreview = false
		plan.CanGenPreview = false
	}
	return plan
}

// GetExtensionForMimeType returns the preferred file extension for a given MIME type (e.g., ".opus")
func GetExtensionForMimeType(mimeType string) string {
	mimeType = media.NormalizeMimeType(mimeType)
	var mimeToExtension = map[string]string{
		// Images
		"image/jpeg": "jpg",
		"image/png":  "png",
		"image/gif":  "gif",
		"image/webp": "webp",
		"image/avif": "avif",

		// Audio
		"audio/mpeg": "mp3",
		"audio/wav":  "wav",
		"audio/flac": "flac",
		"audio/opus": "opus",
		"audio/ogg":  "ogg",
		"audio/mp4":  "m4a",

		// Video
		"video/mp4":        "mp4",
		"video/webm":       "webm",
		"video/ogg":        "ogv",
		"video/x-matroska": "mkv",
		"video/x-msvideo":  "avi",
		"video/x-flv":      "flv",
		"video/quicktime":  "mov",
	}

	if ext, ok := mimeToExtension[mimeType]; ok {
		return "." + ext
	}

	// Fallback for unmapped types (e.g., "text/plain" -> ".plain")
	parts := strings.Split(mimeType, "/")
	if len(parts) == 2 {
		ext := strings.TrimPrefix(parts[1], "x-")
		return "." + ext
	}

	return ""
}

// ReplaceExtension replaces the extension of a filename with a new one.
func ReplaceExtension(filename string, newExt string) string {
	if filename == "" {
		return ""
	}
	if newExt == "" {
		return filename
	}
	ext := filepath.Ext(filename)
	base := strings.TrimSuffix(filename, ext)
	return base + newExt
}
