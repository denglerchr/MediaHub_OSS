import { CustomField, Entry } from '../../core/models';
import { formatBytes } from '../pipes/format-bytes.pipe';
import { formatCoordinate, isCoordinate } from './coordinates';
import { formatEntryMediaType, formatMediaDuration, getPositiveMediaField } from './entry-domain';

export interface OverlayFieldOption {
  key: string;
  label: string;
  group: 'standard' | 'media' | 'custom';
}

export interface OverlayFieldEntry {
  key: string;
  label: string;
  value: string;
}

export const STANDARD_OVERLAY_FIELDS: readonly OverlayFieldOption[] = [
  { key: 'std:filename', label: 'Filename', group: 'standard' },
  { key: 'std:timestamp', label: 'Timestamp', group: 'standard' },
  { key: 'std:filesize', label: 'File Size', group: 'standard' },
  { key: 'std:media_type', label: 'Media Type', group: 'standard' },
  { key: 'std:mime_type', label: 'MIME Type', group: 'standard' },
  { key: 'std:id', label: 'ID', group: 'standard' },
];

export const MEDIA_OVERLAY_FIELDS: readonly OverlayFieldOption[] = [
  { key: 'media:dimensions', label: 'Dimensions', group: 'media' },
  { key: 'media:duration', label: 'Duration', group: 'media' },
  { key: 'media:channels', label: 'Channels', group: 'media' },
];

export function buildCustomOverlayFieldOptions(
  customFields: readonly CustomField[] = [],
): OverlayFieldOption[] {
  return customFields.map((cf) => ({
    key: `custom:${cf.name}`,
    label: cf.name,
    group: 'custom',
  }));
}

export function buildAllOverlayFieldOptions(
  customFields: readonly CustomField[] = [],
): OverlayFieldOption[] {
  return [
    ...STANDARD_OVERLAY_FIELDS,
    ...MEDIA_OVERLAY_FIELDS,
    ...buildCustomOverlayFieldOptions(customFields),
  ];
}

export function getAllOverlayFieldKeys(customFields: readonly CustomField[] = []): string[] {
  return buildAllOverlayFieldOptions(customFields).map((opt) => opt.key);
}

function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

function formatOverlayTimestamp(ms: number | undefined): string {
  if (typeof ms !== 'number' || !Number.isFinite(ms)) {
    return '';
  }
  const d = new Date(ms);
  return `${d.getFullYear()}.${pad2(d.getMonth() + 1)}.${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

/**
 * Resolves the selected overlay field keys into non-empty display rows for an entry.
 * Null, undefined, zero-valued media properties, and empty custom fields are omitted.
 */
export function buildOverlayEntries(
  entry: Entry | null | undefined,
  fieldKeys: readonly string[],
  customFields: readonly CustomField[] = [],
): OverlayFieldEntry[] {
  if (!entry || fieldKeys.length === 0) {
    return [];
  }

  const customFieldMap = new Map(customFields.map((cf) => [cf.name, cf]));
  const rows: OverlayFieldEntry[] = [];

  for (const key of fieldKeys) {
    switch (key) {
      case 'std:id':
        rows.push({ key, label: 'ID', value: String(entry.id) });
        break;
      case 'std:filename':
        if (entry.filename && entry.filename.trim()) {
          rows.push({ key, label: 'Filename', value: entry.filename });
        }
        break;
      case 'std:timestamp': {
        const ts = formatOverlayTimestamp(entry.timestamp);
        if (ts) {
          rows.push({ key, label: 'Timestamp', value: ts });
        }
        break;
      }
      case 'std:filesize':
        if (typeof entry.filesize === 'number' && entry.filesize > 0) {
          rows.push({ key, label: 'File Size', value: formatBytes(entry.filesize) });
        }
        break;
      case 'std:media_type':
        rows.push({ key, label: 'Media Type', value: formatEntryMediaType(entry) });
        break;
      case 'std:mime_type':
        if (entry.mime_type && entry.mime_type.trim()) {
          rows.push({ key, label: 'MIME Type', value: entry.mime_type });
        }
        break;
      case 'media:dimensions': {
        const w = getPositiveMediaField(entry, 'width');
        const h = getPositiveMediaField(entry, 'height');
        if (w !== null && h !== null) {
          rows.push({ key, label: 'Dimensions', value: `${w} × ${h} px` });
        }
        break;
      }
      case 'media:duration': {
        const d = getPositiveMediaField(entry, 'duration');
        if (d !== null) {
          rows.push({ key, label: 'Duration', value: formatMediaDuration(d) || `${d.toFixed(1)}s` });
        }
        break;
      }
      case 'media:channels': {
        const c = getPositiveMediaField(entry, 'channels');
        if (c !== null) {
          rows.push({ key, label: 'Channels', value: String(c) });
        }
        break;
      }
      default: {
        if (!key.startsWith('custom:')) {
          break;
        }
        const name = key.slice('custom:'.length);
        const val = entry.custom_fields?.[name];
        if (val === undefined || val === null) {
          break;
        }
        const cf = customFieldMap.get(name);
        if (cf?.type === 'COORDINATE' || isCoordinate(val)) {
          const formatted = formatCoordinate(val);
          if (formatted) {
            rows.push({ key, label: name, value: formatted });
          }
        } else if (cf?.type === 'BOOLEAN' || typeof val === 'boolean') {
          rows.push({ key, label: name, value: val ? 'True' : 'False' });
        } else {
          const str = String(val).trim();
          if (str !== '') {
            rows.push({ key, label: name, value: str });
          }
        }
        break;
      }
    }
  }

  return rows;
}

/**
 * Returns true if the keyboard event originates from an editable input element
 * where viewer/navigation shortcuts must be suppressed.
 */
export function isEditableEventTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) {
    return false;
  }
  const tag = target.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') {
    return true;
  }
  return target.isContentEditable;
}

export function hasEntryPreview(
  entry: Pick<Entry, 'preview_filesize'> | null | undefined,
  previewUrl: string | null | undefined,
  failed: boolean,
): boolean {
  return !!previewUrl && (entry?.preview_filesize ?? 0) > 0 && !failed;
}

/**
 * Evaluates a single-finger horizontal swipe gesture and returns the navigation
 * direction ('prev' | 'next') or null if the gesture did not meet threshold.
 */
export function detectHorizontalSwipe(
  startX: number,
  startY: number,
  endX: number,
  endY: number,
  minDistancePx = 50,
): 'prev' | 'next' | null {
  const dx = endX - startX;
  const dy = endY - startY;
  if (Math.abs(dx) < minDistancePx || Math.abs(dx) < Math.abs(dy) * 1.5) {
    return null;
  }
  return dx < 0 ? 'next' : 'prev';
}
