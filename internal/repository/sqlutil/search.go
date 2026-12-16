package sqlutil

import (
	"fmt"
	"math"
	"strings"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

var standardSearchFields = map[string]bool{
	"id": true, "timestamp": true, "created_at": true, "updated_at": true,
	"filesize": true, "preview_filesize": true, "filename": true, "status": true, "mime_type": true,
}

var validSearchOperators = map[string]bool{
	"=": true, "!=": true, ">": true, ">=": true, "<": true, "<=": true, "LIKE": true, "ILIKE": true,
}

// SearchDialect configures driver-specific SQL rendering differences for BuildSearchQuery.
type SearchDialect struct {
	CustomFieldsPrefix string
	MediaFieldAllowed  func(field string) bool
	CoordBoxExpr       func(cf repo.CustomFieldDef, box repo.BoundingBox) squirrel.Sqlizer
	FormatOperator     func(op string) string // optional; defaults to strings.ToUpper(op)
}

// IsValidSearchOperator reports whether op is an allowed scalar entry search operator.
func IsValidSearchOperator(op string) bool {
	return validSearchOperators[strings.ToUpper(op)]
}

// ValidateAndFormatSearchField validates field against standard, media, and non-coordinate
// custom fields and returns its safely double-quoted SQL column identifier.
func ValidateAndFormatSearchField(
	field string,
	mediaFieldAllowed func(string) bool,
	customFields []repo.CustomFieldDef,
	customFieldsPrefix string,
) (string, error) {
	if standardSearchFields[field] {
		return fmt.Sprintf(`"%s"`, field), nil
	}
	if mediaFieldAllowed != nil && mediaFieldAllowed(field) {
		return fmt.Sprintf(`"%s"`, field), nil
	}
	for _, cf := range customFields {
		if cf.Name == field {
			if cf.Type.IsCoordinate() {
				return "", fmt.Errorf("field '%s' is a coordinate field and cannot be used with scalar operators", field)
			}
			return fmt.Sprintf(`"%s%d"`, customFieldsPrefix, cf.ID), nil
		}
	}
	return "", fmt.Errorf("field '%s' is not allowed or does not exist", field)
}

// BuildSearchQuery constructs a parameterized SQL query and arguments for entry searches.
func BuildSearchQuery(
	builder squirrel.StatementBuilderType,
	dbID repo.ULID,
	req repo.SearchRequest,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
) (string, []any, error) {
	if dbID.IsZero() {
		return "", nil, fmt.Errorf("%w: invalid database id", customerrors.ErrValidation)
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())
	b := builder.Select("*").From(tableName)

	if req.Filter != nil && len(req.Filter.Conditions) > 0 {
		whereExpr, err := BuildSearchFilter(req.Filter, customFields, dialect)
		if err != nil {
			return "", nil, err
		}
		b = b.Where(whereExpr)
	}

	orderBy, err := buildSearchOrderBy(req.Sort, customFields, dialect)
	if err != nil {
		return "", nil, err
	}
	b = b.OrderBy(orderBy)

	if req.Pagination.Limit > 0 {
		b = b.Limit(uint64(req.Pagination.Limit))
	}
	if req.Pagination.Offset > 0 {
		b = b.Offset(uint64(req.Pagination.Offset))
	}

	query, args, err := b.ToSql()
	if err != nil {
		return "", nil, fmt.Errorf("failed to build search query: %w", err)
	}
	return query, args, nil
}

// BuildSearchFilter converts a FilterGroup into a parameterized Squirrel expression.
func BuildSearchFilter(
	filter *repo.FilterGroup,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
) (squirrel.Sqlizer, error) {
	return buildSearchFilter(filter, customFields, dialect, false)
}

// BuildBackfillFilter converts a persisted sync rule FilterGroup into a SQL predicate,
// evaluating conditions referencing deleted custom fields as FALSE ("1 = 0") to match MatchEntry.
func BuildBackfillFilter(
	filter *repo.FilterGroup,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
) (squirrel.Sqlizer, error) {
	return buildSearchFilter(filter, customFields, dialect, true)
}

func buildSearchFilter(
	filter *repo.FilterGroup,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
	deletedFieldsFalse bool,
) (squirrel.Sqlizer, error) {
	if filter == nil || len(filter.Conditions) == 0 {
		return nil, nil
	}
	isOr := strings.ToLower(filter.Operator) == "or"
	exprs := make([]squirrel.Sqlizer, 0, len(filter.Conditions))

	for _, cond := range filter.Conditions {
		expr, err := buildConditionExpr(cond, customFields, dialect, deletedFieldsFalse)
		if err != nil {
			return nil, err
		}
		exprs = append(exprs, expr)
	}

	if isOr {
		return squirrel.Or(exprs), nil
	}
	return squirrel.And(exprs), nil
}

func buildConditionExpr(
	cond repo.Condition,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
	deletedFieldsFalse bool,
) (squirrel.Sqlizer, error) {
	var matchedCF *repo.CustomFieldDef
	for i := range customFields {
		if customFields[i].Name == cond.Field {
			matchedCF = &customFields[i]
			break
		}
	}

	if matchedCF != nil && matchedCF.Type.IsCoordinate() {
		if strings.ToLower(cond.Operator) != "in_box" {
			return nil, fmt.Errorf("%w: operator '%s' is not supported on coordinate fields; only 'in_box' is allowed", customerrors.ErrValidation, cond.Operator)
		}
		box, err := repo.ParseBoundingBox(cond.Value)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
		}
		if dialect.CoordBoxExpr == nil {
			return nil, fmt.Errorf("missing coordinate bounding-box dialect builder")
		}
		return dialect.CoordBoxExpr(*matchedCF, box), nil
	}

	if deletedFieldsFalse && !standardSearchFields[cond.Field] &&
		(dialect.MediaFieldAllowed == nil || !dialect.MediaFieldAllowed(cond.Field)) &&
		matchedCF == nil {
		if IsValidSearchOperator(cond.Operator) || strings.ToLower(cond.Operator) == "in_box" {
			return squirrel.Expr("1 = 0"), nil
		}
	}

	if strings.ToLower(cond.Operator) == "in_box" {
		return nil, fmt.Errorf("%w: 'in_box' operator is only supported on coordinate fields", customerrors.ErrValidation)
	}

	safeField, err := ValidateAndFormatSearchField(cond.Field, dialect.MediaFieldAllowed, customFields, dialect.CustomFieldsPrefix)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
	}

	if !IsValidSearchOperator(cond.Operator) {
		return nil, fmt.Errorf("%w: invalid operator '%s'", customerrors.ErrValidation, cond.Operator)
	}

	sqlOp := strings.ToUpper(cond.Operator)
	if cond.Field == "status" {
		if sqlOp != "=" && sqlOp != "!=" {
			return nil, fmt.Errorf("%w: operator '%s' is not supported on status field; only '=' and '!=' are allowed", customerrors.ErrValidation, cond.Operator)
		}
		statusCode, err := parseStatusValue(cond.Value)
		if err != nil {
			return nil, err
		}
		return squirrel.Expr(fmt.Sprintf("%s %s ?", safeField, sqlOp), uint8(statusCode)), nil
	}

	if dialect.FormatOperator != nil {
		sqlOp = dialect.FormatOperator(cond.Operator)
	}

	return squirrel.Expr(fmt.Sprintf("%s %s ?", safeField, sqlOp), cond.Value), nil
}

