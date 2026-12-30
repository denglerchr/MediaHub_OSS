import { ParamMap } from '@angular/router';
import {
  CoordinateBoundingBox,
  CustomFieldType,
  Database,
  Entry,
  SearchCondition,
  SearchFilter,
  SearchSort,
} from '../../../core/models';
import { sanitizeCoordinateBox } from '../../../shared/utils/coordinates';
import { parseDatetimeLocalToMs } from '../../../shared/utils/datetime';
import {
  ALL_MEDIA_FIELDS,
  MEDIA_FIELD_TYPES,
  formatMediaTypeLabel,
  getVisibleMediaFields,
} from '../../../shared/utils/entry-domain';
import { escapeLikePattern } from '../../../shared/utils/quick-search';
import { isReservedCustomFieldName } from '../../../shared/utils/validation';

export interface AvailableFilter {
  name: string;
  type: CustomFieldType | 'STATUS' | 'MEDIA_TYPE';
}

export interface FilterChipDescriptor {
  id: string;
  label: string;
  kind: 'media_type' | 'tstart' | 'tend' | 'custom';
  customIndex?: number;
}

export interface SerializedCustomFilterRow {
  field: string;
  operator: string;
  value: unknown;
}

export interface SerializedFilterState {
  mediaTypeFilter: string;
  tstart: string;
  tend: string;
  customFilters: SerializedCustomFilterRow[];
}

export interface CompiledFilterResult {
  filter: SearchFilter | undefined;
  conditions: SearchCondition[];
  chips: FilterChipDescriptor[];
  state: SerializedFilterState;
}

export type TimestampSortField = 'timestamp' | 'created_at' | 'updated_at';

export function isTimestampSortField(field: string): field is TimestampSortField {
  return field === 'timestamp' || field === 'created_at' || field === 'updated_at';
}

export interface ParsedEntryListUrlState {
  page: number;
  quickSearchText: string;
  sortField: TimestampSortField;
  sortDirection: 'asc' | 'desc';
  deepLinkEntryId: number | null;
  filterState: SerializedFilterState;
  hasAdvancedFilterParams: boolean;
}

export const DEFAULT_SORT_OPTIONS: ReadonlyArray<{ value: TimestampSortField; label: string }> = [
  { value: 'timestamp', label: 'Timestamp' },
  { value: 'created_at', label: 'Created' },
  { value: 'updated_at', label: 'Updated' },
];

export const EMPTY_FILTER_STATE: SerializedFilterState = {
  mediaTypeFilter: '',
  tstart: '',
  tend: '',
  customFilters: [],
};

export function cloneFilterState(state: SerializedFilterState): SerializedFilterState {
  return {
    mediaTypeFilter: state.mediaTypeFilter,
    tstart: state.tstart,
    tend: state.tend,
    customFilters: state.customFilters.map((row) => ({ ...row })),
  };
}

export function buildAvailableFilters(db: Database): AvailableFilter[] {
  const filters: AvailableFilter[] = [
    { name: 'timestamp', type: 'INTEGER' },
    { name: 'filesize', type: 'INTEGER' },
    { name: 'media_type', type: 'MEDIA_TYPE' },
    { name: 'mime_type', type: 'TEXT' },
    { name: 'filename', type: 'TEXT' },
    { name: 'status', type: 'STATUS' },
  ];

  for (const fieldName of ALL_MEDIA_FIELDS) {
    filters.push({
      name: fieldName,
      type: MEDIA_FIELD_TYPES[fieldName],
    });
  }

  filters.push(
    ...db.custom_fields.filter(
      (field) =>
        !filters.some((existing) => existing.name === field.name) &&
        !isReservedCustomFieldName(field.name),
    ),
  );
  filters.sort((a, b) => a.name.localeCompare(b.name));
  return filters;
}

export function buildSortOptions(_db?: Database): Array<{ value: TimestampSortField; label: string }> {
  return [...DEFAULT_SORT_OPTIONS];
}

export function buildTableColumns(
  db: Database,
  entries: readonly Entry[],
  canEditOrDelete: boolean,
): string[] {
  const standardColumns = [
    'id',
    'timestamp',
    'filename',
    'media_type',
    'mime_type',
    'filesize',
    'status',
    ...getVisibleMediaFields(db.config, entries),
  ];

  const customColumns = db.custom_fields
    .map((field) => field.name)
    .filter((name) => !standardColumns.includes(name) && !isReservedCustomFieldName(name));
  const actionColumn = canEditOrDelete ? ['actions'] : [];

  return ['Preview', ...standardColumns, ...customColumns, ...actionColumn];
}

