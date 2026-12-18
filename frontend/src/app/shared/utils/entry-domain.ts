import { DatabaseConfig } from '../../core/models/database.model';
import { Entry } from '../../core/models/entry.model';
import { EntryStatus, MediaType } from '../../core/models/enums';
import { classifyMimeType, isMediaTypeAllowedForConfig } from './mime-types';

export const ALL_MEDIA_FIELDS: readonly string[] = ['width', 'height', 'duration', 'channels'];

export const MEDIA_TYPE_MEDIA_FIELDS: Readonly<Record<MediaType, readonly string[]>> = {
  [MediaType.Image]: ['width', 'height'],
  [MediaType.Audio]: ['duration', 'channels'],
  [MediaType.Video]: ['width', 'height', 'duration'],
  [MediaType.Generic]: [],
};

export const MEDIA_TYPE_LABELS: Readonly<Record<MediaType, string>> = {
  [MediaType.Image]: 'Image',
  [MediaType.Audio]: 'Audio',
  [MediaType.Video]: 'Video',
  [MediaType.Generic]: 'Other files',
};

export const MEDIA_TYPE_PLURAL_LABELS: Readonly<Record<MediaType, string>> = {
  [MediaType.Image]: 'Images',
  [MediaType.Audio]: 'Audio',
  [MediaType.Video]: 'Videos',
  [MediaType.Generic]: 'Other files',
};

const AUTO_PREVIEW_MEDIA_TYPES: ReadonlySet<string> = new Set([
  MediaType.Image,
  MediaType.Audio,
  MediaType.Video,
]);

export interface AutoConversionOption {
  value: string;
  label: string;
}

const AUTO_CONVERSION_OPTIONS: Readonly<Record<string, readonly AutoConversionOption[]>> = {
  [MediaType.Image]: [
    { value: '', label: 'None' },
    { value: 'image/jpeg', label: 'JPEG' },
    { value: 'image/webp', label: 'WebP' },
    { value: 'image/avif', label: 'AVIF' },
  ],
  [MediaType.Audio]: [
    { value: '', label: 'None' },
    { value: 'audio/flac', label: 'FLAC' },
    { value: 'audio/opus', label: 'Opus' },
  ],
  [MediaType.Video]: [
    { value: '', label: 'None' },
    { value: 'video/mp4', label: 'MP4 (H.264 codec)' },
    { value: 'video/webm', label: 'WebM (AV1 codec)' },
  ],
};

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
  if (
    raw === MediaType.Image ||
    raw === MediaType.Audio ||
    raw === MediaType.Video ||
    raw === MediaType.Generic
  ) {
    return raw;
  }
  return classifyMimeType(entry.mime_type, entry.filename);
}

/**
 * Returns the standard media metadata field names associated with a media type.
 */
export function getMediaFieldsForMediaType(
  mediaType: MediaType | string | undefined,
): readonly string[] {
  if (
    !mediaType ||
    !Object.prototype.hasOwnProperty.call(MEDIA_TYPE_MEDIA_FIELDS, mediaType)
  ) {
    return [];
  }
  return MEDIA_TYPE_MEDIA_FIELDS[mediaType as MediaType];
}

/**
 * Computes which media columns (width, height, duration, channels) should be shown
 * in the entry list table based on the database config and currently displayed entries.
 */
export function getVisibleMediaFields(
  config: DatabaseConfig | null | undefined,
  entries: readonly Pick<Entry, 'media_type' | 'mime_type' | 'filename' | 'media_fields'>[] = [],
): string[] {
  const visible = new Set<string>();

  if (config) {
    if (isMediaTypeAllowedForConfig(config, MediaType.Image)) {
      MEDIA_TYPE_MEDIA_FIELDS[MediaType.Image].forEach((f) => visible.add(f));
    }
    if (isMediaTypeAllowedForConfig(config, MediaType.Audio)) {
      MEDIA_TYPE_MEDIA_FIELDS[MediaType.Audio].forEach((f) => visible.add(f));
    }
    if (isMediaTypeAllowedForConfig(config, MediaType.Video)) {
      MEDIA_TYPE_MEDIA_FIELDS[MediaType.Video].forEach((f) => visible.add(f));
    }
  }

  for (const entry of entries) {
    const mt = resolveEntryMediaType(entry);
    MEDIA_TYPE_MEDIA_FIELDS[mt].forEach((f) => visible.add(f));
    if (entry.media_fields?.width) visible.add('width');
    if (entry.media_fields?.height) visible.add('height');
    if (entry.media_fields?.duration) visible.add('duration');
    if (entry.media_fields?.channels) visible.add('channels');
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

  const cleanMime = (entry.mime_type ?? '').split(';')[0].trim().toLowerCase();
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

/**
 * True when the media type supports automatic preview generation / configuration.
 */
export function supportsAutoPreview(mediaType: MediaType | string | undefined): boolean {
  return typeof mediaType === 'string' && AUTO_PREVIEW_MEDIA_TYPES.has(mediaType);
}

/**
 * Returns the available auto-conversion target options for a media type.
 */
export function getAutoConversionOptions(
  mediaType: MediaType | string | null | undefined,
): readonly AutoConversionOption[] {
  if (
    typeof mediaType !== 'string' ||
    !Object.prototype.hasOwnProperty.call(AUTO_CONVERSION_OPTIONS, mediaType)
  ) {
    return [];
  }
  return AUTO_CONVERSION_OPTIONS[mediaType];
}

/**
 * Returns the explanatory hint shown below the auto-conversion selector for a media type.
 */
export function getMediaConfigHint(mediaType: MediaType | string | null | undefined): string {
  if (mediaType === MediaType.Video) {
    return 'Converts uploads to the selected format. Transcoding video files can take significant time.';
  }
  return 'Converts uploads to the selected format.';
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
