package outbound

import (
	"cmp"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
)

// ValidateFilterGroup validates a FilterGroup (including nested sub-groups) against
// a database's unified schema and defined custom fields, reusing /entries/search rules.
func ValidateFilterGroup(filter *repo.FilterGroup, customFields []repo.CustomFieldDef) error {
	return sqlutil.ValidateFilterGroup(filter, customFields)
}

func findCustomField(customFields []repo.CustomFieldDef, name string) (repo.CustomFieldDef, bool) {
	return sqlutil.FindCustomField(customFields, name)
}

// MatchEntry evaluates a FilterGroup (including nested sub-groups) in memory against an Entry.
// A nil or empty filter always evaluates to true. If a referenced field has been
// deleted or is unset, that condition evaluates to false.
func MatchEntry(filter *repo.FilterGroup, entry repo.Entry, customFields []repo.CustomFieldDef) bool {
	if filter == nil || (len(filter.Conditions) == 0 && len(filter.Groups) == 0) {
		return true
	}

	isOr := strings.ToLower(strings.TrimSpace(filter.Operator)) == "or"
	for _, cond := range filter.Conditions {
		matched := matchCondition(cond, entry, customFields)
		if isOr && matched {
			return true
		}
		if !isOr && !matched {
			return false
		}
	}
	for i := range filter.Groups {
		matched := MatchEntry(&filter.Groups[i], entry, customFields)
		if isOr && matched {
			return true
		}
		if !isOr && !matched {
			return false
		}
	}
	return !isOr
}

func matchCondition(cond repo.Condition, entry repo.Entry, customFields []repo.CustomFieldDef) bool {
	matchedCF, hasCF := findCustomField(customFields, cond.Field)

	val, exists := resolveEntryFieldValue(cond.Field, entry)
	if !exists || val == nil {
		return false
	}

	op := strings.ToUpper(strings.TrimSpace(cond.Operator))
	if op == "IN_BOX" {
		if !hasCF || !matchedCF.Type.IsCoordinate() {
			return false
		}
		box, err := repo.ParseBoundingBox(cond.Value)
		if err != nil {
			return false
		}
		coord, err := repo.ParseCoordinate(val)
		if err != nil {
			return false
		}
		if coord.Latitude < box.MinLat || coord.Latitude > box.MaxLat {
			return false
		}
		if box.MinLng <= box.MaxLng {
			return coord.Longitude >= box.MinLng && coord.Longitude <= box.MaxLng
		}
		// Antimeridian wrap: [MinLng, 180] OR [-180, MaxLng]
		return coord.Longitude >= box.MinLng || coord.Longitude <= box.MaxLng
	}

	if cond.Field == "status" {
		lhs, err1 := repo.ParseEntryStatusValue(val)
		rhs, err2 := repo.ParseEntryStatusValue(cond.Value)
		if err1 != nil || err2 != nil {
			return false
		}
		switch op {
		case "=":
			return lhs == rhs
		case "!=":
			return lhs != rhs
		default:
			return false
		}
	}
	if cond.Field == "media_type" {
		lhs, err1 := repo.ParseMediaTypeValue(val)
		rhs, err2 := repo.ParseMediaTypeValue(cond.Value)
		if err1 != nil || err2 != nil {
			return false
		}
		switch op {
		case "=":
			return lhs == rhs
		case "!=":
			return lhs != rhs
		default:
			return false
		}
	}

	switch op {
	case "LIKE":
		lhs, ok1 := val.(string)
		rhs, ok2 := cond.Value.(string)
		return ok1 && ok2 && matchSQLLike(lhs, rhs, true)
	case "ILIKE":
		lhs, ok1 := val.(string)
		rhs, ok2 := cond.Value.(string)
		return ok1 && ok2 && matchSQLLike(lhs, rhs, false)
	case "=", "!=", ">", ">=", "<", "<=":
		return compareValues(val, cond.Value, op)
	default:
		return false
	}
}

