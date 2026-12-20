package repository

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"mediahub_oss/internal/shared/customerrors"
)

// MediaType represents the canonical media category of a database entry.
type MediaType uint8

const (
	MediaTypeUnknown MediaType = 0
	MediaTypeImage   MediaType = 1
	MediaTypeAudio   MediaType = 2
	MediaTypeVideo   MediaType = 3
	MediaTypeGeneric MediaType = 4
)

// AllMediaTypes returns the canonical list of valid media types in order.
func AllMediaTypes() []MediaType {
	return []MediaType{
		MediaTypeImage,
		MediaTypeAudio,
		MediaTypeVideo,
		MediaTypeGeneric,
	}
}

// IsValid reports whether m is one of the four canonical media types.
func (m MediaType) IsValid() bool {
	return m >= MediaTypeImage && m <= MediaTypeGeneric
}

// SupportsAutoProcessing reports whether automatic preview generation and
// transcoding apply to this media type (image, audio, video).
func (m MediaType) SupportsAutoProcessing() bool {
	return m == MediaTypeImage || m == MediaTypeAudio || m == MediaTypeVideo
}

// String returns the canonical lowercase name of the media type.
func (m MediaType) String() string {
	switch m {
	case MediaTypeImage:
		return "image"
	case MediaTypeAudio:
		return "audio"
	case MediaTypeVideo:
		return "video"
	case MediaTypeGeneric:
		return "generic"
	default:
		return "unknown"
	}
}

// ParseMediaType parses a canonical media type name or user-friendly alias
// (case-insensitive, whitespace-trimmed) into a MediaType.
func ParseMediaType(s string) (MediaType, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "image", "img", "images":
		return MediaTypeImage, true
	case "audio", "aud":
		return MediaTypeAudio, true
	case "video", "vid", "videos":
		return MediaTypeVideo, true
	case "generic", "gen", "other", "file", "files", "bin", "binary":
		return MediaTypeGeneric, true
	default:
		return MediaTypeUnknown, false
	}
}

func parseMediaTypeInt(v int64) (MediaType, error) {
	if v < int64(MediaTypeImage) || v > int64(MediaTypeGeneric) {
		return MediaTypeUnknown, fmt.Errorf("%w: media_type value %d out of range (1..%d)", customerrors.ErrValidation, v, MediaTypeGeneric)
	}
	return MediaType(v), nil
}

// ParseMediaTypeValue converts a string alias, MediaType, or integer value (1..4)
// from search filters into a validated MediaType.
func ParseMediaTypeValue(val any) (MediaType, error) {
	switch v := val.(type) {
	case string:
		mt, ok := ParseMediaType(v)
		if !ok {
			return MediaTypeUnknown, fmt.Errorf("%w: invalid media_type value %q", customerrors.ErrValidation, v)
		}
		return mt, nil
	case MediaType:
		return parseMediaTypeInt(int64(v))
	case uint8:
		return parseMediaTypeInt(int64(v))
	case int:
		return parseMediaTypeInt(int64(v))
	case int64:
		return parseMediaTypeInt(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return MediaTypeUnknown, fmt.Errorf("%w: media_type value %v must be an integer in 1..%d", customerrors.ErrValidation, v, MediaTypeGeneric)
		}
		return parseMediaTypeInt(int64(v))
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return MediaTypeUnknown, fmt.Errorf("%w: media_type value %q must be an integer in 1..%d", customerrors.ErrValidation, v.String(), MediaTypeGeneric)
		}
		return parseMediaTypeInt(i)
	default:
		return MediaTypeUnknown, fmt.Errorf("%w: invalid media_type value type %T", customerrors.ErrValidation, val)
	}
}

