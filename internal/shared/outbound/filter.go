package outbound

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"mediahub_oss/internal/media"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
)

// ValidateFilterGroup validates a FilterGroup against a database's content_type
// and defined custom fields, reusing the exact field/operator rules of /entries/search.
func ValidateFilterGroup(filter *repo.FilterGroup, contentType string, customFields []repo.CustomFieldDef) error {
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

	mediaAllowed := buildMediaFieldAllowedFn(contentType)
	for i, cond := range filter.Conditions {
		if err := validateCondition(cond, mediaAllowed, customFields); err != nil {
			return fmt.Errorf("condition[%d]: %w", i, err)
		}
	}
	return nil
}

func buildMediaFieldAllowedFn(contentType string) func(string) bool {
	fields, err := media.GetMetadataFields(contentType)
	if err != nil || len(fields) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(fields))
	for _, f := range fields {
		allowed[f.Name] = true
	}
	return func(name string) bool {
		return allowed[name]
	}
}

func validateCondition(cond repo.Condition, mediaAllowed func(string) bool, customFields []repo.CustomFieldDef) error {
	var matchedCF *repo.CustomFieldDef
	for i := range customFields {
		if customFields[i].Name == cond.Field {
			matchedCF = &customFields[i]
			break
		}
	}

	condOpLower := strings.ToLower(strings.TrimSpace(cond.Operator))
	if matchedCF != nil && matchedCF.Type.IsCoordinate() {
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

	if _, err := sqlutil.ValidateAndFormatSearchField(cond.Field, mediaAllowed, customFields, ""); err != nil {
		return err
	}

	if !sqlutil.IsValidSearchOperator(cond.Operator) {
		return fmt.Errorf("invalid operator %q", cond.Operator)
	}

	sqlOp := strings.ToUpper(strings.TrimSpace(cond.Operator))
	if cond.Field == "status" {
		if sqlOp != "=" && sqlOp != "!=" {
			return fmt.Errorf("operator %q is not supported on status field; only '=' and '!=' are allowed", cond.Operator)
		}
		if _, err := parseStatusForEval(cond.Value); err != nil {
			return err
		}
	}

	if (sqlOp == "LIKE" || sqlOp == "ILIKE") && cond.Value != nil {
		if _, ok := cond.Value.(string); !ok {
			return fmt.Errorf("operator %s requires a string pattern", sqlOp)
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
	// Coordinate fields have explicit schema typing or map values.
	var cfType repo.CustomFieldType
	for _, cf := range customFields {
		if cf.Name == cond.Field {
			cfType = cf.Type
			break
		}
	}

	val, exists := resolveEntryFieldValue(cond.Field, entry)
	if !exists || val == nil {
		return false
	}

	op := strings.ToUpper(strings.TrimSpace(cond.Operator))
	if op == "IN_BOX" {
		if cfType != repo.CustomFieldTypeUnknown && !cfType.IsCoordinate() {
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
		lhs, ok1 := parseStatusForEval(val)
		rhs, ok2 := parseStatusForEval(cond.Value)
		if ok1 != nil || ok2 != nil {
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
		lhs, ok1 := asString(val)
		rhs, ok2 := asString(cond.Value)
		return ok1 && ok2 && matchSQLLike(lhs, rhs, true)
	case "ILIKE":
		lhs, ok1 := asString(val)
		rhs, ok2 := asString(cond.Value)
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
	case "mime_type":
		return entry.MimeType, true
	}

	if entry.MediaFields != nil {
		if v, ok := entry.MediaFields[field]; ok {
			return v, true
		}
	}
	if entry.CustomFields != nil {
		if v, ok := entry.CustomFields[field]; ok {
			return v, true
		}
	}
	return nil, false
}

func parseStatusForEval(val any) (repo.EntryStatus, error) {
	switch v := val.(type) {
	case repo.EntryStatus:
		return v, nil
	case string:
		status, ok := repo.ParseEntryStatus(v)
		if !ok {
			return 0, fmt.Errorf("invalid status value %q", v)
		}
		return status, nil
	case int:
		return parseStatusNumber(float64(v))
	case int64:
		return parseStatusNumber(float64(v))
	case uint8:
		return parseStatusNumber(float64(v))
	case float64:
		return parseStatusNumber(v)
	default:
		return 0, fmt.Errorf("invalid status type %T", val)
	}
}

func parseStatusNumber(v float64) (repo.EntryStatus, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 0 || v > float64(repo.EntryStatusQueued) {
		return 0, fmt.Errorf("status value %v out of range", v)
	}
	return repo.EntryStatus(uint8(v)), nil
}

func compareValues(lhs, rhs any, op string) bool {
	if b1, ok1 := asBool(lhs); ok1 {
		if b2, ok2 := asBool(rhs); ok2 {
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

	if n1, ok1 := asFloat64(lhs); ok1 {
		if n2, ok2 := asFloat64(rhs); ok2 {
			switch op {
			case "=":
				return n1 == n2
			case "!=":
				return n1 != n2
			case ">":
				return n1 > n2
			case ">=":
				return n1 >= n2
			case "<":
				return n1 < n2
			case "<=":
				return n1 <= n2
			}
		}
	}

	s1, ok1 := asString(lhs)
	s2, ok2 := asString(rhs)
	if !ok1 || !ok2 {
		return false
	}
	switch op {
	case "=":
		return s1 == s2
	case "!=":
		return s1 != s2
	case ">":
		return s1 > s2
	case ">=":
		return s1 >= s2
	case "<":
		return s1 < s2
	case "<=":
		return s1 <= s2
	default:
		return false
	}
}

func asBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

func asFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), !math.IsNaN(float64(n))
	case float64:
		return n, !math.IsNaN(n)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil && !math.IsNaN(f)
	default:
		return 0, false
	}
}

func asString(v any) (string, bool) {
	if s, ok := v.(string); ok {
		return s, true
	}
	return "", false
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

	var tokens []patToken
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
