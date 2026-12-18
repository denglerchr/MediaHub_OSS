package sqlutil

import (
	"fmt"
	"math"
	"strconv"

	repo "mediahub_oss/internal/repository"
)

// SignedSizeDelta returns newSize - oldSize clamped to the int64 range for database statistics updates.
func SignedSizeDelta(newSize, oldSize uint64) int64 {
	if newSize >= oldSize {
		diff := newSize - oldSize
		if diff > math.MaxInt64 {
			return math.MaxInt64
		}
		return int64(diff)
	}
	diff := oldSize - newSize
	if diff > math.MaxInt64 {
		return -math.MaxInt64
	}
	return -int64(diff)
}

// SetMediaFields populates the typed media columns in a SQL insert/update map,
// writing nil (SQL NULL) when a field holds its zero/unset value.
func SetMediaFields(target map[string]any, mf repo.MediaFields) {
	if mf.Width > 0 {
		target["width"] = mf.Width
	} else {
		target["width"] = nil
	}
	if mf.Height > 0 {
		target["height"] = mf.Height
	} else {
		target["height"] = nil
	}
	if mf.Duration > 0 {
		target["duration"] = mf.Duration
	} else {
		target["duration"] = nil
	}
	if mf.Channels > 0 {
		target["channels"] = mf.Channels
	} else {
		target["channels"] = nil
	}
}

// AsInt64 converts common SQL driver numeric/string scan values to int64.
func AsInt64(val any) int64 {
	switch v := val.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case int32:
		return int64(v)
	case int16:
		return int64(v)
	case int8:
		return int64(v)
	case uint64:
		return int64(v)
	case uint:
		return int64(v)
	case uint32:
		return int64(v)
	case uint16:
		return int64(v)
	case uint8:
		return int64(v)
	case float64:
		return int64(v)
	case float32:
		return int64(v)
	case []byte:
		parsed, _ := strconv.ParseInt(string(v), 10, 64)
		return parsed
	case string:
		parsed, _ := strconv.ParseInt(v, 10, 64)
		return parsed
	default:
		return 0
	}
}

// AsFloat64 converts common SQL driver numeric/string scan values to float64.
func AsFloat64(val any) float64 {
	switch v := val.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int64:
		return float64(v)
	case int:
		return float64(v)
	case int32:
		return float64(v)
	case []byte:
		parsed, _ := strconv.ParseFloat(string(v), 64)
		return parsed
	case string:
		parsed, _ := strconv.ParseFloat(v, 64)
		return parsed
	default:
		return 0
	}
}

// AsString converts common SQL driver text/byte scan values to string.
func AsString(val any) string {
	switch v := val.(type) {
	case string:
		return v
	case []byte:
		return string(v)
	default:
		return fmt.Sprint(v)
	}
}
