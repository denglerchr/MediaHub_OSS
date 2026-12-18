package sqlutil

import (
	"fmt"
	"strings"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

var standardSearchFields = map[string]bool{
	"id": true, "timestamp": true, "created_at": true, "updated_at": true,
	"filesize": true, "preview_filesize": true, "filename": true, "status": true,
	"mime_type": true, "media_type": true,
	"width": true, "height": true, "duration": true, "channels": true,
}

var validSearchOperators = map[string]bool{
	"=": true, "!=": true, ">": true, ">=": true, "<": true, "<=": true, "LIKE": true, "ILIKE": true,
}

// SearchDialect configures driver-specific SQL rendering differences for BuildSearchQuery.
type SearchDialect struct {
	CustomFieldsPrefix string
	CoordBoxExpr       func(cf repo.CustomFieldDef, box repo.BoundingBox) squirrel.Sqlizer
	FormatOperator     func(op string) string // optional; defaults to strings.ToUpper(op)
}

// IsValidSearchOperator reports whether op is an allowed scalar entry search operator.
func IsValidSearchOperator(op string) bool {
	return validSearchOperators[strings.ToUpper(op)]
}

// ValidateAndFormatSearchField validates field against standard, unified media, and
// non-coordinate custom fields and returns its safely double-quoted SQL column identifier.
func ValidateAndFormatSearchField(
	field string,
	customFields []repo.CustomFieldDef,
	customFieldsPrefix string,
) (string, error) {
	if standardSearchFields[field] {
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
	op := strings.ToLower(strings.TrimSpace(filter.Operator))
	if op != "" && op != "and" && op != "or" {
		return nil, fmt.Errorf("%w: invalid filter operator %q (must be 'and' or 'or')", customerrors.ErrValidation, filter.Operator)
	}
	isOr := op == "or"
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

	opLower := strings.ToLower(strings.TrimSpace(cond.Operator))
	if matchedCF != nil && matchedCF.Type.IsCoordinate() {
		if opLower != "in_box" {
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

	isInBox := opLower == "in_box"
	if !isInBox && !IsValidSearchOperator(cond.Operator) {
		return nil, fmt.Errorf("%w: invalid operator '%s'", customerrors.ErrValidation, cond.Operator)
	}

	safeField, err := ValidateAndFormatSearchField(cond.Field, customFields, dialect.CustomFieldsPrefix)
	if err != nil {
		if deletedFieldsFalse {
			return squirrel.Expr("1 = 0"), nil
		}
		if isInBox {
			return nil, fmt.Errorf("%w: 'in_box' operator is only supported on coordinate fields", customerrors.ErrValidation)
		}
		return nil, fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
	}
	if isInBox {
		return nil, fmt.Errorf("%w: 'in_box' operator is only supported on coordinate fields", customerrors.ErrValidation)
	}

	sqlOp := strings.ToUpper(strings.TrimSpace(cond.Operator))
	if cond.Field == "status" {
		if sqlOp != "=" && sqlOp != "!=" {
			return nil, fmt.Errorf("%w: operator '%s' is not supported on status field; only '=' and '!=' are allowed", customerrors.ErrValidation, cond.Operator)
		}
		statusCode, err := repo.ParseEntryStatusValue(cond.Value)
		if err != nil {
			return nil, err
		}
		return squirrel.Expr(fmt.Sprintf("%s %s ?", safeField, sqlOp), uint8(statusCode)), nil
	}
	if cond.Field == "media_type" {
		if sqlOp != "=" && sqlOp != "!=" {
			return nil, fmt.Errorf("%w: operator '%s' is not supported on media_type field; only '=' and '!=' are allowed", customerrors.ErrValidation, cond.Operator)
		}
		mt, err := repo.ParseMediaTypeValue(cond.Value)
		if err != nil {
			return nil, err
		}
		return squirrel.Expr(fmt.Sprintf("%s %s ?", safeField, sqlOp), uint8(mt)), nil
	}
	if sqlOp == "LIKE" || sqlOp == "ILIKE" {
		if _, ok := cond.Value.(string); !ok {
			return nil, fmt.Errorf("%w: operator %s requires a non-nil string pattern", customerrors.ErrValidation, sqlOp)
		}
	}

	if dialect.FormatOperator != nil {
		sqlOp = dialect.FormatOperator(sqlOp)
	}

	return squirrel.Expr(fmt.Sprintf("%s %s ?", safeField, sqlOp), cond.Value), nil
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

	safeField, err := ValidateAndFormatSearchField(sort.Field, customFields, dialect.CustomFieldsPrefix)
	if err != nil {
		return "", fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
	}

	dir := "DESC"
	if strings.ToLower(strings.TrimSpace(sort.Direction)) == "asc" {
		dir = "ASC"
	}
	return fmt.Sprintf("%s %s", safeField, dir), nil
}
