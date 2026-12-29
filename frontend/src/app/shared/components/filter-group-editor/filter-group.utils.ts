import { CustomField, CustomFieldType, SearchCondition, SearchFilter } from '../../../core/models';
import { ALL_MEDIA_FIELDS, MEDIA_FIELD_TYPES } from '../../utils/entry-domain';

export type FilterFieldType = CustomFieldType | 'STATUS' | 'TIMESTAMP' | 'MEDIA_TYPE';

export interface FilterFieldOption {
  name: string;
  label: string;
  type: FilterFieldType;
  group: 'Custom Fields' | 'Media Fields' | 'Standard Fields';
}

export const MEDIA_FILTER_FIELDS: ReadonlyArray<FilterFieldOption> = ALL_MEDIA_FIELDS.map(
  (name) => ({
    name,
    label: name === 'duration' ? 'duration (s)' : name,
    type: MEDIA_FIELD_TYPES[name],
    group: 'Media Fields',
  }),
);

export const STANDARD_FILTER_FIELDS: ReadonlyArray<FilterFieldOption> = [
  { name: 'status', label: 'status', type: 'STATUS', group: 'Standard Fields' },
  { name: 'media_type', label: 'media_type', type: 'MEDIA_TYPE', group: 'Standard Fields' },
  { name: 'filename', label: 'filename', type: 'TEXT', group: 'Standard Fields' },
  { name: 'mime_type', label: 'mime_type', type: 'TEXT', group: 'Standard Fields' },
  { name: 'filesize', label: 'filesize (bytes)', type: 'INTEGER', group: 'Standard Fields' },
  {
    name: 'preview_filesize',
    label: 'preview_filesize (bytes)',
    type: 'INTEGER',
    group: 'Standard Fields',
  },
  { name: 'id', label: 'id', type: 'INTEGER', group: 'Standard Fields' },
  { name: 'timestamp', label: 'timestamp', type: 'TIMESTAMP', group: 'Standard Fields' },
  { name: 'created_at', label: 'created_at', type: 'TIMESTAMP', group: 'Standard Fields' },
  { name: 'updated_at', label: 'updated_at', type: 'TIMESTAMP', group: 'Standard Fields' },
];

export function buildFilterFieldCatalog(
  customFields: readonly CustomField[] = [],
): FilterFieldOption[] {
  const custom: FilterFieldOption[] = customFields.map((cf) => ({
    name: cf.name,
    label: `${cf.name} (${cf.type.toLowerCase()})`,
    type: cf.type,
    group: 'Custom Fields',
  }));

  return [...custom, ...MEDIA_FILTER_FIELDS, ...STANDARD_FILTER_FIELDS];
}

export function getOperatorsForFilterFieldType(type: FilterFieldType | string | null): string[] {
  switch (type) {
    case 'INTEGER':
    case 'REAL':
    case 'TIMESTAMP':
      return ['=', '!=', '>', '>=', '<', '<='];
    case 'BOOLEAN':
    case 'STATUS':
    case 'MEDIA_TYPE':
      return ['=', '!='];
    case 'TEXT':
      return ['=', '!=', 'LIKE', 'ILIKE'];
    case 'COORDINATE':
      return ['in_box'];
    default:
      return ['=', '!='];
  }
}

export function summarizeFilter(
  filter: SearchFilter | null | undefined,
  emptyLabel = 'All entries',
): string {
  const condCount = filter?.conditions?.length ?? 0;
  const groupCount = filter?.groups?.length ?? 0;
  if (!filter || (condCount === 0 && groupCount === 0)) {
    return emptyLabel;
  }
  const joiner = (filter.operator || 'and').toUpperCase();
  const groupSummary =
    groupCount === 1 ? '1 nested group' : `${groupCount} nested groups`;

  if (condCount === 0) {
    return groupSummary;
  }
  const parts = filter.conditions!.slice(0, 3).map((cond: SearchCondition) => {
    if (cond.operator.toLowerCase() === 'in_box') {
      return `${cond.field} in box`;
    }
    return `${cond.field} ${cond.operator} ${String(cond.value)}`;
  });
  const extras: string[] = [];
  if (condCount > 3) {
    extras.push(`+${condCount - 3} more`);
  }
  if (groupCount > 0) {
    extras.push(`+${groupSummary}`);
  }
  const suffix = extras.length > 0 ? ` (${extras.join(', ')})` : '';
  return `${parts.join(` ${joiner} `)}${suffix}`;
}
