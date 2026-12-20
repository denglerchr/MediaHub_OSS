import { DatabaseConfig } from '../../core/models/database.model';
import { Entry, MediaFields } from '../../core/models/entry.model';
import { ALL_MEDIA_TYPES, EntryStatus, MediaType } from '../../core/models/enums';
import { classifyMimeType, getAllowedMediaTypes, normalizeMimeType } from './mime-types';

export const ALL_MEDIA_FIELDS: readonly (keyof MediaFields)[] = [
  'width',
  'height',
  'duration',
  'channels',
];

export const MEDIA_FIELD_TYPES: Readonly<Record<keyof MediaFields, 'INTEGER' | 'REAL'>> = {
  width: 'INTEGER',
  height: 'INTEGER',
  duration: 'REAL',
  channels: 'INTEGER',
};

const MEDIA_TYPE_MEDIA_FIELDS: Readonly<Record<MediaType, readonly (keyof MediaFields)[]>> = {
  [MediaType.Image]: ['width', 'height'],
  [MediaType.Audio]: ['duration', 'channels'],
  [MediaType.Video]: ['width', 'height', 'duration'],
  [MediaType.Generic]: [],
};

const MEDIA_TYPE_LABELS: Readonly<Record<MediaType, string>> = {
  [MediaType.Image]: 'Image',
  [MediaType.Audio]: 'Audio',
  [MediaType.Video]: 'Video',
  [MediaType.Generic]: 'Other files',
};

export interface MediaTypeOption {
  value: MediaType;
  label: string;
}

export const MEDIA_TYPE_OPTIONS: readonly MediaTypeOption[] = ALL_MEDIA_TYPES.map((value) => ({
  value,
  label: MEDIA_TYPE_LABELS[value],
}));

const GENERIC_MIME_BADGE_MAP: Readonly<Record<string, string>> = {
  'application/pdf': 'PDF',
  'application/zip': 'ZIP',
  'application/x-zip-compressed': 'ZIP',
  'application/x-tar': 'TAR',
  'application/gzip': 'GZIP',
  'application/x-7z-compressed': '7Z',
  'application/vnd.rar': 'RAR',
  'application/json': 'JSON',
  'application/xml': 'XML',
  'text/xml': 'XML',
  'text/csv': 'CSV',
  'text/plain': 'TXT',
  'text/markdown': 'MD',
  'image/svg+xml': 'SVG',
};

/**
 * Formats a canonical media type into a human-friendly label ('Other files' for generic).
 */
export function formatMediaTypeLabel(mediaType: MediaType | string | null | undefined): string {
  if (!mediaType) {
    return MEDIA_TYPE_LABELS[MediaType.Generic];
  }
  const key = String(mediaType).toLowerCase() as MediaType;
  return MEDIA_TYPE_LABELS[key] ?? MEDIA_TYPE_LABELS[MediaType.Generic];
}

/**
 * Resolves the canonical MediaType for an entry, falling back to strict MIME
 * classification if the entry pre-dates or omits `media_type`.
 */
export function resolveEntryMediaType(
  entry: Pick<Entry, 'media_type' | 'mime_type' | 'filename'> | null | undefined,
): MediaType {
  if (!entry) {
    return MediaType.Generic;
  }
  const raw = typeof entry.media_type === 'string' ? entry.media_type.trim().toLowerCase() : '';
  if (ALL_MEDIA_TYPES.includes(raw as MediaType)) {
    return raw as MediaType;
  }
  return classifyMimeType(entry.mime_type, entry.filename);
}

export function formatEntryMediaType(
  entry: Pick<Entry, 'media_type' | 'mime_type' | 'filename'> | null | undefined,
): string {
  return formatMediaTypeLabel(resolveEntryMediaType(entry));
}

export function formatAllowedMediaTypes(
  config: DatabaseConfig | null | undefined,
  emptyLabel = 'none (read-only)',
): string {
  if (!config) {
    return 'any';
  }
  const labels = getAllowedMediaTypes(config).map(formatMediaTypeLabel);
  return labels.length > 0 ? labels.join(', ') : emptyLabel;
}

export function getPositiveMediaField(
  entry: Pick<Entry, 'media_fields'> | null | undefined,
  field: keyof MediaFields,
): number | null {
  const value = entry?.media_fields?.[field];
  return typeof value === 'number' && value > 0 ? value : null;
}

export function isPlayableMediaType(mediaType: MediaType): boolean {
  return mediaType !== MediaType.Generic;
}

/**
 * Computes which media columns (width, height, duration, channels) should be shown
 * in the entry list table based on the database config and currently displayed entries.
 */
