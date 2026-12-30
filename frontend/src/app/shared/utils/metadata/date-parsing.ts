import { Coordinate } from '../../../core/models';

export interface ExtractedMetadata {
  timestamp?: Date;
  coordinates?: Coordinate;
}

const MIN_VALID_YEAR = 1900;
const MAX_VALID_YEAR = 2100;
const MIN_FILENAME_YEAR = 1990;
const NULL_ISLAND_EPSILON = 1e-7;

const MONTH_NAME_MAP: Readonly<Record<string, number>> = {
  jan: 1,
  feb: 2,
  mar: 3,
  apr: 4,
  may: 5,
  jun: 6,
  jul: 7,
  aug: 8,
  sep: 9,
  oct: 10,
  nov: 11,
  dec: 12,
};

/**
 * Merges two ExtractedMetadata objects, preferring defined fields from `primary`.
 */
export function mergeMetadata(
  primary: ExtractedMetadata | null,
  secondary: ExtractedMetadata | null,
): ExtractedMetadata | null {
  const timestamp = primary?.timestamp ?? secondary?.timestamp;
  const coordinates = primary?.coordinates ?? secondary?.coordinates;
  if (!timestamp && !coordinates) {
    return null;
  }
  const result: ExtractedMetadata = {};
  if (timestamp) result.timestamp = timestamp;
  if (coordinates) result.coordinates = coordinates;
  return result;
}

/**
 * Validates and normalizes geographic coordinates to 6 decimal places.
 * Rejects non-finite values, out-of-range coordinates, and uninitialized (0, 0).
 */
export function normalizeCoordinate(lat: number, lng: number): Coordinate | null {
  if (
    !Number.isFinite(lat) ||
    !Number.isFinite(lng) ||
    lat < -90 ||
    lat > 90 ||
    lng < -180 ||
    lng > 180
  ) {
    return null;
  }
  if (Math.abs(lat) < NULL_ISLAND_EPSILON && Math.abs(lng) < NULL_ISLAND_EPSILON) {
    return null;
  }
  return {
    latitude: Number(lat.toFixed(6)),
    longitude: Number(lng.toFixed(6)),
  };
}

/**
 * Parses a timezone offset string ("Z", "+02:00", "-0530", "+02") into minutes from UTC.
 */
export function parseTimezoneOffsetMinutes(offsetStr?: string | null): number | null {
  if (!offsetStr) return null;
  const trimmed = offsetStr.trim();
  if (!trimmed) return null;
  if (trimmed === 'Z' || trimmed === 'z' || trimmed === 'GMT' || trimmed === 'UTC') {
    return 0;
  }
  const match = trimmed.match(/^([+-])(\d{2})(?::?(\d{2}))?$/);
  if (!match) return null;

  const sign = match[1] === '-' ? -1 : 1;
  const hh = parseInt(match[2], 10);
  const mm = match[3] ? parseInt(match[3], 10) : 0;
  if (hh > 14 || mm > 59) return null;

  const total = sign * (hh * 60 + mm);
  return total === 0 ? 0 : total;
}

/**
 * Converts a fractional-second string (e.g. "5", "12", "123456") into milliseconds (0-999).
 */
export function parseSubSecMs(subSecStr?: string | null): number {
  if (!subSecStr) return 0;
  const match = subSecStr.trim().match(/^(\d+)/);
  if (!match) return 0;
  const ms = parseInt(match[1].padEnd(3, '0').slice(0, 3), 10);
  return Number.isFinite(ms) ? ms : 0;
}

/**
 * Validates calendar components and builds a Date either in UTC (using an explicit offset)
 * or in the browser's local timezone when `utcOffsetMinutes` is null.
 */
