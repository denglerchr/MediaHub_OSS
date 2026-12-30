package sqlutil

import (
	"fmt"
	"strings"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
)

// MaxFilterDepth and MaxFilterConditions bound recursive FilterGroup evaluation.
const (
	MaxFilterDepth      = 5
	MaxFilterConditions = 100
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

// FindCustomField looks up a custom field definition by exact name.
func FindCustomField(customFields []repo.CustomFieldDef, name string) (repo.CustomFieldDef, bool) {
	for _, cf := range customFields {
		if cf.Name == name {
			return cf, true
		}
	}
	return repo.CustomFieldDef{}, false
}

// ValidateFilterGroup validates a FilterGroup tree (including nested groups) using
// the exact rules enforced by BuildSearchFilter. Empty root groups are rejected.
func ValidateFilterGroup(filter *repo.FilterGroup, customFields []repo.CustomFieldDef) error {
	if filter == nil {
		return nil
	}
	total := 0
	return validateFilterGroup(filter, customFields, 1, &total)
}

func validateFilterGroup(filter *repo.FilterGroup, customFields []repo.CustomFieldDef, depth int, totalConditions *int) error {
	if depth > MaxFilterDepth {
		return fmt.Errorf("filter nesting depth exceeds maximum of %d", MaxFilterDepth)
	}
	op := strings.ToLower(strings.TrimSpace(filter.Operator))
	if op != "" && op != "and" && op != "or" {
		return fmt.Errorf("invalid filter operator %q (must be 'and' or 'or')", filter.Operator)
	}
	if len(filter.Conditions) == 0 && len(filter.Groups) == 0 {
		return fmt.Errorf("filter must contain at least one condition or sub-group")
	}
	*totalConditions += len(filter.Conditions)
	if *totalConditions > MaxFilterConditions {
		return fmt.Errorf("total filter conditions exceed maximum of %d", MaxFilterConditions)
	}
	for i, cond := range filter.Conditions {
		if _, err := buildConditionExpr(cond, customFields, SearchDialect{
			CoordBoxExpr: func(repo.CustomFieldDef, repo.BoundingBox) squirrel.Sqlizer { return squirrel.Expr("1=1") },
		}, false); err != nil {
			return fmt.Errorf("condition[%d]: %w", i, err)
		}
	}
	for i := range filter.Groups {
		if err := validateFilterGroup(&filter.Groups[i], customFields, depth+1, totalConditions); err != nil {
			return fmt.Errorf("group[%d]: %w", i, err)
		}
	}
	return nil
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
	if cf, ok := FindCustomField(customFields, field); ok {
		if cf.Type.IsCoordinate() {
			return "", fmt.Errorf("field '%s' is a coordinate field and cannot be used with scalar operators", field)
		}
		return fmt.Sprintf(`"%s%d"`, customFieldsPrefix, cf.ID), nil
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

	if req.Filter != nil && (len(req.Filter.Conditions) > 0 || len(req.Filter.Groups) > 0) {
		whereExpr, err := BuildSearchFilter(req.Filter, customFields, dialect)
		if err != nil {
			return "", nil, err
		}
		if whereExpr != nil {
			b = b.Where(whereExpr)
		}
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
	total := 0
	return buildSearchFilter(filter, customFields, dialect, false, 1, &total)
}

// BuildBackfillFilter converts a persisted sync rule FilterGroup into a SQL predicate,
// evaluating conditions referencing deleted custom fields as FALSE ("1 = 0") to match MatchEntry.
func BuildBackfillFilter(
	filter *repo.FilterGroup,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
) (squirrel.Sqlizer, error) {
	total := 0
	return buildSearchFilter(filter, customFields, dialect, true, 1, &total)
}

func buildSearchFilter(
	filter *repo.FilterGroup,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
	deletedFieldsFalse bool,
	depth int,
	totalConditions *int,
) (squirrel.Sqlizer, error) {
	if filter == nil {
		return nil, nil
	}
	if depth > MaxFilterDepth {
		return nil, fmt.Errorf("%w: filter nesting depth exceeds maximum of %d", customerrors.ErrValidation, MaxFilterDepth)
	}
	op := strings.ToLower(strings.TrimSpace(filter.Operator))
	if op != "" && op != "and" && op != "or" {
		return nil, fmt.Errorf("%w: invalid filter operator %q (must be 'and' or 'or')", customerrors.ErrValidation, filter.Operator)
	}
	if len(filter.Conditions) == 0 && len(filter.Groups) == 0 {
		if depth > 1 {
			return nil, fmt.Errorf("%w: nested filter group must contain at least one condition or sub-group", customerrors.ErrValidation)
		}
		return nil, nil
	}

	*totalConditions += len(filter.Conditions)
	if *totalConditions > MaxFilterConditions {
		return nil, fmt.Errorf("%w: total filter conditions exceed maximum of %d", customerrors.ErrValidation, MaxFilterConditions)
	}

	isOr := op == "or"
	exprs := make([]squirrel.Sqlizer, 0, len(filter.Conditions)+len(filter.Groups))

	for _, cond := range filter.Conditions {
		expr, err := buildConditionExpr(cond, customFields, dialect, deletedFieldsFalse)
		if err != nil {
			return nil, err
		}
		exprs = append(exprs, expr)
	}

	for i := range filter.Groups {
		subExpr, err := buildSearchFilter(&filter.Groups[i], customFields, dialect, deletedFieldsFalse, depth+1, totalConditions)
		if err != nil {
			return nil, err
		}
		if subExpr != nil {
			exprs = append(exprs, subExpr)
		}
	}

	if len(exprs) == 0 {
		return nil, nil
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
	matchedCF, hasCF := FindCustomField(customFields, cond.Field)

	opLower := strings.ToLower(strings.TrimSpace(cond.Operator))
	if hasCF && matchedCF.Type.IsCoordinate() {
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
		return dialect.CoordBoxExpr(matchedCF, box), nil
	}

	isInBox := opLower == "in_box"
	if !isInBox && !IsValidSearchOperator(cond.Operator) {
		return nil, fmt.Errorf("%w: invalid operator '%s'", customerrors.ErrValidation, cond.Operator)
	}

	safeField, err := ValidateAndFormatSearchField(cond.Field, customFields, dialect.CustomFieldsPrefix)
	if err != nil && deletedFieldsFalse {
		return squirrel.Expr("1 = 0"), nil
	}
	if isInBox {
		return nil, fmt.Errorf("%w: 'in_box' operator is only supported on coordinate fields", customerrors.ErrValidation)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
	}

	sqlOp := strings.ToUpper(strings.TrimSpace(cond.Operator))
	if cond.Field == "status" {
		return buildEnumConditionExpr(safeField, cond.Field, sqlOp, cond.Value, func(v any) (uint8, error) {
			code, err := repo.ParseEntryStatusValue(v)
			return uint8(code), err
		})
	}
	if cond.Field == "media_type" {
		return buildEnumConditionExpr(safeField, cond.Field, sqlOp, cond.Value, func(v any) (uint8, error) {
			mt, err := repo.ParseMediaTypeValue(v)
			return uint8(mt), err
		})
	}
	isLike := sqlOp == "LIKE" || sqlOp == "ILIKE"
	if isLike {
		if _, ok := cond.Value.(string); !ok {
			return nil, fmt.Errorf("%w: operator %s requires a non-nil string pattern", customerrors.ErrValidation, sqlOp)
		}
	}

	if dialect.FormatOperator != nil {
		sqlOp = dialect.FormatOperator(sqlOp)
	}

	if isLike {
		return squirrel.Expr(fmt.Sprintf("%s %s ? ESCAPE '\\'", safeField, sqlOp), cond.Value), nil
	}
	return squirrel.Expr(fmt.Sprintf("%s %s ?", safeField, sqlOp), cond.Value), nil
}

func buildEnumConditionExpr(
	safeField, rawField, sqlOp string,
	value any,
	parse func(any) (uint8, error),
) (squirrel.Sqlizer, error) {
	if sqlOp != "=" && sqlOp != "!=" {
		return nil, fmt.Errorf("%w: operator '%s' is not supported on %s field; only '=' and '!=' are allowed", customerrors.ErrValidation, sqlOp, rawField)
	}
	code, err := parse(value)
	if err != nil {
		return nil, err
	}
	return squirrel.Expr(fmt.Sprintf("%s %s ?", safeField, sqlOp), code), nil
}

func buildSearchOrderBy(
	sort *repo.SortCriteria,
	customFields []repo.CustomFieldDef,
	dialect SearchDialect,
) (string, error) {
	if sort == nil || sort.Field == "" {
		return "timestamp DESC", nil
	}

	if cf, ok := FindCustomField(customFields, sort.Field); ok && cf.Type.IsCoordinate() {
		return "", fmt.Errorf("%w: sorting by coordinate fields is not supported", customerrors.ErrValidation)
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