export function getVisibleMediaFields(
  config: DatabaseConfig | null | undefined,
  entries: readonly Pick<Entry, 'media_type' | 'mime_type' | 'filename' | 'media_fields'>[] = [],
): (keyof MediaFields)[] {
  const visible = new Set<keyof MediaFields>();

  if (config) {
    for (const mt of getAllowedMediaTypes(config)) {
      MEDIA_TYPE_MEDIA_FIELDS[mt].forEach((f) => visible.add(f));
    }
  }

  for (const entry of entries) {
    MEDIA_TYPE_MEDIA_FIELDS[resolveEntryMediaType(entry)].forEach((f) => visible.add(f));
    for (const field of ALL_MEDIA_FIELDS) {
      if (entry.media_fields?.[field]) {
        visible.add(field);
      }
    }
  }

  return ALL_MEDIA_FIELDS.filter((field) => visible.has(field));
}

/**
 * Formats a media duration in seconds into `M:SS` (< 60 min) or `H:MM:SS` (>= 60 min),
 * truncated to whole seconds. Returns '' when unset or non-positive.
 */
export function formatMediaDuration(seconds: number | null | undefined): string {
  if (typeof seconds !== 'number' || !Number.isFinite(seconds) || seconds <= 0) {
    return '';
  }
  const totalSeconds = Math.floor(seconds);
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const secs = totalSeconds % 60;

  if (hours > 0) {
    return `${hours}:${String(minutes).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
  }
  return `${minutes}:${String(secs).padStart(2, '0')}`;
}

/**
 * Derives a compact uppercase file-type label (e.g. 'ZIP', 'PDF') for generic
 * file overlay badges on the entry grid.
 */
export function getGenericFileBadgeLabel(
  entry: Pick<Entry, 'filename' | 'mime_type'> | null | undefined,
): string {
  if (!entry) {
    return 'FILE';
  }
  const filename = (entry.filename ?? '').trim();
  const dotIdx = filename.lastIndexOf('.');
  if (dotIdx > 0 && dotIdx < filename.length - 1) {
    const rawExt = filename.slice(dotIdx + 1).trim();
    if (/^[a-zA-Z0-9]{1,8}$/.test(rawExt)) {
      return rawExt.toUpperCase();
    }
  }

  const cleanMime = normalizeMimeType(entry.mime_type);
  if (cleanMime && GENERIC_MIME_BADGE_MAP[cleanMime]) {
    return GENERIC_MIME_BADGE_MAP[cleanMime];
  }
  if (cleanMime.includes('/')) {
    let subtype = cleanMime.split('/')[1] ?? '';
    if (subtype.includes('+')) {
      subtype = subtype.split('+')[0];
    }
    subtype = subtype.replace(/^x-/, '').trim();
    if (subtype && subtype !== 'octet-stream' && /^[a-zA-Z0-9]{1,8}$/.test(subtype)) {
      return subtype.toUpperCase();
    }
  }
  return 'FILE';
}

export function isEntryProcessing(entry: Pick<Entry, 'status'> | null | undefined): boolean {
  return entry?.status === EntryStatus.Processing;
}

export function isEntryQueued(entry: Pick<Entry, 'status'> | null | undefined): boolean {
  return entry?.status === EntryStatus.Queued;
}

export function isEntryReady(entry: Pick<Entry, 'status'> | null | undefined): boolean {
  return entry?.status === EntryStatus.Ready;
}

export function isEntryError(entry: Pick<Entry, 'status'> | null | undefined): boolean {
  return entry?.status === EntryStatus.Error;
}

export function isEntryDeleting(entry: Pick<Entry, 'status'> | null | undefined): boolean {
  return entry?.status === EntryStatus.Deleting;
}

export function isEntryBusy(entry: Pick<Entry, 'status'> | null | undefined): boolean {
  return isEntryProcessing(entry) || isEntryQueued(entry);
}

/**
 * Entries can be edited unless they are actively processing or deleting (queued entries are editable).
 */
export function canEditEntry(entry: Pick<Entry, 'status'> | null | undefined): boolean {
  if (!entry) {
    return false;
  }
  return !isEntryProcessing(entry) && !isEntryDeleting(entry);
}

/**
 * Entries can be deleted unless they are processing, queued, or already deleting.
 */
export function canDeleteEntry(entry: Pick<Entry, 'status'> | null | undefined): boolean {
  if (!entry) {
    return false;
  }
  return !isEntryProcessing(entry) && !isEntryQueued(entry) && !isEntryDeleting(entry);
}