export function buildValidatedDate(
  year: number,
  month: number,
  day: number,
  hour: number,
  min: number,
  sec: number,
  ms: number,
  utcOffsetMinutes: number | null,
  minYear: number = MIN_VALID_YEAR,
  maxYear: number = MAX_VALID_YEAR,
): Date | null {
  if (
    year < minYear ||
    year > maxYear ||
    month < 1 ||
    month > 12 ||
    day < 1 ||
    day > 31 ||
    hour < 0 ||
    hour > 23 ||
    min < 0 ||
    min > 59 ||
    sec < 0 ||
    sec > 59 ||
    ms < 0 ||
    ms > 999
  ) {
    return null;
  }

  if (utcOffsetMinutes !== null) {
    const check = new Date(Date.UTC(year, month - 1, day));
    if (
      !Number.isFinite(check.getTime()) ||
      check.getUTCFullYear() !== year ||
      check.getUTCMonth() !== month - 1 ||
      check.getUTCDate() !== day
    ) {
      return null;
    }
    const utcMs = Date.UTC(year, month - 1, day, hour, min, sec, ms) - utcOffsetMinutes * 60_000;
    const date = new Date(utcMs);
    return Number.isFinite(date.getTime()) ? date : null;
  }

  const date = new Date(year, month - 1, day, hour, min, sec, ms);
  if (
    !Number.isFinite(date.getTime()) ||
    date.getFullYear() !== year ||
    date.getMonth() !== month - 1 ||
    date.getDate() !== day
  ) {
    return null;
  }
  return date;
}

/**
 * Parses EXIF, ISO 8601, XMP, and RFC 1123/2822 timestamp strings with optional
 * separate timezone offset and sub-second values.
 */
export function parseFlexibleDate(
  dateStr: string,
  separateOffset?: string,
  separateSubSec?: string,
): Date | null {
  const trimmed = dateStr.trim();
  if (!trimmed) return null;

  const isoMatch = trimmed.match(
    /^(\d{4})[:/-](\d{2})[:/-](\d{2})[ T](\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:?\d{2}|[+-]\d{2})?$/i,
  );
  if (isoMatch) {
    const year = parseInt(isoMatch[1], 10);
    const month = parseInt(isoMatch[2], 10);
    const day = parseInt(isoMatch[3], 10);
    const hour = parseInt(isoMatch[4], 10);
    const min = parseInt(isoMatch[5], 10);
    const sec = parseInt(isoMatch[6], 10);
    const ms = isoMatch[7] ? parseSubSecMs(isoMatch[7]) : parseSubSecMs(separateSubSec);
    const offsetStr = isoMatch[8] ?? separateOffset;
    const utcOffsetMinutes = parseTimezoneOffsetMinutes(offsetStr);
    return buildValidatedDate(year, month, day, hour, min, sec, ms, utcOffsetMinutes);
  }

  // RFC 1123 / 2822 fallback (commonly used by PNG "Creation Time" tEXt/iTXt chunks)
  const rfcMatch = trimmed.match(
    /^(?:[A-Za-z]{3},\s+)?(\d{1,2})\s+([A-Za-z]{3})\s+(\d{4})\s+(\d{2}):(\d{2}):(\d{2})(?:\s+(GMT|UTC|Z|[+-]\d{2}:?\d{2}))?$/i,
  );
  if (rfcMatch) {
    const day = parseInt(rfcMatch[1], 10);
    const month = MONTH_NAME_MAP[rfcMatch[2].toLowerCase()];
    const year = parseInt(rfcMatch[3], 10);
    const hour = parseInt(rfcMatch[4], 10);
    const min = parseInt(rfcMatch[5], 10);
    const sec = parseInt(rfcMatch[6], 10);
    if (!month) return null;
    const utcOffsetMinutes = parseTimezoneOffsetMinutes(rfcMatch[7] ?? separateOffset);
    return buildValidatedDate(year, month, day, hour, min, sec, 0, utcOffsetMinutes);
  }

  return null;
}

