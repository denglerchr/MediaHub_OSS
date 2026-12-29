import { Coordinate } from '../../../core/models';
import {
  ExtractedMetadata,
  buildValidatedDate,
  normalizeCoordinate,
  parseFlexibleDate,
} from './date-parsing';

const TIFF_TYPE_RATIONAL = 5;
const TIFF_TYPE_SRATIONAL = 10;
const TIFF_TYPE_FLOAT = 11;
const TIFF_TYPE_DOUBLE = 12;

interface ExifIfdData {
  dateTimeOriginal: string;
  dateTimeDigitized: string;
  offsetTime: string;
  offsetTimeOriginal: string;
  offsetTimeDigitized: string;
  subSecTime: string;
  subSecTimeOriginal: string;
  subSecTimeDigitized: string;
}

interface GpsIfdData {
  coordinates: Coordinate | null;
  utcTimestamp: Date | null;
}

/**
 * Parses a TIFF/EXIF payload starting at `tiffOffset` within `view`.
 * Supports EXIF 2.31+ timezone offsets, sub-second tags, GPS UTC timestamp fallback,
 * RATIONAL/SRATIONAL/FLOAT/DOUBLE GPS tags, and partial/zero-denominator minute/second tags.
 */
export function parseTiffExif(view: DataView, tiffOffset: number): ExtractedMetadata | null {
  if (tiffOffset + 8 > view.byteLength) return null;

  const byteOrder = view.getUint16(tiffOffset);
  let littleEndian: boolean;
  if (byteOrder === 0x4949) {
    littleEndian = true; // "II" (Intel Little Endian)
  } else if (byteOrder === 0x4d4d) {
    littleEndian = false; // "MM" (Motorola Big Endian)
  } else {
    return null;
  }

  if (view.getUint16(tiffOffset + 2, littleEndian) !== 0x002a) return null;

  const firstIfdOffset = view.getUint32(tiffOffset + 4, littleEndian);
  if (firstIfdOffset === 0) return null;

  const ifdOffset = tiffOffset + firstIfdOffset;
  let exifSubIfdOffset = 0;
  let gpsSubIfdOffset = 0;
  let dateTimeStr = '';

  if (ifdOffset + 2 <= view.byteLength) {
    const numEntries = view.getUint16(ifdOffset, littleEndian);
    let entryOffset = ifdOffset + 2;
    for (let i = 0; i < numEntries; i++) {
      if (entryOffset + 12 > view.byteLength) break;
      const tag = view.getUint16(entryOffset, littleEndian);

      if (tag === 0x8769) {
        exifSubIfdOffset = view.getUint32(entryOffset + 8, littleEndian);
      } else if (tag === 0x8825) {
        gpsSubIfdOffset = view.getUint32(entryOffset + 8, littleEndian);
      } else if (tag === 0x0132) {
        dateTimeStr = readTiffString(view, entryOffset, tiffOffset, littleEndian);
      }
      entryOffset += 12;
    }
  }

  const exifData: ExifIfdData = {
    dateTimeOriginal: '',
    dateTimeDigitized: '',
    offsetTime: '',
    offsetTimeOriginal: '',
    offsetTimeDigitized: '',
    subSecTime: '',
    subSecTimeOriginal: '',
    subSecTimeDigitized: '',
  };

  // Read the full Exif SubIFD so OffsetTime* and SubSecTime* tags after DateTimeOriginal are captured.
  if (exifSubIfdOffset > 0) {
    const subIfdOffset = tiffOffset + exifSubIfdOffset;
    if (subIfdOffset + 2 <= view.byteLength) {
      const numEntries = view.getUint16(subIfdOffset, littleEndian);
      let entryOffset = subIfdOffset + 2;
      for (let i = 0; i < numEntries; i++) {
        if (entryOffset + 12 > view.byteLength) break;
        const tag = view.getUint16(entryOffset, littleEndian);

        switch (tag) {
          case 0x9003:
            exifData.dateTimeOriginal = readTiffString(view, entryOffset, tiffOffset, littleEndian);
            break;
          case 0x9004:
            exifData.dateTimeDigitized = readTiffString(view, entryOffset, tiffOffset, littleEndian);
            break;
          case 0x9010:
            exifData.offsetTime = readTiffString(view, entryOffset, tiffOffset, littleEndian);
            break;
          case 0x9011:
            exifData.offsetTimeOriginal = readTiffString(view, entryOffset, tiffOffset, littleEndian);
            break;
          case 0x9012:
            exifData.offsetTimeDigitized = readTiffString(view, entryOffset, tiffOffset, littleEndian);
            break;
          case 0x9290:
            exifData.subSecTime = readTiffString(view, entryOffset, tiffOffset, littleEndian);
            break;
          case 0x9291:
            exifData.subSecTimeOriginal = readTiffString(view, entryOffset, tiffOffset, littleEndian);
            break;
          case 0x9292:
            exifData.subSecTimeDigitized = readTiffString(view, entryOffset, tiffOffset, littleEndian);
            break;
        }
        entryOffset += 12;
      }
    }
  }

  let gpsData: GpsIfdData = { coordinates: null, utcTimestamp: null };
  if (gpsSubIfdOffset > 0) {
    gpsData = parseGpsIfd(view, gpsSubIfdOffset, tiffOffset, littleEndian);
  }

  let date: Date | null = null;
  if (exifData.dateTimeOriginal) {
    date = parseFlexibleDate(
      exifData.dateTimeOriginal,
      exifData.offsetTimeOriginal || exifData.offsetTime,
      exifData.subSecTimeOriginal,
    );
  }
  if (!date && exifData.dateTimeDigitized) {
    date = parseFlexibleDate(
      exifData.dateTimeDigitized,
      exifData.offsetTimeDigitized || exifData.offsetTime,
      exifData.subSecTimeDigitized,
    );
  }
  if (!date && dateTimeStr) {
    date = parseFlexibleDate(dateTimeStr, exifData.offsetTime, exifData.subSecTime);
  }
  if (!date && gpsData.utcTimestamp) {
    date = gpsData.utcTimestamp;
  }

  if (!date && !gpsData.coordinates) {
    return null;
  }

  const result: ExtractedMetadata = {};
  if (date) result.timestamp = date;
  if (gpsData.coordinates) result.coordinates = gpsData.coordinates;
  return result;
}

