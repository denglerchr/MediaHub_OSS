package postgres

import (
	"fmt"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
	"regexp"
	"strings"
)

var safeNameRegex = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")

// BuildDynamicTableSchema generates PostgreSQL DDL for a unified multi-media entries table.
// Columns are ordered by PostgreSQL tuple alignment (8B -> 4B -> 2B -> TEXT) to avoid alignment padding.
func (r *PostgresRepository) BuildDynamicTableSchema(dbID repo.ULID, customFields []repo.CustomFieldDef) (string, error) {
	if dbID.IsZero() {
		return "", fmt.Errorf("%w: invalid database id", customerrors.ErrValidation)
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (\n", tableName))
	sb.WriteString("\tid SERIAL PRIMARY KEY,\n")
	sb.WriteString("\ttimestamp BIGINT NOT NULL,\n")
	sb.WriteString("\tcreated_at BIGINT NOT NULL,\n")
	sb.WriteString("\tupdated_at BIGINT NOT NULL,\n")
	sb.WriteString("\tfilesize BIGINT NOT NULL,\n")
	sb.WriteString("\tpreview_filesize BIGINT NOT NULL,\n")
	sb.WriteString("\tduration DOUBLE PRECISION,\n")
	sb.WriteString("\twidth INTEGER,\n")
	sb.WriteString("\theight INTEGER,\n")

	var statusStrs []string
	for _, s := range r.AllowedStatuses {
		statusStrs = append(statusStrs, fmt.Sprintf("%d", s))
	}
	statusList := strings.Join(statusStrs, ", ")
	// SMALLINT constraint: 2 bytes per row for status tracking (0: processing, 1: ready, 2: error, 3: deleting, 4: queued)
	sb.WriteString(fmt.Sprintf("\tstatus SMALLINT NOT NULL DEFAULT %d CHECK(status IN (%s)),\n", repo.EntryStatusReady, statusList))

	sb.WriteString(fmt.Sprintf("\tmedia_type SMALLINT NOT NULL CHECK(media_type IN (%d, %d, %d, %d)),\n", repo.MediaTypeImage, repo.MediaTypeAudio, repo.MediaTypeVideo, repo.MediaTypeGeneric))
	sb.WriteString("\tchannels SMALLINT,\n")
	sb.WriteString("\tfilename TEXT NOT NULL DEFAULT '',\n")
	sb.WriteString("\tmime_type TEXT NOT NULL")

	for _, cf := range customFields {
		datatype := mapToPostgresType(cf.Type.String())
		switch datatype {
		case "TEXT", "INTEGER", "BIGINT", "DOUBLE PRECISION", "BOOLEAN", "POINT":
			sb.WriteString(fmt.Sprintf(",\n\t\"%s%d\" %s", customFieldsPrefix, cf.ID, datatype))
		default:
			return "", fmt.Errorf("unsupported custom field type: %s", cf.Type)
		}
	}

	sb.WriteString("\n);")
	return sb.String(), nil
}

// BuildCustomFieldIndexSQL generates the CREATE INDEX statement for a custom field in PostgreSQL.
func BuildCustomFieldIndexSQL(dbID repo.ULID, cf repo.CustomFieldDef) string {
	idStr := dbID.String()
	tableName := fmt.Sprintf(`"entries_%s"`, idStr)
	if cf.Type.IsCoordinate() {
		return fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_%s%d" ON %s USING gist("%s%d");`, idStr, customFieldsPrefix, cf.ID, tableName, customFieldsPrefix, cf.ID)
	}
	return fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_%s%d" ON %s("%s%d");`, idStr, customFieldsPrefix, cf.ID, tableName, customFieldsPrefix, cf.ID)
}

// BuildCustomFieldDropIndexSQL generates the DROP INDEX statement for a custom field in PostgreSQL.
func BuildCustomFieldDropIndexSQL(dbID repo.ULID, fieldID int) string {
	return fmt.Sprintf(`DROP INDEX IF EXISTS "idx_entries_%s_%s%d"`, dbID.String(), customFieldsPrefix, fieldID)
}

// BuildIndexesSQL returns standard and partial PostgreSQL indexes for dynamic entry tables.
// Optimization: Includes a partial index on status = 4 (Queued) to make background worker queue polling instant,
// regardless of how many millions of ready entries exist in the table.
func BuildIndexesSQL(dbID repo.ULID, customFields []repo.CustomFieldDef) []string {
	idStr := dbID.String()
	tableName := fmt.Sprintf(`"entries_%s"`, idStr)
	var sqls []string

	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_time" ON %s(timestamp);`, idStr, tableName))
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_media_type_time" ON %s(media_type, timestamp);`, idStr, tableName))
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_status" ON %s(status);`, idStr, tableName))
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_created" ON %s(created_at);`, idStr, tableName))
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_updated" ON %s(updated_at);`, idStr, tableName))

	// Partial index for fast background queue scanning: filters specifically for queued status (4)
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_queued" ON %s(id) WHERE status = 4;`, idStr, tableName))

	for _, cf := range customFields {
		if cf.IsIndexed {
			sqls = append(sqls, BuildCustomFieldIndexSQL(dbID, cf))
		}
	}

	return sqls
}
