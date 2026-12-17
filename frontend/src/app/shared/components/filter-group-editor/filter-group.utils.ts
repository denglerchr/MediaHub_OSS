import { ContentType, CustomField, SearchCondition, SearchFilter } from '../../../core/models';
import { getMediaFieldsForContentType } from '../../utils/entry-domain';

export type FilterFieldType =
  'TEXT' | 'INTEGER' | 'REAL' | 'BOOLEAN' | 'COORDINATE' | 'STATUS' | 'TIMESTAMP';

export interface FilterFieldOption {
  name: string;
  label: string;
  type: FilterFieldType;
  group: 'Custom Fields' | 'Media Fields' | 'Standard Fields';
}

export const RESERVED_WEBHOOK_HEADERS: ReadonlySet<string> = new Set([
  'webhook-id',
  'webhook-timestamp',
  'webhook-signature',
  'content-type',
  'content-length',
  'host',
]);

const STANDARD_FILTER_FIELDS: ReadonlyArray<FilterFieldOption> = [
  { name: 'status', label: 'status', type: 'STATUS', group: 'Standard Fields' },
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
  contentType: ContentType | string | undefined,
  customFields: readonly CustomField[] = [],
): FilterFieldOption[] {
  const custom: FilterFieldOption[] = customFields.map((cf) => ({
    name: cf.name,
    label: `${cf.name} (${cf.type.toLowerCase()})`,
    type: cf.type,
    group: 'Custom Fields',
  }));

  const media: FilterFieldOption[] = getMediaFieldsForContentType(contentType).map((name) => ({
    name,
    label: name === 'duration' ? 'duration (s)' : name,
    type: name === 'duration' ? 'REAL' : 'INTEGER',
    group: 'Media Fields',
  }));

  return [...custom, ...media, ...STANDARD_FILTER_FIELDS];
}

export function getOperatorsForFilterFieldType(type: FilterFieldType | string | null): string[] {
  switch (type) {
    case 'INTEGER':
    case 'REAL':
    case 'TIMESTAMP':
      return ['=', '!=', '>', '>=', '<', '<='];
    case 'BOOLEAN':
    case 'STATUS':
      return ['=', '!='];
    case 'TEXT':
      return ['=', '!=', 'LIKE', 'ILIKE'];
    case 'COORDINATE':
      return ['in_box'];
    default:
      return ['=', '!='];
  }
}

export function summarizeFilter(filter: SearchFilter | null | undefined): string {
  if (!filter || !filter.conditions || filter.conditions.length === 0) {
    return 'All ready entries';
  }
  const joiner = (filter.operator || 'and').toUpperCase();
  const parts = filter.conditions.slice(0, 3).map((cond: SearchCondition) => {
    if (cond.operator.toLowerCase() === 'in_box') {
      return `${cond.field} in box`;
    }
    return `${cond.field} ${cond.operator} ${String(cond.value)}`;
  });
  const suffix = filter.conditions.length > 3 ? ` (+${filter.conditions.length - 3} more)` : '';
  return `${parts.join(` ${joiner} `)}${suffix}`;
}

export function isValidHttpUrl(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) {
    return false;
  }
  try {
    const parsed = new URL(trimmed);
    return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && parsed.hostname !== '';
  } catch {
    return false;
  }
}

const ULID_PATTERN = /^[0-9A-HJKMNP-TV-Z]{26}$/i;

export function isValidUlid(raw: string): boolean {
  return ULID_PATTERN.test(raw.trim());
}

const HTTP_TOKEN_PATTERN = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;

export function validateWebhookHeaderEntry(key: string, value: string): string | null {
  const trimmedKey = key.trim();
  if (!trimmedKey) {
    return 'Header name is required.';
  }
  if (RESERVED_WEBHOOK_HEADERS.has(trimmedKey.toLowerCase())) {
    return `Header '${trimmedKey}' is reserved and cannot be overridden.`;
  }
  if (!HTTP_TOKEN_PATTERN.test(trimmedKey)) {
    return `Invalid HTTP header name '${trimmedKey}'.`;
  }
  if (/[\r\n]/.test(value)) {
    return `Header '${trimmedKey}' must not contain CR or LF characters.`;
  }
  return null;
}