function parseIso6709Component(raw: string, degreeDigits: 2 | 3): number | null {
  const match = raw.match(/^([+-])(\d+)(\.\d+)?$/);
  if (!match) return null;
  const sign = match[1] === '-' ? -1 : 1;
  const intPart = match[2];
  const fracPart = match[3] ?? '';

  if (intPart.length === degreeDigits) {
    return sign * parseFloat(`${intPart}${fracPart}`);
  }
  if (intPart.length === degreeDigits + 2) {
    const deg = parseInt(intPart.slice(0, degreeDigits), 10);
    const min = parseFloat(`${intPart.slice(degreeDigits)}${fracPart}`);
    return sign * (deg + min / 60);
  }
  if (intPart.length === degreeDigits + 4) {
    const deg = parseInt(intPart.slice(0, degreeDigits), 10);
    const min = parseInt(intPart.slice(degreeDigits, degreeDigits + 2), 10);
    const sec = parseFloat(`${intPart.slice(degreeDigits + 2)}${fracPart}`);
    return sign * (deg + min / 60 + sec / 3600);
  }
  return null;
}

/**
 * Parses ISO 6709 location strings used in MP4/MOV ©xyz and QuickTime location atoms,
 * e.g. "+48.1371+011.5761+520.00/", "+4808.22+01134.56/", or "+480813.7+0113434.0/".
 */
