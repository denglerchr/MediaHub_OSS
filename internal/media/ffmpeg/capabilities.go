package ffmpeg

import (
	"sort"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
)

// GetOutputMimeTypes dynamically returns recommended target formats based on our supportedConversions map.
func (c *FfmpegConverter) GetOutputMimeTypes(mediaType repo.MediaType) []string {
	if c == nil {
		return []string{}
	}
	outputs := make([]string, 0, len(c.supportedConversions)) // Micro-optimization: pre-allocate capacity
	for mime, profile := range c.supportedConversions {
		if profile.MediaType == mediaType && profile.IsRecommended {
			outputs = append(outputs, mime)
		}
	}

	// Sort to ensure the API response is consistent, as Go map iteration is random
	sort.Strings(outputs)
	return outputs
}

// CanCreatePreview determines if FFmpeg can generate a visual preview for this file.
func (c *FfmpegConverter) CanCreatePreview(inputMimeType string) bool {
	if !c.IsFFmpegAvailable() {
		return false
	}

	return media.ClassifyMimeType(inputMimeType).SupportsAutoProcessing()
}

// CanConvert checks if a conversion is possible based on our supportedConversions map and options.
func (c *FfmpegConverter) CanConvert(inputMimeType string, opts media.ConversionOptions) media.ConversionCheck {
	normInput := media.NormalizeMimeType(inputMimeType)

	normTarget := opts.TargetMimeType
	if normTarget == "" {
		normTarget = normInput
	} else {
		normTarget = media.NormalizeMimeType(normTarget)
	}

	// Check if conversion is needed: either format changes or image resizing is requested
	needsConversion := (normInput != normTarget) || opts.Width > 0 || opts.Height > 0
	canConvert := false

	// Check if we can convert
	if c.IsFFmpegAvailable() {
		mt := media.ClassifyMimeType(normInput)

		if mt.SupportsAutoProcessing() {
			// Video and audio do not support resolution resizing or fit options
			if (mt == repo.MediaTypeVideo || mt == repo.MediaTypeAudio) && (opts.Width > 0 || opts.Height > 0 || opts.Fit != "") {
				canConvert = false
			} else {
				if profile, exists := c.supportedConversions[normTarget]; exists && profile.MediaType == mt {
					canConvert = true
				}
			}
		}
	}

	return media.ConversionCheck{
		NeedsConversion: needsConversion,
		CanConvert:      canConvert,
	}
}