// ParseMediaTypeList parses a single or comma-separated list of media type
// names/aliases (e.g., "img" or "img,video") into a deduplicated slice.
// An empty/whitespace-only string returns nil, nil.
func ParseMediaTypeList(raw string) ([]MediaType, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}

	parts := strings.Split(trimmed, ",")
	result := make([]MediaType, 0, len(parts))
	var seen [5]bool
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			return nil, fmt.Errorf("%w: empty media_type in list %q", customerrors.ErrValidation, raw)
		}
		mt, ok := ParseMediaType(token)
		if !ok {
			return nil, fmt.Errorf("%w: invalid media_type %q", customerrors.ErrValidation, token)
		}
		if !seen[mt] {
			seen[mt] = true
			result = append(result, mt)
		}
	}
	return result, nil
}

// MarshalJSON serializes MediaType as its canonical lowercase string.
func (m MediaType) MarshalJSON() ([]byte, error) {
	return json.Marshal(m.String())
}

// UnmarshalJSON deserializes a string alias or integer code into MediaType.
func (m *MediaType) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*m = MediaTypeUnknown
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		if strings.TrimSpace(s) == "" {
			*m = MediaTypeUnknown
			return nil
		}
		parsed, ok := ParseMediaType(s)
		if !ok {
			return fmt.Errorf("invalid media_type %q", s)
		}
		*m = parsed
		return nil
	}
	var i int64
	if err := json.Unmarshal(data, &i); err == nil {
		parsed, err := ParseMediaTypeValue(i)
		if err != nil {
			return err
		}
		*m = parsed
		return nil
	}
	return fmt.Errorf("invalid media_type")
}

// Scan implements sql.Scanner for reading INTEGER / SMALLINT / TEXT media_type columns.
func (m *MediaType) Scan(value any) error {
	if value == nil {
		*m = MediaTypeUnknown
		return nil
	}
	if b, ok := value.([]byte); ok {
		value = string(b)
	}
	switch v := value.(type) {
	case int64, int, uint8, string:
		parsed, err := ParseMediaTypeValue(v)
		if err != nil {
			return err
		}
		*m = parsed
		return nil
	default:
		return fmt.Errorf("cannot scan type %T into MediaType", value)
	}
}

// Value implements driver.Valuer writing the compact integer code to SQL.
func (m MediaType) Value() (driver.Value, error) {
	if !m.IsValid() {
		return nil, fmt.Errorf("invalid media_type: %d", m)
	}
	return int64(m), nil
}

// MediaFields stores the typed, nullable media metadata columns for an entry.
// Zero values indicate unset/NULL fields and are omitted in JSON.
type MediaFields struct {
	Width    uint64  `json:"width,omitempty"`
	Height   uint64  `json:"height,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Channels uint8   `json:"channels,omitempty"`
}

// FieldValue returns the named media field value and whether it is currently set.
func (mf MediaFields) FieldValue(name string) (any, bool) {
	switch name {
	case "width":
		if mf.Width > 0 {
			return mf.Width, true
		}
	case "height":
		if mf.Height > 0 {
			return mf.Height, true
		}
	case "duration":
		if mf.Duration > 0 {
			return mf.Duration, true
		}
	case "channels":
		if mf.Channels > 0 {
			return mf.Channels, true
		}
	}
	return nil, false
}

// IsMissingFor reports whether any required media metadata field for mt is unset
// or holds a non-positive placeholder value.
func (mf MediaFields) IsMissingFor(mt MediaType) bool {
	switch mt {
	case MediaTypeImage:
		return mf.Width == 0 || mf.Height == 0
	case MediaTypeVideo:
		return mf.Width == 0 || mf.Height == 0 || mf.Duration <= 0
	case MediaTypeAudio:
		return mf.Duration <= 0 || mf.Channels == 0
	default:
		return false
	}
}

// RestrictTo clears any media fields that do not apply to the given MediaType.
func (mf MediaFields) RestrictTo(mt MediaType) MediaFields {
	switch mt {
	case MediaTypeImage:
		return MediaFields{Width: mf.Width, Height: mf.Height}
	case MediaTypeAudio:
		return MediaFields{Duration: mf.Duration, Channels: mf.Channels}
	case MediaTypeVideo:
		return MediaFields{Width: mf.Width, Height: mf.Height, Duration: mf.Duration}
	default:
		return MediaFields{}
	}
}
