package sqlite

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
)

type colKind int

const (
	colKindStandardMedia colKind = iota
	colKindCustomScalar
	colKindCustomBool
	colKindCustomCoordLat
	colKindCustomCoordLng
)

type coordAccum struct {
	name   string
	lat    float64
	lng    float64
	hasLat bool
	hasLng bool
}

// entryScanner holds pre-allocated slices and pre-computed field names
type entryScanner struct {
	cols           []string
	colVals        []any
	columnPointers []any
	cleanNames     []string // Pre-trimmed names for Custom/Media fields
	colKinds       []colKind
	coordIdx       []int
	coords         []coordAccum
}

// newEntryScanner initializes the scanner once per query result.
func newEntryScanner(rows *sql.Rows, customFields []repo.CustomFieldDef) (entryScanner, error) {
	cols, err := rows.Columns()
	if err != nil {
		return entryScanner{}, err
	}

	var scalarMap, boolMap, coordLatMap, coordLngMap map[string]string
	if len(customFields) > 0 {
		scalarMap = make(map[string]string)
		boolMap = make(map[string]string)
		coordLatMap = make(map[string]string)
		coordLngMap = make(map[string]string)

		for _, cf := range customFields {
			switch cf.Type {
			case repo.CustomFieldTypeCoordinate:
				coordLatMap[fmt.Sprintf("%s%d_lat", customFieldsPrefix, cf.ID)] = cf.Name
				coordLngMap[fmt.Sprintf("%s%d_lng", customFieldsPrefix, cf.ID)] = cf.Name
			case repo.CustomFieldTypeBoolean:
				boolMap[fmt.Sprintf("%s%d", customFieldsPrefix, cf.ID)] = cf.Name
			default:
				scalarMap[fmt.Sprintf("%s%d", customFieldsPrefix, cf.ID)] = cf.Name
			}
		}
	}

	size := len(cols)
	s := entryScanner{
		cols:           cols,
		colVals:        make([]any, size),
		columnPointers: make([]any, size),
		cleanNames:     make([]string, size),
		colKinds:       make([]colKind, size),
		coordIdx:       make([]int, size),
	}

	var coordNameIdx map[string]int
	getCoordIdx := func(name string) int {
		if coordNameIdx == nil {
			coordNameIdx = make(map[string]int)
		}
		if idx, ok := coordNameIdx[name]; ok {
			return idx
		}
		idx := len(s.coords)
		s.coords = append(s.coords, coordAccum{name: name})
		coordNameIdx[name] = idx
		return idx
	}

	for i, colName := range cols {
		s.columnPointers[i] = &s.colVals[i]

		if name, ok := coordLatMap[colName]; ok {
			s.colKinds[i] = colKindCustomCoordLat
			s.cleanNames[i] = name
			s.coordIdx[i] = getCoordIdx(name)
		} else if name, ok := coordLngMap[colName]; ok {
			s.colKinds[i] = colKindCustomCoordLng
			s.cleanNames[i] = name
			s.coordIdx[i] = getCoordIdx(name)
		} else if name, ok := boolMap[colName]; ok {
			s.colKinds[i] = colKindCustomBool
			s.cleanNames[i] = name
		} else if name, ok := scalarMap[colName]; ok {
			s.colKinds[i] = colKindCustomScalar
			s.cleanNames[i] = name
		} else if strings.HasPrefix(colName, customFieldsPrefix) {
			s.colKinds[i] = colKindCustomScalar
			s.cleanNames[i] = strings.TrimPrefix(colName, customFieldsPrefix)
		} else {
			s.colKinds[i] = colKindStandardMedia
			s.cleanNames[i] = colName
		}
	}

	return s, nil
}

// scan maps the current row into a repo.Entry, reusing the allocated memory.
func (s entryScanner) scan(rows *sql.Rows) (repo.Entry, error) {
	if err := rows.Scan(s.columnPointers...); err != nil {
		return repo.Entry{}, err
	}

	entry := repo.Entry{
		CustomFields: make(map[string]any),
	}

	for i := range s.coords {
		s.coords[i].hasLat = false
		s.coords[i].hasLng = false
	}

	for i, colName := range s.cols {
		val := s.colVals[i]
		if val == nil {
			continue
		}

		switch s.colKinds[i] {
		case colKindCustomCoordLat:
			idx := s.coordIdx[i]
			s.coords[idx].lat = sqlutil.AsFloat64(val)
			s.coords[idx].hasLat = true
		case colKindCustomCoordLng:
			idx := s.coordIdx[i]
			s.coords[idx].lng = sqlutil.AsFloat64(val)
			s.coords[idx].hasLng = true
		case colKindCustomBool:
			entry.CustomFields[s.cleanNames[i]] = asBool(val)
		case colKindCustomScalar:
			if b, ok := val.([]byte); ok {
				val = string(b)
			}
			entry.CustomFields[s.cleanNames[i]] = val
		default:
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
			case "mime_type":
				entry.MimeType = sqlutil.AsString(val)
			case "media_type":
				mt, err := repo.ParseMediaTypeValue(sqlutil.AsInt64(val))
				if err != nil {
					return repo.Entry{}, err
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
			}
		}
	}

	if entry.MediaType.IsValid() {
		entry.MediaFields = entry.MediaFields.RestrictTo(entry.MediaType)
	}

	for _, c := range s.coords {
		if c.hasLat && c.hasLng {
			entry.CustomFields[c.name] = repo.Coordinate{
				Latitude:  c.lat,
				Longitude: c.lng,
			}
		}
	}

	return entry, nil
}

func asBool(val any) bool {
	switch v := val.(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case int:
		return v != 0
	case int32:
		return v != 0
	case int16:
		return v != 0
	case int8:
		return v != 0
	case uint64:
		return v != 0
	case uint:
		return v != 0
	case float64:
		return v != 0
	case float32:
		return v != 0
	case []byte:
		return parseBoolString(string(v))
	case string:
		return parseBoolString(v)
	default:
		return false
	}
}

func parseBoolString(s string) bool {
	trimmed := strings.TrimSpace(s)
	if b, err := strconv.ParseBool(trimmed); err == nil {
		return b
	}
	if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return n != 0
	}
	return false
}

// Scan a single row
func (r *SQLiteRepository) scanEntryRow(rows *sql.Rows, customFields []repo.CustomFieldDef) (repo.Entry, error) {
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

// Scan multiple rows
func (r *SQLiteRepository) scanEntryRows(rows *sql.Rows, customFields []repo.CustomFieldDef) ([]repo.Entry, error) {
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

// mapCustomFieldsToSQLiteColumns maps entry custom fields into the target SQL column-data map.
func mapCustomFieldsToSQLiteColumns(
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
				target[fmt.Sprintf("%s%d_lat", customFieldsPrefix, cf.ID)] = nil
				target[fmt.Sprintf("%s%d_lng", customFieldsPrefix, cf.ID)] = nil
			} else {
				coord, err := repo.ParseCoordinate(value)
				if err != nil {
					return fmt.Errorf("%w: %v", customerrors.ErrValidation, err)
				}
				target[fmt.Sprintf("%s%d_lat", customFieldsPrefix, cf.ID)] = coord.Latitude
				target[fmt.Sprintf("%s%d_lng", customFieldsPrefix, cf.ID)] = coord.Longitude
			}
		} else {
			target[fmt.Sprintf("%s%d", customFieldsPrefix, cf.ID)] = value
		}
	}
	return nil
}