export function parseIso6709Coordinates(raw: string): Coordinate | null {
  const trimmed = raw.trim();
  const match = trimmed.match(/^([+-]\d{2,}(?:\.\d+)?)([+-]\d{3,}(?:\.\d+)?)/);
  if (!match) return null;

  const lat = parseIso6709Component(match[1], 2);
  const lng = parseIso6709Component(match[2], 3);
  if (lat === null || lng === null) return null;

  return normalizeCoordinate(lat, lng);
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function readXmpValue(xmp: string, tagNames: readonly string[]): string | null {
  for (const tag of tagNames) {
    const escaped = escapeRegExp(tag);
    const attrMatch = xmp.match(new RegExp(`(?:^|\\s)${escaped}\\s*=\\s*(?:"([^"]*)"|'([^']*)')`));
    if (attrMatch) {
      const val = (attrMatch[1] ?? attrMatch[2] ?? '').trim();
      if (val) return val;
    }
    const elemMatch = xmp.match(new RegExp(`<${escaped}(?:\\s[^>]*)?>\\s*([^<]+?)\\s*</${escaped}>`));
    if (elemMatch) {
      const val = elemMatch[1].trim();
      if (val) return val;
    }
  }
  return null;
}

function parseXmpCoordValue(raw: string, separateRef?: string | null): number | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;

  let ref = (separateRef ?? '').trim().toUpperCase();
  let body = trimmed;

  const trailingRefMatch = body.match(/([NSEW])$/i);
  if (trailingRefMatch) {
    ref = trailingRefMatch[1].toUpperCase();
    body = body.slice(0, -1).trim();
  }

  let value: number | null = null;

  // Decimal format: e.g. "-33.865" or "48.137154"
  if (/^[+-]?\d+(?:\.\d+)?$/.test(body)) {
    value = parseFloat(body);
  } else {
    // XMP DMS / DM formats: "49,36.7000", "49,36,42.5", "49°36'42.5\""
    const parts = body
      .replace(/[°'"]/g, ',')
      .split(',')
      .map((part) => part.trim())
      .filter((part) => part.length > 0);
    if (parts.length >= 2 && parts.length <= 3 && parts.every((p) => /^[+-]?\d+(?:\.\d+)?$/.test(p))) {
      const nums = parts.map((p) => parseFloat(p));
      const sign = nums[0] < 0 ? -1 : 1;
      const deg = Math.abs(nums[0]);
      const min = Math.abs(nums[1] ?? 0);
      const sec = Math.abs(nums[2] ?? 0);
      value = sign * (deg + min / 60 + sec / 3600);
    }
  }

  if (value === null || !Number.isFinite(value)) return null;

  if (ref === 'S' || ref === 'W') {
    value = -Math.abs(value);
  } else if (ref === 'N' || ref === 'E') {
    value = Math.abs(value);
  }

  return value;
}

/**
 * Extracts timestamp and GPS coordinates from an XMP XML packet.
 */
export function parseXmpMetadata(xmpText: string): ExtractedMetadata | null {
  if (!xmpText) return null;

  let coordinates: Coordinate | null = null;
  const latRaw = readXmpValue(xmpText, ['exif:GPSLatitude']);
  const lngRaw = readXmpValue(xmpText, ['exif:GPSLongitude']);
  if (latRaw && lngRaw) {
    const latRef = readXmpValue(xmpText, ['exif:GPSLatitudeRef']);
    const lngRef = readXmpValue(xmpText, ['exif:GPSLongitudeRef']);
    const lat = parseXmpCoordValue(latRaw, latRef);
    const lng = parseXmpCoordValue(lngRaw, lngRef);
    if (lat !== null && lng !== null) {
      coordinates = normalizeCoordinate(lat, lng);
    }
  }

  let timestamp: Date | null = null;
  const dateCandidates: readonly (readonly string[])[] = [
    ['exif:DateTimeOriginal'],
    ['photoshop:DateCreated'],
    ['xmp:CreateDate'],
    ['exif:DateTimeDigitized'],
    ['xmp:ModifyDate'],
  ];
  for (const tags of dateCandidates) {
    const rawDate = readXmpValue(xmpText, tags);
    if (!rawDate) continue;
    const parsed = parseFlexibleDate(rawDate);
    if (parsed) {
      timestamp = parsed;
      break;
    }
  }

  if (!timestamp && !coordinates) return null;
  const result: ExtractedMetadata = {};
  if (timestamp) result.timestamp = timestamp;
  if (coordinates) result.coordinates = coordinates;
  return result;
}

/**
 * Extracts a capture timestamp from common camera, Pixel, screenshot, and messenger
 * filename patterns when embedded container metadata does not provide one.
 */
export function extractTimestampFromFilename(filename: string): Date | null {
  if (!filename) return null;
  const baseName = filename.split(/[\\/]/).pop() ?? filename;
  const stem = baseName.replace(/\.[^.]+$/, '');
  if (!stem) return null;

  const maxYear = new Date().getFullYear() + 1;

  // 1. Google Pixel UTC: PXL_YYYYMMDD_HHMMSS[mmm]
  const pxlMatch = stem.match(
    /(?:^|[^\w])PXL_((?:19|20)\d{2})(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])_([01]\d|2[0-3])([0-5]\d)([0-5]\d)(\d{3})?(?:[^\d]|$)/i,
  );
  if (pxlMatch) {
    const date = buildValidatedDate(
      parseInt(pxlMatch[1], 10),
      parseInt(pxlMatch[2], 10),
      parseInt(pxlMatch[3], 10),
      parseInt(pxlMatch[4], 10),
      parseInt(pxlMatch[5], 10),
      parseInt(pxlMatch[6], 10),
      pxlMatch[7] ? parseInt(pxlMatch[7], 10) : 0,
      0,
      MIN_FILENAME_YEAR,
      maxYear,
    );
    if (date) return date;
  }

  // 2. Explicit ISO datetime with timezone
  const isoTzMatch = stem.match(
    /((?:19|20)\d{2})-(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])[T_ ]([01]\d|2[0-3])[:.-]([0-5]\d)[:.-]([0-5]\d)(?:[.,](\d{1,3}))?(Z|[+-]\d{2}:?\d{2})/i,
  );
  if (isoTzMatch) {
    const offset = parseTimezoneOffsetMinutes(isoTzMatch[8]);
    const date = buildValidatedDate(
      parseInt(isoTzMatch[1], 10),
      parseInt(isoTzMatch[2], 10),
      parseInt(isoTzMatch[3], 10),
      parseInt(isoTzMatch[4], 10),
      parseInt(isoTzMatch[5], 10),
      parseInt(isoTzMatch[6], 10),
      isoTzMatch[7] ? parseSubSecMs(isoTzMatch[7]) : 0,
      offset,
      MIN_FILENAME_YEAR,
      maxYear,
    );
    if (date) return date;
  }

  // 3. WhatsApp datetime: "WhatsApp Image 2024-06-15 at 14.30.22"
  const waDatetimeMatch = stem.match(
    /WhatsApp (?:Image|Video|Audio) ((?:19|20)\d{2})-(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01]) at ([01]\d|2[0-3])\.([0-5]\d)\.([0-5]\d)/i,
  );
  if (waDatetimeMatch) {
    const date = buildValidatedDate(
      parseInt(waDatetimeMatch[1], 10),
      parseInt(waDatetimeMatch[2], 10),
      parseInt(waDatetimeMatch[3], 10),
      parseInt(waDatetimeMatch[4], 10),
      parseInt(waDatetimeMatch[5], 10),
      parseInt(waDatetimeMatch[6], 10),
      0,
      null,
      MIN_FILENAME_YEAR,
      maxYear,
    );
    if (date) return date;
  }

  // 4. Compact datetime: IMG_YYYYMMDD_HHMMSS, VID_..., MVIMG_..., Screenshot_YYYYMMDD-HHMMSS
  const compactMatch = stem.match(
    /(?:^|[^\d])((?:19|20)\d{2})(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])[_ -]([01]\d|2[0-3])([0-5]\d)([0-5]\d)(?:[_.-]?(\d{3}))?(?:$|[^\d])/,
  );
  if (compactMatch) {
    const date = buildValidatedDate(
      parseInt(compactMatch[1], 10),
      parseInt(compactMatch[2], 10),
      parseInt(compactMatch[3], 10),
      parseInt(compactMatch[4], 10),
      parseInt(compactMatch[5], 10),
      parseInt(compactMatch[6], 10),
      compactMatch[7] ? parseInt(compactMatch[7], 10) : 0,
      null,
      MIN_FILENAME_YEAR,
      maxYear,
    );
    if (date) return date;
  }

  // 5. Separated datetime: Screenshot_2024-06-15-14-30-22, signal-2024-06-15-14-30-22
  const separatedMatch = stem.match(
    /(?:^|[^\d])((?:19|20)\d{2})[-._](0[1-9]|1[0-2])[-._](0[1-9]|[12]\d|3[01])[T_ -]+([01]\d|2[0-3])[-._:]([0-5]\d)[-._:]([0-5]\d)(?:[-._](\d{3}))?(?:$|[^\d])/,
  );
  if (separatedMatch) {
    const date = buildValidatedDate(
      parseInt(separatedMatch[1], 10),
      parseInt(separatedMatch[2], 10),
      parseInt(separatedMatch[3], 10),
      parseInt(separatedMatch[4], 10),
      parseInt(separatedMatch[5], 10),
      parseInt(separatedMatch[6], 10),
      separatedMatch[7] ? parseInt(separatedMatch[7], 10) : 0,
      null,
      MIN_FILENAME_YEAR,
      maxYear,
    );
    if (date) return date;
  }

  // 6. WhatsApp date-only: IMG-YYYYMMDD-WA0001, VID-YYYYMMDD-WA0001, AUD-YYYYMMDD-WA0001
  const waDateOnlyMatch = stem.match(
    /(?:IMG|VID|AUD)-((?:19|20)\d{2})(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])-WA\d+/i,
  );
  if (waDateOnlyMatch) {
    const date = buildValidatedDate(
      parseInt(waDateOnlyMatch[1], 10),
      parseInt(waDateOnlyMatch[2], 10),
      parseInt(waDateOnlyMatch[3], 10),
      0,
      0,
      0,
      0,
      null,
      MIN_FILENAME_YEAR,
      maxYear,
    );
    if (date) return date;
  }

  return null;
}