function getAllowedOperatorsForType(type: AvailableFilter['type']): readonly string[] {
  switch (type) {
    case 'INTEGER':
    case 'REAL':
      return ['=', '!=', '>', '>=', '<', '<='];
    case 'BOOLEAN':
    case 'STATUS':
    case 'MEDIA_TYPE':
      return ['=', '!='];
    case 'TEXT':
      return ['=', '!=', 'ILIKE'];
    case 'COORDINATE':
      return ['in_box'];
    default:
      return ['=', '!='];
  }
}

/**
 * Compiles a raw SerializedFilterState into backend SearchConditions, a flat
 * SearchFilter, chip descriptors, and a normalized unescaped SerializedFilterState
 * (avoiding `%` double-escaping across URL round-trips).
 */
export function compileFilterState(
  state: SerializedFilterState,
  availableFilters: readonly AvailableFilter[],
): CompiledFilterResult {
  const conditions: SearchCondition[] = [];
  const chips: FilterChipDescriptor[] = [];
  const normalizedCustom: SerializedCustomFilterRow[] = [];

  if (state.mediaTypeFilter) {
    conditions.push({ field: 'media_type', operator: '=', value: state.mediaTypeFilter });
    chips.push({
      id: 'adv-media_type',
      label: `Type: ${formatMediaTypeLabel(state.mediaTypeFilter)}`,
      kind: 'media_type',
    });
  }
  if (state.tstart) {
    const tstartUnix = parseDatetimeLocalToMs(state.tstart);
    if (tstartUnix !== null) {
      conditions.push({ field: 'timestamp', operator: '>=', value: tstartUnix });
      chips.push({
        id: 'adv-tstart',
        label: `From: ${String(state.tstart).replace('T', ' ')}`,
        kind: 'tstart',
      });
    }
  }
  if (state.tend) {
    const tendUnix = parseDatetimeLocalToMs(state.tend, { endOfMinute: true });
    if (tendUnix !== null) {
      conditions.push({ field: 'timestamp', operator: '<=', value: tendUnix });
      chips.push({
        id: 'adv-tend',
        label: `Until: ${String(state.tend).replace('T', ' ')}`,
        kind: 'tend',
      });
    }
  }

  state.customFilters.forEach((row) => {
    if (!row?.field || typeof row.operator !== 'string' || row.value === null || row.value === undefined) {
      return;
    }
    const fieldDef = availableFilters.find((f) => f.name === row.field);
    if (!fieldDef) {
      return;
    }
    const op = row.operator === 'LIKE' ? 'ILIKE' : row.operator;
    if (!getAllowedOperatorsForType(fieldDef.type).includes(op)) {
      return;
    }
    let queryValue: unknown = row.value;
    let rawValueForState: unknown = row.value;
    let displayVal = '';

    if (fieldDef.type === 'COORDINATE' && op === 'in_box') {
      const box = sanitizeCoordinateBox(row.value);
      queryValue = box;
      rawValueForState = box;
      if (box) {
        displayVal = 'in box';
      }
    } else {
      const trimmed = String(row.value).trim();
      if (trimmed === '') {
        queryValue = null;
      } else if (fieldDef.type === 'INTEGER' || fieldDef.type === 'REAL') {
        const num = Number(trimmed);
        queryValue = isNaN(num) ? trimmed : num;
        rawValueForState = queryValue;
        displayVal = `${op} ${queryValue}`;
      } else if (fieldDef.type === 'BOOLEAN') {
        const lowerVal = trimmed.toLowerCase();
        if (lowerVal === 'true' || lowerVal === '1') {
          queryValue = true;
        } else if (lowerVal === 'false' || lowerVal === '0') {
          queryValue = false;
        } else {
          queryValue = trimmed;
        }
        rawValueForState = queryValue;
        displayVal = `${op} ${queryValue}`;
      } else if (fieldDef.type === 'TEXT' && op === 'ILIKE') {
        rawValueForState = trimmed;
        displayVal = `contains "${trimmed}"`;
        queryValue = `%${escapeLikePattern(trimmed)}%`;
      } else {
        rawValueForState = trimmed;
        queryValue = trimmed;
        displayVal = `${op} ${trimmed}`;
      }
    }

    if (queryValue !== null) {
      const normalizedIdx = normalizedCustom.length;
      conditions.push({ field: row.field, operator: op, value: queryValue });
      normalizedCustom.push({ field: row.field, operator: op, value: rawValueForState });
      chips.push({
        id: `adv-cf-${normalizedIdx}-${row.field}`,
        label: `${row.field} ${displayVal || `${op} ${rawValueForState}`}`,
        kind: 'custom',
        customIndex: normalizedIdx,
      });
    }
  });

  const filter: SearchFilter | undefined =
    conditions.length > 0 ? { operator: 'and', conditions } : undefined;

  return {
    filter,
    conditions,
    chips,
    state: {
      mediaTypeFilter: state.mediaTypeFilter || '',
      tstart: state.tstart || '',
      tend: state.tend || '',
      customFilters: normalizedCustom,
    },
  };
}