function parseGpsIfd(
  view: DataView,
  gpsIfdOffset: number,
  tiffOffset: number,
  littleEndian: boolean,
): GpsIfdData {
  const gpsOffset = tiffOffset + gpsIfdOffset;
  if (gpsOffset + 2 > view.byteLength) {
    return { coordinates: null, utcTimestamp: null };
  }

  const numEntries = view.getUint16(gpsOffset, littleEndian);
  let latRef = '';
  let lngRef = '';
  let latValues: number[] | null = null;
  let lngValues: number[] | null = null;
  let gpsTimeValues: number[] | null = null;
  let gpsDateStamp = '';

  let entryOffset = gpsOffset + 2;
  for (let i = 0; i < numEntries; i++) {
    if (entryOffset + 12 > view.byteLength) break;
    const tag = view.getUint16(entryOffset, littleEndian);

    switch (tag) {
      case 0x0001:
        latRef = readTiffString(view, entryOffset, tiffOffset, littleEndian).trim().toUpperCase();
        break;
      case 0x0002:
        latValues = readGpsValues(view, entryOffset, tiffOffset, littleEndian);
        break;
      case 0x0003:
        lngRef = readTiffString(view, entryOffset, tiffOffset, littleEndian).trim().toUpperCase();
        break;
      case 0x0004:
        lngValues = readGpsValues(view, entryOffset, tiffOffset, littleEndian);
        break;
      case 0x0007:
        gpsTimeValues = readGpsValues(view, entryOffset, tiffOffset, littleEndian);
        break;
      case 0x001d:
        gpsDateStamp = readTiffString(view, entryOffset, tiffOffset, littleEndian).trim();
        break;
    }
    entryOffset += 12;
  }

  let coordinates: Coordinate | null = null;
  if (latValues && lngValues) {
    let lat = dmsToDecimal(latValues);
    let lng = dmsToDecimal(lngValues);

    if (latRef.startsWith('S')) {
      lat = -Math.abs(lat);
    } else if (latRef.startsWith('N')) {
      lat = Math.abs(lat);
    }

    if (lngRef.startsWith('W')) {
      lng = -Math.abs(lng);
    } else if (lngRef.startsWith('E')) {
      lng = Math.abs(lng);
    }

    coordinates = normalizeCoordinate(lat, lng);
  }

  let utcTimestamp: Date | null = null;
  if (gpsDateStamp && gpsTimeValues) {
    utcTimestamp = parseGpsUtcTimestamp(gpsDateStamp, gpsTimeValues);
  }

  return { coordinates, utcTimestamp };
}