func parseStatusValue(val any) (repo.EntryStatus, error) {
	switch v := val.(type) {
	case string:
		status, ok := repo.ParseEntryStatus(v)
		if !ok {
			return 0, fmt.Errorf("%w: invalid status value %q", customerrors.ErrValidation, v)
		}
		return status, nil
	case repo.EntryStatus:
		if v > repo.EntryStatusQueued {
			return 0, fmt.Errorf("%w: status value %d out of range (0..4)", customerrors.ErrValidation, v)
		}
		return v, nil
	case uint8:
		if v > uint8(repo.EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %d out of range (0..4)", customerrors.ErrValidation, v)
		}
		return repo.EntryStatus(v), nil
	case int:
		if v < 0 || v > int(repo.EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %d out of range (0..4)", customerrors.ErrValidation, v)
		}
		return repo.EntryStatus(v), nil
	case int64:
		if v < 0 || v > int64(repo.EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %d out of range (0..4)", customerrors.ErrValidation, v)
		}
		return repo.EntryStatus(v), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 0 || v > float64(repo.EntryStatusQueued) {
			return 0, fmt.Errorf("%w: status value %v must be an integer in 0..4", customerrors.ErrValidation, v)
		}
		return repo.EntryStatus(uint8(v)), nil
	default:
		return 0, fmt.Errorf("%w: invalid status value type %T", customerrors.ErrValidation, val)
	}
}

func buildSearchOrderBy(
	sort *repo.SortCriteria,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
) (string, error) {
	if sort == nil || sort.Field == "" {
		return "timestamp DESC", nil
	}

	for _, cf := range customFields {
		if cf.Name == sort.Field && cf.Type.IsCoordinate() {
			return "", fmt.Errorf("%w: sorting by coordinate fields is not supported", customerrors.ErrValidation)
		}
	}

	safeField, err := ValidateAndFormatSearchField(sort.Field, dialect.MediaFieldAllowed, customFields, dialect.CustomFieldsPrefix)
	if err != nil {
		return "", fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
	}

	dir := "DESC"
	if strings.ToLower(sort.Direction) == "asc" {
		dir = "ASC"
	}
	return fmt.Sprintf("%s %s", safeField, dir), nil
}