func resolveEntryFieldValue(field string, entry repo.Entry) (any, bool) {
	switch field {
	case "id":
		return entry.ID, true
	case "timestamp":
		if entry.Timestamp.IsZero() {
			return nil, false
		}
		return entry.Timestamp.UnixMilli(), true
	case "created_at":
		return entry.CreatedAt.UnixMilli(), true
	case "updated_at":
		return entry.UpdatedAt.UnixMilli(), true
	case "filesize":
		return entry.Size, true
	case "preview_filesize":
		return entry.PreviewSize, true
	case "filename":
		return entry.FileName, true
	case "status":
		return entry.Status, true
	case "media_type":
		return entry.MediaType, true
	case "mime_type":
		return entry.MimeType, true
	}

	if v, ok := entry.MediaFields.FieldValue(field); ok {
		return v, true
	}
	if entry.CustomFields != nil {
		if v, ok := entry.CustomFields[field]; ok {
			return v, true
		}
	}
	return nil, false
}

func compareOrdered[T cmp.Ordered](a, b T, op string) bool {
	switch op {
	case "=":
		return a == b
	case "!=":
		return a != b
	case ">":
		return a > b
	case ">=":
		return a >= b
	case "<":
		return a < b
	case "<=":
		return a <= b
	default:
		return false
	}
}

func compareValues(lhs, rhs any, op string) bool {
	if b1, ok1 := lhs.(bool); ok1 {
		if b2, ok2 := rhs.(bool); ok2 {
			switch op {
			case "=":
				return b1 == b2
			case "!=":
				return b1 != b2
			default:
				return false
			}
		}
	}

	if s1, ok1 := lhs.(string); ok1 {
		if s2, ok2 := rhs.(string); ok2 {
			return compareOrdered(s1, s2, op)
		}
		return false
	}

	if n1, ok1 := asFloat64(lhs); ok1 {
		if n2, ok2 := asFloat64(rhs); ok2 {
			return compareOrdered(n1, n2, op)
		}
	}

	return false
}

func asFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		f := float64(n)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case json.Number:
		f, err := n.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

// matchSQLLike evaluates SQL LIKE / ILIKE patterns supporting '%' (any run of runes)
// and '_' (single rune), with '\' escaping.
func matchSQLLike(str, pattern string, caseSensitive bool) bool {
	if !caseSensitive {
		str = strings.ToLower(str)
		pattern = strings.ToLower(pattern)
	}

	type patToken struct {
		wildcardAny    bool
		wildcardSingle bool
		ch             rune
	}

	tokens := make([]patToken, 0, len(pattern))
	for i := 0; i < len(pattern); {
		r, size := utf8.DecodeRuneInString(pattern[i:])
		i += size
		if r == '\\' && i < len(pattern) {
			nextR, nextSize := utf8.DecodeRuneInString(pattern[i:])
			i += nextSize
			tokens = append(tokens, patToken{ch: nextR})
			continue
		}
		switch r {
		case '%':
			// Collapse consecutive '%' tokens to prevent exponential backtracking.
			if len(tokens) == 0 || !tokens[len(tokens)-1].wildcardAny {
				tokens = append(tokens, patToken{wildcardAny: true})
			}
		case '_':
			tokens = append(tokens, patToken{wildcardSingle: true})
		default:
			tokens = append(tokens, patToken{ch: r})
		}
	}

	runes := []rune(str)
	si, pi := 0, 0
	starIdx, matchIdx := -1, 0

	for si < len(runes) {
		if pi < len(tokens) && !tokens[pi].wildcardAny && (tokens[pi].wildcardSingle || tokens[pi].ch == runes[si]) {
			si++
			pi++
		} else if pi < len(tokens) && tokens[pi].wildcardAny {
			starIdx = pi
			matchIdx = si
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			si = matchIdx
		} else {
			return false
		}
	}

	for pi < len(tokens) && tokens[pi].wildcardAny {
		pi++
	}
	return pi == len(tokens)
}
