package postgres

import (
	"database/sql"
	"fmt"
	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/sqlutil"
	"mediahub_oss/internal/shared"
	"mediahub_oss/internal/shared/customerrors"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/squirrel"
)

type entryScanner struct {
	cols           []string
	colVals        []any
	columnPointers []any
	cleanNames     []string
	isCustom       []bool
	isCoord        []bool
}

func newEntryScanner(rows *sql.Rows, customFields []repo.CustomFieldDef) (entryScanner, error) {
	cols, err := rows.Columns()
	if err != nil {
		return entryScanner{}, err
	}

	cfMap := make(map[string]repo.CustomFieldDef)
	for _, cf := range customFields {
		cfMap[fmt.Sprintf("%s%d", customFieldsPrefix, cf.ID)] = cf
	}

	size := len(cols)
	s := entryScanner{
		cols:           cols,
		colVals:        make([]any, size),
		columnPointers: make([]any, size),
		cleanNames:     make([]string, size),
		isCustom:       make([]bool, size),
		isCoord:        make([]bool, size),
	}

	for i, colName := range cols {
		s.columnPointers[i] = &s.colVals[i]

		if strings.HasPrefix(colName, customFieldsPrefix) {
			s.isCustom[i] = true
			if cf, ok := cfMap[colName]; ok {
				s.cleanNames[i] = cf.Name
				if cf.Type.IsCoordinate() {
					s.isCoord[i] = true
				}
			} else {
				s.cleanNames[i] = strings.TrimPrefix(colName, customFieldsPrefix)
			}
		} else {
			s.isCustom[i] = false
			s.cleanNames[i] = colName
		}
	}

	return s, nil
}

func (s entryScanner) scan(rows *sql.Rows) (repo.Entry, error) {
	if err := rows.Scan(s.columnPointers...); err != nil {
		return repo.Entry{}, err
	}

	entry := repo.Entry{
		CustomFields: make(map[string]any),
	}

	for i, colName := range s.cols {
		val := s.colVals[i]
		if val == nil {
			continue
		}

		switch colName {
		case "id":
			entry.ID = sqlutil.AsInt64(val)
		case "timestamp":
			if tsMs := sqlutil.AsInt64(val); tsMs != shared.MissingTimestamp {
				entry.Timestamp = time.UnixMilli(tsMs)
			}
		case "created_at":
			if tsMs := sqlutil.AsInt64(val); tsMs != shared.MissingTimestamp {
				entry.CreatedAt = time.UnixMilli(tsMs)
			}
		case "updated_at":
			if tsMs := sqlutil.AsInt64(val); tsMs != shared.MissingTimestamp {
				entry.UpdatedAt = time.UnixMilli(tsMs)
			}
		case "filesize":
			entry.Size = uint64(sqlutil.AsInt64(val))
		case "preview_filesize":
			entry.PreviewSize = uint64(sqlutil.AsInt64(val))
		case "filename":
			entry.FileName = sqlutil.AsString(val)
		case "status":
			entry.Status = repo.EntryStatus(sqlutil.AsInt64(val))
		case "media_type":
			mt, err := repo.ParseMediaTypeValue(sqlutil.AsInt64(val))
			if err != nil {
				return repo.Entry{}, fmt.Errorf("invalid media_type in database row: %w", err)
			}
			entry.MediaType = mt
		case "width":
			entry.MediaFields.Width = uint64(sqlutil.AsInt64(val))
		case "height":
			entry.MediaFields.Height = uint64(sqlutil.AsInt64(val))
		case "duration":
			entry.MediaFields.Duration = sqlutil.AsFloat64(val)
		case "channels":
			entry.MediaFields.Channels = uint8(sqlutil.AsInt64(val))
		case "mime_type":
			entry.MimeType = sqlutil.AsString(val)
		default:
			if s.isCustom[i] {
				if s.isCoord[i] {
					str := sqlutil.AsString(val)
					str = strings.Trim(str, "()")
					parts := strings.Split(str, ",")
					if len(parts) == 2 {
						lng, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
						lat, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
						if err1 == nil && err2 == nil {
							entry.CustomFields[s.cleanNames[i]] = repo.Coordinate{
								Latitude:  lat,
								Longitude: lng,
							}
						}
					}
				} else {
					if b, ok := val.([]byte); ok {
						val = string(b)
					}
					entry.CustomFields[s.cleanNames[i]] = val
				}
			}
		}
	}

	if entry.MediaType.IsValid() {
		entry.MediaFields = entry.MediaFields.RestrictTo(entry.MediaType)
	}

	return entry, nil
}

func (r *PostgresRepository) scanEntryRow(rows *sql.Rows, customFields []repo.CustomFieldDef) (repo.Entry, error) {
	scanner, err := newEntryScanner(rows, customFields)
	if err != nil {
		return repo.Entry{}, err
	}

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return repo.Entry{}, err
		}
		return repo.Entry{}, customerrors.ErrNotFound
	}

	return scanner.scan(rows)
}

func (r *PostgresRepository) scanEntryRows(rows *sql.Rows, customFields []repo.CustomFieldDef) ([]repo.Entry, error) {
	scanner, err := newEntryScanner(rows, customFields)
	if err != nil {
		return nil, err
	}

	var entries []repo.Entry
	for rows.Next() {
		entry, err := scanner.scan(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("row iteration error: %w", err)
	}

	return entries, nil
}

// mapCustomFieldsToPostgresColumns maps entry custom fields into the target SQL column-data map.
func mapCustomFieldsToPostgresColumns(
	customFields []repo.CustomFieldDef,
	entryCustomFields map[string]any,
	target map[string]any,
) error {
	cfMap := make(map[string]repo.CustomFieldDef, len(customFields))
	for _, cf := range customFields {
		cfMap[cf.Name] = cf
	}
	for key, value := range entryCustomFields {
		cf, ok := cfMap[key]
		if !ok {
			return fmt.Errorf("%w: unknown custom field: %q", customerrors.ErrValidation, key)
		}
		if cf.Type.IsCoordinate() {
			if value == nil {
				target[fmt.Sprintf("%s%d", customFieldsPrefix, cf.ID)] = nil
			} else {
				coord, err := repo.ParseCoordinate(value)
				if err != nil {
					return fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
				}
				target[fmt.Sprintf("%s%d", customFieldsPrefix, cf.ID)] = squirrel.Expr("point(?, ?)", coord.Longitude, coord.Latitude)
			}
		} else {
			target[fmt.Sprintf("%s%d", customFieldsPrefix, cf.ID)] = value
		}
	}
	return nil
}

