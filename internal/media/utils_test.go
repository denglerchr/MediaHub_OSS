package media_test

import (
	"testing"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
)

func TestNormalizeMimeType(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		// Images
		{"webp", "image/webp"},
		{"image/webp", "image/webp"},
		{".webp", "image/webp"},
		{"jpg", "image/jpeg"},
		{"jpeg", "image/jpeg"},
		{"image/jpeg", "image/jpeg"},
		{"image/jpg", "image/jpeg"},
		{"png", "image/png"},
		{"image/png", "image/png"},
		{"gif", "image/gif"},
		{"image/gif", "image/gif"},
		{"avif", "image/avif"},
		{"image/avif", "image/avif"},
		{"  IMAGE/WEBP  ", "image/webp"},
		{".PNG", "image/png"},

		// Audio
		{"mp3", "audio/mpeg"},
		{"audio/mp3", "audio/mpeg"},
		{"audio/mpeg", "audio/mpeg"},
		{"wav", "audio/wav"},
		{"wave", "audio/wav"},
		{"audio/wav", "audio/wav"},
		{"audio/wave", "audio/wav"},
		{"audio/x-wav", "audio/wav"},
		{"flac", "audio/flac"},
		{"audio/flac", "audio/flac"},
		{"audio/x-flac", "audio/flac"},
		{"opus", "audio/opus"},
		{"audio/opus", "audio/opus"},
		{"ogg", "audio/ogg"},
		{"oga", "audio/ogg"},
		{"audio/ogg", "audio/ogg"},
		{"audio/x-ogg", "audio/ogg"},
		{"application/ogg", "audio/ogg"},
		{"m4a", "audio/mp4"},
		{"audio/m4a", "audio/mp4"},

		// Video
		{"mp4", "video/mp4"},
		{"video/mp4", "video/mp4"},
		{"webm", "video/webm"},
		{"video/webm", "video/webm"},
		{"ogv", "video/ogg"},
		{"video/ogg", "video/ogg"},
		{"mkv", "video/x-matroska"},
		{"avi", "video/x-msvideo"},
		{"flv", "video/x-flv"},
		{"mov", "video/quicktime"},

		// Other
		{"application/pdf", "application/pdf"},
		{"image/jpeg; charset=utf-8", "image/jpeg"},
		{"audio/ogg; codecs=opus", "audio/ogg"},
		{`video/mp4; codecs="avc1.42E01E"`, "video/mp4"},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			actual := media.NormalizeMimeType(tc.input)
			if actual != tc.expected {
				t.Errorf("NormalizeMimeType(%q) = %q, expected %q", tc.input, actual, tc.expected)
			}
		})
	}
}

func TestClassifyMimeType(t *testing.T) {
	tests := []struct {
		input    string
		expected repo.MediaType
	}{
		{"image/png", repo.MediaTypeImage},
		{"png", repo.MediaTypeImage},
		{"audio/mpeg", repo.MediaTypeAudio},
		{"mp3", repo.MediaTypeAudio},
		{"ogg", repo.MediaTypeAudio},
		{"application/ogg", repo.MediaTypeAudio},
		{"m4a", repo.MediaTypeAudio},
		{"video/mp4", repo.MediaTypeVideo},
		{"image/svg+xml", repo.MediaTypeGeneric},
		{"image/svg+xml; charset=utf-8", repo.MediaTypeGeneric},
		{"image/jpeg; charset=utf-8", repo.MediaTypeImage},
		{"audio/ogg; codecs=opus", repo.MediaTypeAudio},
		{`video/mp4; codecs="avc1"`, repo.MediaTypeVideo},
		{"application/pdf", repo.MediaTypeGeneric},
		{"unknown/type", repo.MediaTypeGeneric},
	}

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			actual := media.ClassifyMimeType(tc.input)
			if actual != tc.expected {
				t.Errorf("ClassifyMimeType(%q) = %v, expected %v", tc.input, actual, tc.expected)
			}
		})
	}
}
