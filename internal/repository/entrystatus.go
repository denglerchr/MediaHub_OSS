package repository

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"mediahub_oss/internal/shared/customerrors"
)

// EntryStatus represents the status of a database media entry.
type EntryStatus uint8

// Status constants used for the Entry
const (
	EntryStatusReady      EntryStatus = 0x00
	EntryStatusProcessing EntryStatus = 0x01
	EntryStatusError      EntryStatus = 0x02
	EntryStatusDeleting   EntryStatus = 0x03
	EntryStatusQueued     EntryStatus = 0x04
)

// ParseEntryStatus parses a status name (trimmed, case-insensitive) into an EntryStatus.
func ParseEntryStatus(s string) (EntryStatus, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ready":
		return EntryStatusReady, true
	case "processing":
		return EntryStatusProcessing, true
	case "error":
		return EntryStatusError, true
	case "deleting":
		return EntryStatusDeleting, true
	case "queued":
		return EntryStatusQueued, true
	default:
		return 0, false
	}
}

// GetAllEntryStatuses provides a centralized list of all valid statuses.
func GetAllEntryStatuses() []EntryStatus {
	return []EntryStatus{
		EntryStatusReady,
		EntryStatusProcessing,
		EntryStatusError,
		EntryStatusDeleting,
		EntryStatusQueued,
	}
}

func GetEntryStatusString(status EntryStatus) string {
	switch status {
	case EntryStatusReady:
		return "ready"
	case EntryStatusProcessing:
		return "processing"
	case EntryStatusError:
		return "error"
	case EntryStatusDeleting:
		return "deleting"
	case EntryStatusQueued:
		return "queued"
	default:
		return "unknown"
	}
}

// ParseEntryStatusValue converts a string, EntryStatus, or integer/float status value
// from search filters into a validated EntryStatus.
func ParseEntryStatusValue(val any) (EntryStatus, error) {
	switch v := val.(type) {
	case string:
		status, ok := ParseEntryStatus(v)
		if !ok {
			return 0, fmt.Errorf("%w: invalid status value %q", customerrors.ErrValidation, v)
		}
		return status, nil
	case EntryStatus:
		if v > EntryStatusQueued {
			return 0, fmt.Errorf("%w: status value %d out of range (0..%d)", customerrors.ErrValidation, v, EntryStatusQueued)
		}
		return v, nil
	case uint8:
		if v > uint8(EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %d out of range (0..%d)", customerrors.ErrValidation, v, EntryStatusQueued)
		}
		return EntryStatus(v), nil
	case int:
		if v < 0 || v > int(EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %d out of range (0..%d)", customerrors.ErrValidation, v, EntryStatusQueued)
		}
		return EntryStatus(v), nil
	case int64:
		if v < 0 || v > int64(EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %d out of range (0..%d)", customerrors.ErrValidation, v, EntryStatusQueued)
		}
		return EntryStatus(v), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 0 || v > float64(EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %v must be an integer in 0..%d", customerrors.ErrValidation, v, EntryStatusQueued)
		}
		return EntryStatus(uint8(v)), nil
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return 0, fmt.Errorf("%w: status value %q must be an integer in 0..%d", customerrors.ErrValidation, v.String(), EntryStatusQueued)
		}
		if i < 0 || i > int64(EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %d out of range (0..%d)", customerrors.ErrValidation, i, EntryStatusQueued)
		}
		return EntryStatus(i), nil
	default:
		return 0, fmt.Errorf("%w: invalid status value type %T", customerrors.ErrValidation, val)
	}
}
