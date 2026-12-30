package sqlutil_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/Masterminds/squirrel"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
	"mediahub_oss/internal/shared/customerrors"
	"mediahub_oss/internal/shared/ulid"
)

func TestBuildSearchQuery_StatusField(t *testing.T) {
	dbID := ulid.MustParse("01HGFB9Z5W7ABCDEFGHJKMNPQR")
	dialect := sqlutil.SearchDialect{}

	t.Run("string status values", func(t *testing.T) {
		cases := []struct {
			input    string
			op       string
			expected uint8
		}{
			{"ready", "=", uint8(repo.EntryStatusReady)},
			{"PROCESSING", "=", uint8(repo.EntryStatusProcessing)},
			{" Error ", "!=", uint8(repo.EntryStatusError)},
			{"deleting", "=", uint8(repo.EntryStatusDeleting)},
			{"Queued", "!=", uint8(repo.EntryStatusQueued)},
		}

		for _, tc := range cases {
			req := repo.SearchRequest{
				Filter: &repo.FilterGroup{
					Operator: "and",
					Conditions: []repo.Condition{
						{Field: "status", Operator: tc.op, Value: tc.input},
					},
				},
			}

			query, args, err := sqlutil.BuildSearchQuery(
				squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar),
				dbID,
				req,
				nil,
				dialect,
			)
			if err != nil {
				t.Fatalf("unexpected error for %q %s: %v", tc.input, tc.op, err)
			}
			wantClause := `"status" ` + tc.op + ` $1`
			if !strings.Contains(query, wantClause) {
				t.Fatalf("expected query %q to contain %q", query, wantClause)
			}
			if len(args) != 1 || args[0] != tc.expected {
				t.Fatalf("expected args [%d], got %#v", tc.expected, args)
			}
		}
	})

	t.Run("numeric status values", func(t *testing.T) {
		cases := []struct {
			name     string
			value    any
			expected uint8
		}{
			{"float64", float64(0), 0},
			{"int", int(1), 1},
			{"int64", int64(2), 2},
			{"uint8", uint8(3), 3},
			{"EntryStatus", repo.EntryStatusQueued, 4},
		}

		for _, tc := range cases {
			req := repo.SearchRequest{
				Filter: &repo.FilterGroup{
					Operator: "and",
					Conditions: []repo.Condition{
						{Field: "status", Operator: "=", Value: tc.value},
					},
				},
			}

			_, args, err := sqlutil.BuildSearchQuery(squirrel.StatementBuilder, dbID, req, nil, dialect)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", tc.name, err)
			}
			if len(args) != 1 || args[0] != tc.expected {
				t.Fatalf("%s: expected args [%d], got %#v", tc.name, tc.expected, args)
			}
		}
	})

	t.Run("invalid values and disallowed operators", func(t *testing.T) {
		cases := []struct {
			name string
			op   string
			val  any
		}{
			{"invalid string", "=", "unknown"},
			{"empty string", "=", ""},
			{"deleted string", "=", "deleted"},
			{"negative int", "=", -1},
			{"out of range int", "=", 5},
			{"out of range float", "=", float64(99)},
			{"fractional float", "=", float64(1.5)},
			{"NaN float", "=", math.NaN()},
			{"Inf float", "=", math.Inf(1)},
			{"boolean value", "=", true},
			{"nil value", "=", nil},
			{"LIKE operator", "LIKE", "ready"},
			{"ILIKE operator", "ILIKE", "ready"},
			{"gt operator", ">", "ready"},
			{"gte operator", ">=", 0},
			{"lt operator", "<", 4},
			{"lte operator", "<=", 4},
			{"in_box operator", "in_box", "ready"},
		}

		for _, tc := range cases {
			req := repo.SearchRequest{
				Filter: &repo.FilterGroup{
					Operator: "and",
					Conditions: []repo.Condition{
						{Field: "status", Operator: tc.op, Value: tc.val},
					},
				},
			}
			if _, _, err := sqlutil.BuildSearchQuery(squirrel.StatementBuilder, dbID, req, nil, dialect); !errors.Is(err, customerrors.ErrValidation) {
				t.Errorf("%s: expected ErrValidation, got %v", tc.name, err)
			}
		}
	})
}