function dmsToDecimal(values: readonly number[]): number {
  const deg = values[0] ?? 0;
  const min = values[1] ?? 0;
  const sec = values[2] ?? 0;
  const sign = deg < 0 || (deg === 0 && (min < 0 || (min === 0 && sec < 0))) ? -1 : 1;
  return sign * (Math.abs(deg) + Math.abs(min) / 60 + Math.abs(sec) / 3600);
}

function parseGpsUtcTimestamp(dateStamp: string, timeValues: readonly number[]): Date | null {
  const match = dateStamp.match(/^(\d{4}):(\d{2}):(\d{2})$/);
  if (!match) return null;

  const year = parseInt(match[1], 10);
  const month = parseInt(match[2], 10);
  const day = parseInt(match[3], 10);
  const hour = Math.floor(timeValues[0] ?? 0);
  const min = Math.floor(timeValues[1] ?? 0);
  const rawSec = timeValues[2] ?? 0;
  if (!Number.isFinite(rawSec) || rawSec < 0 || rawSec >= 60) return null;

  const sec = Math.floor(rawSec);
  const ms = Math.round((rawSec - sec) * 1000);
  if (ms >= 1000) {
    const base = buildValidatedDate(year, month, day, hour, min, sec, 0, 0);
    return base ? new Date(base.getTime() + ms) : null;
  }

  return buildValidatedDate(year, month, day, hour, min, sec, ms, 0);
}

function readGpsValues(
  view: DataView,
  entryOffset: number,
  tiffOffset: number,
  littleEndian: boolean,
): number[] | null {
  const type = view.getUint16(entryOffset + 2, littleEndian);
  const count = view.getUint32(entryOffset + 4, littleEndian);
  if (count < 1) return null;

  const readCount = Math.min(count, 3);
  const valueOffset = view.getUint32(entryOffset + 8, littleEndian);
  const values: number[] = [];

  if (type === TIFF_TYPE_RATIONAL || type === TIFF_TYPE_SRATIONAL) {
    const actualOffset = tiffOffset + valueOffset;
    if (actualOffset + readCount * 8 > view.byteLength) return null;

    const isSigned = type === TIFF_TYPE_SRATIONAL;
    for (let i = 0; i < readCount; i++) {
      const num = isSigned
        ? view.getInt32(actualOffset + i * 8, littleEndian)
        : view.getUint32(actualOffset + i * 8, littleEndian);
      const den = isSigned
        ? view.getInt32(actualOffset + i * 8 + 4, littleEndian)
        : view.getUint32(actualOffset + i * 8 + 4, littleEndian);

      if (den === 0) {
        if (i === 0 || num !== 0) {
          return null;
        }
        values.push(0);
      } else {
        values.push(num / den);
      }
    }
  } else if (type === TIFF_TYPE_FLOAT) {
    const actualOffset = count === 1 ? entryOffset + 8 : tiffOffset + valueOffset;
    if (actualOffset + readCount * 4 > view.byteLength) return null;

    for (let i = 0; i < readCount; i++) {
      const val = view.getFloat32(actualOffset + i * 4, littleEndian);
      if (!Number.isFinite(val)) return null;
      values.push(val);
    }
  } else if (type === TIFF_TYPE_DOUBLE) {
    const actualOffset = tiffOffset + valueOffset;
    if (actualOffset + readCount * 8 > view.byteLength) return null;

    for (let i = 0; i < readCount; i++) {
      const val = view.getFloat64(actualOffset + i * 8, littleEndian);
      if (!Number.isFinite(val)) return null;
      values.push(val);
    }
  } else {
    return null;
  }

  while (values.length < 3) {
    values.push(0);
  }
  return values;
}

function readTiffString(
  view: DataView,
  entryOffset: number,
  tiffOffset: number,
  littleEndian: boolean,
): string {
  const count = view.getUint32(entryOffset + 4, littleEndian);
  if (count === 0) return '';
  const valueOffset = view.getUint32(entryOffset + 8, littleEndian);
  const actualOffset = count <= 4 ? entryOffset + 8 : tiffOffset + valueOffset;

  if (actualOffset + count > view.byteLength) return '';

  let str = '';
  let started = false;
  for (let i = 0; i < count; i++) {
    const charCode = view.getUint8(actualOffset + i);
    if (charCode === 0) {
      if (started) break;
      continue;
    }
    started = true;
    str += String.fromCharCode(charCode);
  }
  return str;
}