export function removeFilterChipFromState(
  state: SerializedFilterState,
  chip: FilterChipDescriptor,
): SerializedFilterState {
  const next = cloneFilterState(state);
  if (chip.kind === 'media_type') {
    next.mediaTypeFilter = '';
  } else if (chip.kind === 'tstart') {
    next.tstart = '';
  } else if (chip.kind === 'tend') {
    next.tend = '';
  } else if (chip.kind === 'custom' && typeof chip.customIndex === 'number') {
    next.customFilters.splice(chip.customIndex, 1);
  }
  return next;
}

export function setCoordinateBoxInState(
  state: SerializedFilterState,
  fieldName: string,
  box: CoordinateBoundingBox,
): SerializedFilterState {
  const next = cloneFilterState(state);
  const idx = next.customFilters.findIndex(
    (row) => row.field === fieldName && row.operator === 'in_box',
  );
  if (idx !== -1) {
    next.customFilters[idx] = { field: fieldName, operator: 'in_box', value: box };
  } else {
    next.customFilters.push({ field: fieldName, operator: 'in_box', value: box });
  }
  return next;
}

export function clearCoordinateBoxInState(
  state: SerializedFilterState,
  fieldName: string,
): SerializedFilterState {
  return {
    ...state,
    customFilters: state.customFilters.filter(
      (row) => !(row.field === fieldName && row.operator === 'in_box'),
    ),
  };
}

export function parseEntryListQueryParams(qpm: ParamMap): ParsedEntryListUrlState {
  const rawPage = Number(qpm.get('page'));
  const page = Number.isFinite(rawPage) && rawPage >= 1 ? Math.trunc(rawPage) : 1;
  const quickSearchText = qpm.get('q') ?? '';
  const urlSort = qpm.get('sort');
  let sortField: TimestampSortField = 'timestamp';
  let sortDirection: 'asc' | 'desc' = 'desc';
  if (urlSort && urlSort.includes(':')) {
    const [sField, sDir] = urlSort.split(':');
    sortField = isTimestampSortField(sField) ? sField : 'timestamp';
    sortDirection = sDir === 'asc' ? 'asc' : 'desc';
  }
  const rawEntry = Number(qpm.get('entry'));
  const deepLinkEntryId = Number.isInteger(rawEntry) && rawEntry > 0 ? rawEntry : null;

  const mediaTypeFilter = qpm.get('media_type') ?? '';
  const tstart = qpm.get('tstart') ?? '';
  const tend = qpm.get('tend') ?? '';
  let customFilters: SerializedCustomFilterRow[] = [];
  const rawFilters = qpm.get('filters');
  if (rawFilters) {
    try {
      const parsed = JSON.parse(rawFilters);
      if (Array.isArray(parsed)) {
        customFilters = parsed.filter(
          (row): row is SerializedCustomFilterRow =>
            !!row &&
            typeof row === 'object' &&
            typeof row.field === 'string' &&
            typeof row.operator === 'string',
        );
      }
    } catch {
      customFilters = [];
    }
  }

  return {
    page,
    quickSearchText,
    sortField,
    sortDirection,
    deepLinkEntryId,
    filterState: { mediaTypeFilter, tstart, tend, customFilters },
    hasAdvancedFilterParams: !!(mediaTypeFilter || tstart || tend || customFilters.length > 0),
  };
}

export function serializeEntryListQueryParams(params: {
  page: number;
  quickSearchText: string;
  sortField: TimestampSortField;
  sortDirection: SearchSort['direction'];
  filterState: SerializedFilterState;
}): Record<string, string | number | null> {
  return {
    page: params.page > 1 ? params.page : null,
    q: params.quickSearchText.trim() ? params.quickSearchText : null,
    sort:
      params.sortField !== 'timestamp' || params.sortDirection !== 'desc'
        ? `${params.sortField}:${params.sortDirection}`
        : null,
    media_type: params.filterState.mediaTypeFilter || null,
    tstart: params.filterState.tstart || null,
    tend: params.filterState.tend || null,
    filters:
      params.filterState.customFilters.length > 0
        ? JSON.stringify(params.filterState.customFilters)
        : null,
  };
}