func TestBuildSearchQuery_NestedGroups(t *testing.T) {
	dbID := ulid.MustParse("01HGFB9Z5W7ABCDEFGHJKMNPQR")
	customFields := []repo.CustomFieldDef{
		{ID: 1, Name: "notes", Type: repo.CustomFieldTypeText},
	}

	req := repo.SearchRequest{
		Filter: &repo.FilterGroup{
			Operator: "and",
			Conditions: []repo.Condition{
				{Field: "media_type", Operator: "=", Value: "video"},
			},
			Groups: []repo.FilterGroup{
				{
					Operator: "or",
					Conditions: []repo.Condition{
						{Field: "filename", Operator: "ILIKE", Value: "%vacation%"},
						{Field: "notes", Operator: "ILIKE", Value: "%vacation%"},
					},
				},
			},
		},
	}

	// PostgreSQL dialect keeps ILIKE
	pgQuery, pgArgs, err := sqlutil.BuildSearchQuery(
		squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar),
		dbID,
		req,
		customFields,
		sqlutil.SearchDialect{CustomFieldsPrefix: "cf_"},
	)
	if err != nil {
		t.Fatalf("unexpected pg error: %v", err)
	}
	if !strings.Contains(pgQuery, `("media_type" = $1 AND ("filename" ILIKE $2 ESCAPE '\' OR "cf_1" ILIKE $3 ESCAPE '\'))`) {
		t.Fatalf("unexpected pg query: %s", pgQuery)
	}
	if len(pgArgs) != 3 || pgArgs[0] != uint8(repo.MediaTypeVideo) || pgArgs[1] != "%vacation%" || pgArgs[2] != "%vacation%" {
		t.Fatalf("unexpected pg args: %#v", pgArgs)
	}

	// SQLite dialect maps ILIKE -> LIKE
	sqQuery, _, err := sqlutil.BuildSearchQuery(
		squirrel.StatementBuilder,
		dbID,
		req,
		customFields,
		sqlutil.SearchDialect{
			CustomFieldsPrefix: "cf_",
			FormatOperator: func(op string) string {
				if strings.ToUpper(op) == "ILIKE" {
					return "LIKE"
				}
				return strings.ToUpper(op)
			},
		},
	)
	if err != nil {
		t.Fatalf("unexpected sqlite error: %v", err)
	}
	if !strings.Contains(sqQuery, `("media_type" = ? AND ("filename" LIKE ? ESCAPE '\' OR "cf_1" LIKE ? ESCAPE '\'))`) {
		t.Fatalf("unexpected sqlite query: %s", sqQuery)
	}

	// Empty nested group rejected
	emptyNested := repo.SearchRequest{
		Filter: &repo.FilterGroup{
			Operator: "and",
			Groups:   []repo.FilterGroup{{Operator: "or"}},
		},
	}
	if _, _, err := sqlutil.BuildSearchQuery(squirrel.StatementBuilder, dbID, emptyNested, customFields, sqlutil.SearchDialect{}); !errors.Is(err, customerrors.ErrValidation) {
		t.Fatalf("expected ErrValidation for empty nested group, got %v", err)
	}

	// Exceeding MaxFilterDepth rejected
	deep := &repo.FilterGroup{
		Operator:   "and",
		Conditions: []repo.Condition{{Field: "filename", Operator: "=", Value: "x"}},
	}
	for range sqlutil.MaxFilterDepth {
		deep = &repo.FilterGroup{Operator: "and", Groups: []repo.FilterGroup{*deep}}
	}
	if _, _, err := sqlutil.BuildSearchQuery(squirrel.StatementBuilder, dbID, repo.SearchRequest{Filter: deep}, customFields, sqlutil.SearchDialect{}); !errors.Is(err, customerrors.ErrValidation) {
		t.Fatalf("expected ErrValidation for excessive depth, got %v", err)
	}

	// Exceeding MaxFilterConditions rejected
	many := make([]repo.Condition, sqlutil.MaxFilterConditions+1)
	for i := range many {
		many[i] = repo.Condition{Field: "filename", Operator: "ILIKE", Value: "%a%"}
	}
	if _, _, err := sqlutil.BuildSearchQuery(squirrel.StatementBuilder, dbID, repo.SearchRequest{
		Filter: &repo.FilterGroup{Operator: "or", Conditions: many},
	}, customFields, sqlutil.SearchDialect{}); !errors.Is(err, customerrors.ErrValidation) {
		t.Fatalf("expected ErrValidation for excessive conditions, got %v", err)
	}
}
