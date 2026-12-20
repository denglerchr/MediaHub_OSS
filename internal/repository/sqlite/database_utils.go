package sqlite

import (
	"fmt"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/customerrors"
	"strings"
)

// BuildDynamicTableSchema generates the unified CREATE TABLE statement using the database ID.
func (r *SQLiteRepository) BuildDynamicTableSchema(dbID repo.ULID, customFields []repo.CustomFieldDef) (string, error) {
	if dbID.IsZero() {
		return "", fmt.Errorf("%w: invalid database id", customerrors.ErrValidation)
	}

	tableName := fmt.Sprintf(`"entries_%s"`, dbID.String())

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (\n", tableName))
	sb.WriteString("\tid INTEGER PRIMARY KEY AUTOINCREMENT,\n")
	sb.WriteString("\ttimestamp BIGINT NOT NULL,\n")
	sb.WriteString("\tcreated_at BIGINT NOT NULL,\n")
	sb.WriteString("\tupdated_at BIGINT NOT NULL,\n")
	sb.WriteString("\tfilesize INTEGER NOT NULL,\n")
	sb.WriteString("\tpreview_filesize INTEGER NOT NULL,\n")
	sb.WriteString("\tfilename TEXT NOT NULL DEFAULT '',\n")

	var statusStrs []string
	for _, s := range r.AllowedStatuses {
		statusStrs = append(statusStrs, fmt.Sprintf("%d", s))
	}
	statusList := strings.Join(statusStrs, ", ")
	sb.WriteString(fmt.Sprintf("\n\tstatus INTEGER NOT NULL DEFAULT %d CHECK(status IN (%s)),", repo.EntryStatusReady, statusList))
	sb.WriteString("\n\tmime_type TEXT NOT NULL,")
	sb.WriteString(fmt.Sprintf("\n\tmedia_type INTEGER NOT NULL CHECK(media_type IN (%d, %d, %d, %d)),", repo.MediaTypeImage, repo.MediaTypeAudio, repo.MediaTypeVideo, repo.MediaTypeGeneric))
	sb.WriteString("\n\twidth INTEGER,")
	sb.WriteString("\n\theight INTEGER,")
	sb.WriteString("\n\tduration REAL,")
	sb.WriteString("\n\tchannels INTEGER")

	for _, cf := range customFields {
		switch cf.Type {
		case repo.CustomFieldTypeText, repo.CustomFieldTypeInteger, repo.CustomFieldTypeReal, repo.CustomFieldTypeBoolean:
			sb.WriteString(fmt.Sprintf(",\n\t\"%s%d\" %s", customFieldsPrefix, cf.ID, cf.Type.String()))
		case repo.CustomFieldTypeCoordinate:
			sb.WriteString(fmt.Sprintf(",\n\t\"%s%d_lat\" REAL,\n\t\"%s%d_lng\" REAL", customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID))
		default:
			return "", fmt.Errorf("unsupported custom field type: %s", cf.Type)
		}
	}

	sb.WriteString("\n);")
	return sb.String(), nil
}

// BuildCustomFieldIndexSQL generates the CREATE INDEX statement for a custom field.
func BuildCustomFieldIndexSQL(dbID repo.ULID, cf repo.CustomFieldDef) string {
	idStr := dbID.String()
	tableName := fmt.Sprintf(`"entries_%s"`, idStr)
	if cf.Type.IsCoordinate() {
		return fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_%s%d" ON %s("%s%d_lat", "%s%d_lng")`, idStr, customFieldsPrefix, cf.ID, tableName, customFieldsPrefix, cf.ID, customFieldsPrefix, cf.ID)
	}
	return fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_%s%d" ON %s("%s%d")`, idStr, customFieldsPrefix, cf.ID, tableName, customFieldsPrefix, cf.ID)
}

// BuildCustomFieldDropIndexSQL generates the DROP INDEX statement for a custom field.
func BuildCustomFieldDropIndexSQL(dbID repo.ULID, fieldID int) string {
	return fmt.Sprintf(`DROP INDEX IF EXISTS "idx_entries_%s_%s%d"`, dbID.String(), customFieldsPrefix, fieldID)
}

// BuildIndexesSQL creates the indexing statements using the database ID.
func BuildIndexesSQL(dbID repo.ULID, customFields []repo.CustomFieldDef) []string {
	idStr := dbID.String()
	tableName := fmt.Sprintf(`"entries_%s"`, idStr)
	var sqls []string

	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_time" ON %s(timestamp);`, idStr, tableName))
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_status" ON %s(status);`, idStr, tableName))
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_created" ON %s(created_at);`, idStr, tableName))
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_updated" ON %s(updated_at);`, idStr, tableName))
	sqls = append(sqls, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS "idx_entries_%s_media_type_time" ON %s(media_type, timestamp);`, idStr, tableName))

	for _, cf := range customFields {
		if cf.IsIndexed {
			sqls = append(sqls, BuildCustomFieldIndexSQL(dbID, cf))
		}
	}

	return sqls
}
