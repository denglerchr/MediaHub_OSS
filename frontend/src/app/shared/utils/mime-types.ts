// frontend/src/app/shared/utils/mime-types.ts
import { DatabaseConfig } from '../../core/models/database.model';
import { ALL_MEDIA_TYPES, MediaType } from '../../core/models/enums';

export interface MimeConfig {
  mime: string;
  streamable: boolean;
}

/**
 * A centralized map of supported MIME types for each MediaType,
 * including browser compatibility flags like streamability.
 */
export const ALLOWED_MIME_TYPES: Record<MediaType, MimeConfig[]> = {
  [MediaType.Image]: [
    { mime: 'image/jpeg', streamable: false },
    { mime: 'image/png', streamable: false },
    { mime: 'image/gif', streamable: false },
    { mime: 'image/webp', streamable: false },
    { mime: 'image/avif', streamable: false },
  ],
  [MediaType.Audio]: [
    { mime: 'audio/mpeg', streamable: true },
    { mime: 'audio/wav', streamable: true },
    { mime: 'audio/flac', streamable: true },
    { mime: 'audio/opus', streamable: true },
    { mime: 'audio/ogg', streamable: true },
    { mime: 'application/ogg', streamable: true },
    { mime: 'audio/x-flac', streamable: true },
    { mime: 'audio/m4a', streamable: true },
    { mime: 'audio/mp4', streamable: true },
  ],
  [MediaType.Video]: [
    { mime: 'video/mp4', streamable: true },
    { mime: 'video/webm', streamable: true },
    { mime: 'video/ogg', streamable: true },
    // Formats below are not natively supported for streaming by most HTML5 players
    { mime: 'video/x-matroska', streamable: false },
    { mime: 'video/quicktime', streamable: false },
    { mime: 'video/x-msvideo', streamable: false },
    { mime: 'video/x-flv', streamable: false },
  ],
  [MediaType.Generic]: [],
};

const MIME_ALIASES: Readonly<Record<string, string>> = {
  'image/jpg': 'image/jpeg',
  'audio/mp3': 'audio/mpeg',
  'audio/wave': 'audio/wav',
  'audio/x-wav': 'audio/wav',
  'audio/x-ogg': 'audio/ogg',
  'audio/x-flac': 'audio/flac',
  'audio/m4a': 'audio/mp4',
};

const EXT_TO_MIME: Readonly<Record<string, string>> = {
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  png: 'image/png',
  gif: 'image/gif',
  webp: 'image/webp',
  avif: 'image/avif',
  mp3: 'audio/mpeg',
  wav: 'audio/wav',
  wave: 'audio/wav',
  flac: 'audio/flac',
  opus: 'audio/opus',
  ogg: 'audio/ogg',
  oga: 'audio/ogg',
  m4a: 'audio/mp4',
  mp4: 'video/mp4',
  webm: 'video/webm',
  ogv: 'video/ogg',
  mkv: 'video/x-matroska',
  mov: 'video/quicktime',
  avi: 'video/x-msvideo',
  flv: 'video/x-flv',
};

const IMAGE_MIME_SET = new Set(ALLOWED_MIME_TYPES[MediaType.Image].map((c) => c.mime));
const AUDIO_MIME_SET = new Set(ALLOWED_MIME_TYPES[MediaType.Audio].map((c) => c.mime));
const VIDEO_MIME_SET = new Set(ALLOWED_MIME_TYPES[MediaType.Video].map((c) => c.mime));

export function normalizeMimeType(rawMime?: string | null): string {
  const clean = (rawMime ?? '').split(';')[0].trim().toLowerCase();
  if (!clean) {
    return '';
  }
  return MIME_ALIASES[clean] ?? clean;
}

/**
 * Classifies a MIME type (with optional filename fallback for browsers that leave
 * File.type empty or 'application/octet-stream') into one of the four canonical
 * MediaTypes using strict disjoint matching matching the backend.
 */
export function classifyMimeType(mimeType?: string | null, filename?: string | null): MediaType {
  let normalized = normalizeMimeType(mimeType);
  if ((!normalized || normalized === 'application/octet-stream') && filename) {
    const idx = filename.lastIndexOf('.');
    if (idx >= 0 && idx < filename.length - 1) {
      const ext = filename.slice(idx + 1).trim().toLowerCase();
      if (EXT_TO_MIME[ext]) {
        normalized = EXT_TO_MIME[ext];
      }
    }
  }

  if (IMAGE_MIME_SET.has(normalized)) {
    return MediaType.Image;
  }
  if (AUDIO_MIME_SET.has(normalized)) {
    return MediaType.Audio;
  }
  if (VIDEO_MIME_SET.has(normalized)) {
    return MediaType.Video;
  }
  return MediaType.Generic;
}

/**
 * Checks if a file's classified media type is allowed by a database's config.
 */
export function isFileAllowedForConfig(
  config: DatabaseConfig | null | undefined,
  file: Pick<File, 'type' | 'name'>,
): boolean {
  if (!config) {
    return true;
  }
  const mt = classifyMimeType(file.type, file.name);
  return isMediaTypeAllowedForConfig(config, mt);
}

export function isMediaTypeAllowedForConfig(
  config: DatabaseConfig | null | undefined,
  mt: MediaType,
): boolean {
  if (!config) {
    return true;
  }
  switch (mt) {
    case MediaType.Image:
      return Boolean(config.image?.allowed);
    case MediaType.Audio:
      return Boolean(config.audio?.allowed);
    case MediaType.Video:
      return Boolean(config.video?.allowed);
    case MediaType.Generic:
      return Boolean(config.generic?.allowed);
    default:
      return false;
  }
}

export function getAllowedMediaTypes(config: DatabaseConfig | null | undefined): MediaType[] {
  if (!config) {
    return [...ALL_MEDIA_TYPES];
  }
  return ALL_MEDIA_TYPES.filter((mt) => isMediaTypeAllowedForConfig(config, mt));
}

/**
 * Checks if the given MIME type can be natively streamed by the browser.
 */
export function isMimeTypeStreamable(mimeType: string): boolean {
  if (!mimeType) return false;
  const normalized = normalizeMimeType(mimeType);

  for (const mt of ALL_MEDIA_TYPES) {
    const found = ALLOWED_MIME_TYPES[mt].find((c) => c.mime === normalized || c.mime === mimeType);
    if (found) {
      return found.streamable;
    }
  }

  return false; // Default to false for unknown or generic files
}

/**
 * Generates an accept string for HTML file inputs based on database media-type config.
 * Returns null (all files allowed) when generic files are enabled or all types are allowed.
 */
export function getFileAcceptStringForConfig(
  config: DatabaseConfig | null | undefined,
): string | null {
  if (!config || config.generic?.allowed) {
    return null;
  }

  const parts: string[] = [];
  if (config.image?.allowed) {
    parts.push(...ALLOWED_MIME_TYPES[MediaType.Image].map((c) => c.mime));
  }
  if (config.audio?.allowed) {
    parts.push(...ALLOWED_MIME_TYPES[MediaType.Audio].map((c) => c.mime));
    parts.push('.m4a', '.mp3', '.flac', '.wav', '.ogg', '.opus');
  }
  if (config.video?.allowed) {
    parts.push(...ALLOWED_MIME_TYPES[MediaType.Video].map((c) => c.mime));
  }

  return parts.length > 0 ? parts.join(',') : null;
}
