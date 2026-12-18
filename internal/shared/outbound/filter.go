package outbound

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
)

// ValidateFilterGroup validates a FilterGroup against a database's unified schema
// and defined custom fields, reusing the exact field/operator rules of /entries/search.
func ValidateFilterGroup(filter *repo.FilterGroup, customFields []repo.CustomFieldDef) error {
	if filter == nil {
		return nil
	}
	op := strings.ToLower(strings.TrimSpace(filter.Operator))
	if op != "" && op != "and" && op != "or" {
		return fmt.Errorf("invalid filter operator %q (must be 'and' or 'or')", filter.Operator)
	}
	if len(filter.Conditions) == 0 {
		return fmt.Errorf("filter must contain at least one condition")
	}

	for i, cond := range filter.Conditions {
		if err := validateCondition(cond, customFields); err != nil {
			return fmt.Errorf("condition[%d]: %w", i, err)
		}
	}
	return nil
}

func findCustomField(customFields []repo.CustomFieldDef, name string) (repo.CustomFieldDef, bool) {
	for _, cf := range customFields {
		if cf.Name == name {
			return cf, true
		}
	}
	return repo.CustomFieldDef{}, false
}

func validateCondition(cond repo.Condition, customFields []repo.CustomFieldDef) error {
	matchedCF, hasCF := findCustomField(customFields, cond.Field)

	condOpLower := strings.ToLower(strings.TrimSpace(cond.Operator))
	if hasCF && matchedCF.Type.IsCoordinate() {
		if condOpLower != "in_box" {
			return fmt.Errorf("operator %q is not supported on coordinate field %q; only 'in_box' is allowed", cond.Operator, cond.Field)
		}
		if _, err := repo.ParseBoundingBox(cond.Value); err != nil {
			return err
		}
		return nil
	}

	if condOpLower == "in_box" {
		return fmt.Errorf("'in_box' operator is only supported on coordinate fields")
	}

	if _, err := sqlutil.ValidateAndFormatSearchField(cond.Field, customFields, ""); err != nil {
		return err
	}

	sqlOp := strings.ToUpper(strings.TrimSpace(cond.Operator))
	if !sqlutil.IsValidSearchOperator(sqlOp) {
		return fmt.Errorf("invalid operator %q", cond.Operator)
	}
	if cond.Field == "status" {
		if sqlOp != "=" && sqlOp != "!=" {
			return fmt.Errorf("operator %q is not supported on status field; only '=' and '!=' are allowed", cond.Operator)
		}
		if _, err := repo.ParseEntryStatusValue(cond.Value); err != nil {
			return err
		}
	}
	if cond.Field == "media_type" {
		if sqlOp != "=" && sqlOp != "!=" {
			return fmt.Errorf("operator %q is not supported on media_type field; only '=' and '!=' are allowed", cond.Operator)
		}
		if _, err := repo.ParseMediaTypeValue(cond.Value); err != nil {
			return err
		}
	}

	if sqlOp == "LIKE" || sqlOp == "ILIKE" {
		if _, ok := cond.Value.(string); !ok {
			return fmt.Errorf("operator %s requires a non-nil string pattern", sqlOp)
		}
	}

	return nil
}

// MatchEntry evaluates a FilterGroup in memory against an Entry.
// A nil or empty filter always evaluates to true. If a referenced field has been
// deleted or is unset, that condition evaluates to false.
func MatchEntry(filter *repo.FilterGroup, entry repo.Entry, customFields []repo.CustomFieldDef) bool {
	if filter == nil || len(filter.Conditions) == 0 {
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
	return !isOr
}

func matchCondition(cond repo.Condition, entry repo.Entry, customFields []repo.CustomFieldDef) bool {
	matchedCF, _ := findCustomField(customFields, cond.Field)

	val, exists := resolveEntryFieldValue(cond.Field, entry)
	if !exists || val == nil {
		return false
	}

	op := strings.ToUpper(strings.TrimSpace(cond.Operator))
	if op == "IN_BOX" {
		if matchedCF.Type != repo.CustomFieldTypeUnknown && !matchedCF.Type.IsCoordinate() {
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
