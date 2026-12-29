import {
  ExtractedMetadata,
  extractTimestampFromFilename,
  mergeMetadata,
  parseFlexibleDate,
  parseXmpMetadata,
} from './metadata/date-parsing';
import { extractIsobmffImageMetadata, extractMp4MetadataFromFile } from './metadata/isobmff';
import { parseTiffExif } from './metadata/tiff-exif';

export type { ExtractedMetadata };
export { extractTimestampFromFilename };

const INITIAL_IMAGE_SLICE_BYTES = 512 * 1024;
const MAX_JPEG_SLICE_BYTES = 4 * 1024 * 1024;
const MAX_METADATA_CHUNK_BYTES = 1024 * 1024;
const MIN_CONTAINER_BYTES = 16;

const EXIF_HEADER = [0x45, 0x78, 0x69, 0x66, 0x00, 0x00] as const; // "Exif\0\0"
const XMP_HEADER = 'http://ns.adobe.com/xap/1.0/\0';
const ISOBMFF_IMAGE_BRANDS = new Set([
  'avif',
  'avis',
  'heic',
  'heix',
  'hevc',
  'hevx',
  'mif1',
  'msf1',
]);

const utf8Decoder = new TextDecoder('utf-8', { fatal: false });
const latin1Decoder = new TextDecoder('latin1');

/**
 * Extracts capture timestamps and GPS coordinates from uploaded media files using
 * container magic-byte detection, with a filename-pattern timestamp fallback.
 *
 * Supported containers: JPEG (EXIF + XMP, adaptive header reading up to 4 MiB),
 * WebP (EXIF + XMP), PNG (eXIf + iTXt/tEXt), AVIF/HEIF (iinf/iloc Exif + XMP),
 * and MP4/MOV/M4V/M4A (mvhd, udta ©xyz/©day, QuickTime meta keys/ilst).
 */
export async function extractMetadata(file: File): Promise<ExtractedMetadata | null> {
  let extracted: ExtractedMetadata | null = null;

  try {
    const filenameLower = file.name.toLowerCase();
    const isMp4OrQuickTime =
      file.type.startsWith('video/mp4') ||
      file.type.startsWith('video/quicktime') ||
      file.type.startsWith('audio/mp4') ||
      file.type.startsWith('audio/m4a') ||
      filenameLower.endsWith('.mp4') ||
      filenameLower.endsWith('.mov') ||
      filenameLower.endsWith('.m4v') ||
      filenameLower.endsWith('.m4a');

    const isImageCandidate =
      file.type.startsWith('image/') ||
      filenameLower.endsWith('.jpg') ||
      filenameLower.endsWith('.jpeg') ||
      filenameLower.endsWith('.png') ||
      filenameLower.endsWith('.webp') ||
      filenameLower.endsWith('.avif') ||
      filenameLower.endsWith('.heic') ||
      filenameLower.endsWith('.heif');

    if (file.size >= MIN_CONTAINER_BYTES) {
      if (isImageCandidate) {
        const initialSlice = file.slice(0, Math.min(file.size, INITIAL_IMAGE_SLICE_BYTES));
        const initialBuffer = await initialSlice.arrayBuffer();
        extracted = await extractImageMetadata(file, initialBuffer);
      } else if (isMp4OrQuickTime) {
        extracted = await extractMp4MetadataFromFile(file);
      }
    }
  } catch (err) {
    console.error('[MetadataExtractor] Failed to extract metadata:', err);
  }

  if (!extracted?.timestamp) {
    const filenameDate = extractTimestampFromFilename(file.name);
    if (filenameDate) {
      extracted = mergeMetadata(extracted, { timestamp: filenameDate });
    }
  }

  return extracted;
}

async function extractImageMetadata(
  file: File,
  initialBuffer: ArrayBuffer,
): Promise<ExtractedMetadata | null> {
  if (initialBuffer.byteLength < 12) return null;
  const view = new DataView(initialBuffer);

  // JPEG: 0xFF 0xD8
  if (view.getUint16(0) === 0xffd8) {
    return extractJpegMetadata(file, initialBuffer);
  }

  // PNG: 89 50 4E 47 0D 0A 1A 0A
  if (
    view.getUint32(0) === 0x89504e47 &&
    view.getUint32(4) === 0x0d0a1a0a
  ) {
    return extractPngMetadata(file, initialBuffer);
  }

  // WebP: RIFF....WEBP
  if (readAscii(view, 0, 4) === 'RIFF' && readAscii(view, 8, 4) === 'WEBP') {
    return extractWebpMetadata(file, initialBuffer);
  }

  // AVIF / HEIF: ....ftyp<brand>
  if (readAscii(view, 4, 4) === 'ftyp') {
    const brand = readAscii(view, 8, 4).toLowerCase();
    if (ISOBMFF_IMAGE_BRANDS.has(brand)) {
      return extractIsobmffImageMetadata(file, initialBuffer);
    }
  }

  return null;
}

async function extractJpegMetadata(
  file: File,
  initialBuffer: ArrayBuffer,
): Promise<ExtractedMetadata | null> {
  let buffer = initialBuffer;
  let sliceSize = initialBuffer.byteLength;

  while (true) {
    const { metadata, truncated } = scanJpegSegments(buffer);
    if (metadata?.timestamp && metadata.coordinates) {
      return metadata;
    }
    if (!truncated || sliceSize >= file.size || sliceSize >= MAX_JPEG_SLICE_BYTES) {
      return metadata;
    }
    sliceSize = Math.min(file.size, MAX_JPEG_SLICE_BYTES, sliceSize * 2);
    buffer = await file.slice(0, sliceSize).arrayBuffer();
  }
}

function scanJpegSegments(buffer: ArrayBuffer): {
  metadata: ExtractedMetadata | null;
  truncated: boolean;
} {
  const view = new DataView(buffer);
  let exifMeta: ExtractedMetadata | null = null;
  let xmpMeta: ExtractedMetadata | null = null;
  let offset = 2;

  while (offset < view.byteLength) {
    if (view.getUint8(offset) !== 0xff) {
      return { metadata: mergeMetadata(exifMeta, xmpMeta), truncated: false };
    }
    while (offset < view.byteLength && view.getUint8(offset) === 0xff) {
      offset++;
    }
    if (offset >= view.byteLength) {
      return { metadata: mergeMetadata(exifMeta, xmpMeta), truncated: true };
    }

    const marker = view.getUint8(offset);
    offset++;

    // End of Image (EOI) or Start of Scan (SOS) marks end of metadata headers
    if (marker === 0xd9 || marker === 0xda) {
      return { metadata: mergeMetadata(exifMeta, xmpMeta), truncated: false };
    }
    // Standalone markers without a length field
    if (marker === 0x01 || marker === 0xd8 || (marker >= 0xd0 && marker <= 0xd7)) {
      continue;
    }

    if (offset + 2 > view.byteLength) {
      return { metadata: mergeMetadata(exifMeta, xmpMeta), truncated: true };
    }

    const length = view.getUint16(offset);
    if (length < 2) {
      return { metadata: mergeMetadata(exifMeta, xmpMeta), truncated: false };
    }
    const segmentEnd = offset + length;
    if (segmentEnd > view.byteLength) {
      return { metadata: mergeMetadata(exifMeta, xmpMeta), truncated: true };
    }

    if (marker === 0xe1) {
      const payloadStart = offset + 2;
      const payloadLength = length - 2;

      if (!exifMeta && startsWithBytes(view, payloadStart, payloadLength, EXIF_HEADER)) {
        exifMeta = parseTiffExif(view, payloadStart + EXIF_HEADER.length);
      } else if (
        !xmpMeta &&
        payloadLength > XMP_HEADER.length &&
        readAscii(view, payloadStart, XMP_HEADER.length) === XMP_HEADER
      ) {
        const xmpBytes = new Uint8Array(
          buffer,
          payloadStart + XMP_HEADER.length,
          payloadLength - XMP_HEADER.length,
        );
        xmpMeta = parseXmpMetadata(utf8Decoder.decode(xmpBytes));
      }
    }

    offset = segmentEnd;
  }

  return { metadata: mergeMetadata(exifMeta, xmpMeta), truncated: true };
}

async function readRange(
  file: File,
  initialBuffer: ArrayBuffer,
  offset: number,
  length: number,
): Promise<ArrayBuffer | null> {
  const end = offset + length;
  if (offset < 0 || length < 0 || end > file.size) return null;
  if (end <= initialBuffer.byteLength) {
    return initialBuffer.slice(offset, end);
  }
  return file.slice(offset, end).arrayBuffer();
}

async function extractPngMetadata(
  file: File,
  initialBuffer: ArrayBuffer,
): Promise<ExtractedMetadata | null> {
  let exifMeta: ExtractedMetadata | null = null;
  let xmpMeta: ExtractedMetadata | null = null;
  let creationTimeDate: Date | null = null;

  let offset = 8; // Skip 8-byte PNG signature
  while (offset + 8 <= file.size) {
    const hdrBuf = await readRange(file, initialBuffer, offset, 8);
    if (!hdrBuf || hdrBuf.byteLength < 8) break;
    const hdrView = new DataView(hdrBuf);
    const length = hdrView.getUint32(0);
    const type = readAscii(hdrView, 4, 4);
    const dataStart = offset + 8;

    if (type === 'IEND') break;

    if (length <= MAX_METADATA_CHUNK_BYTES && (type === 'eXIf' || type === 'iTXt' || type === 'tEXt')) {
      const payload = await readRange(file, initialBuffer, dataStart, length);
      if (payload) {
        if (type === 'eXIf' && !exifMeta) {
          exifMeta = parseMaybePrefixedExif(payload);
        } else if (type === 'iTXt') {
          const parsed = parsePngITXt(new Uint8Array(payload));
          if (parsed) {
            if (parsed.keyword === 'XML:com.adobe.xmp' && !xmpMeta) {
              xmpMeta = parseXmpMetadata(parsed.text);
            } else if (parsed.keyword === 'Creation Time' && !creationTimeDate) {
              creationTimeDate = parseFlexibleDate(parsed.text);
            }
          }
        } else if (type === 'tEXt' && !creationTimeDate) {
          const parsed = parsePngTEXt(new Uint8Array(payload));
          if (parsed && parsed.keyword === 'Creation Time') {
            creationTimeDate = parseFlexibleDate(parsed.text);
          }
        }
      }
    }

    offset = dataStart + length + 4; // +4 for CRC
  }

  const secondary = mergeMetadata(
    xmpMeta,
    creationTimeDate ? { timestamp: creationTimeDate } : null,
  );
  return mergeMetadata(exifMeta, secondary);
}

function parsePngITXt(bytes: Uint8Array): { keyword: string; text: string } | null {
  const kwEnd = bytes.indexOf(0);
  if (kwEnd < 0 || kwEnd + 3 > bytes.length) return null;

  const keyword = latin1Decoder.decode(bytes.subarray(0, kwEnd));
  const compressionFlag = bytes[kwEnd + 1];
  if (compressionFlag !== 0) return null; // Only uncompressed iTXt is handled without zlib

  const langStart = kwEnd + 3;
  const langEnd = bytes.indexOf(0, langStart);
  if (langEnd < 0) return null;

  const translatedEnd = bytes.indexOf(0, langEnd + 1);
  if (translatedEnd < 0) return null;

  const text = utf8Decoder.decode(bytes.subarray(translatedEnd + 1));
  return { keyword, text };
}

function parsePngTEXt(bytes: Uint8Array): { keyword: string; text: string } | null {
  const kwEnd = bytes.indexOf(0);
  if (kwEnd < 0) return null;
  return {
    keyword: latin1Decoder.decode(bytes.subarray(0, kwEnd)),
    text: latin1Decoder.decode(bytes.subarray(kwEnd + 1)),
  };
}

async function extractWebpMetadata(
  file: File,
  initialBuffer: ArrayBuffer,
): Promise<ExtractedMetadata | null> {
  let exifMeta: ExtractedMetadata | null = null;
  let xmpMeta: ExtractedMetadata | null = null;

  let offset = 12; // Skip "RIFF" + size + "WEBP"
  while (offset + 8 <= file.size) {
    const hdrBuf = await readRange(file, initialBuffer, offset, 8);
    if (!hdrBuf || hdrBuf.byteLength < 8) break;
    const hdrView = new DataView(hdrBuf);
    const type = readAscii(hdrView, 0, 4);
    const chunkSize = hdrView.getUint32(4, true); // RIFF uses little-endian sizes
    const dataStart = offset + 8;

    if (chunkSize <= MAX_METADATA_CHUNK_BYTES && (type === 'EXIF' || type === 'XMP ')) {
      const payload = await readRange(file, initialBuffer, dataStart, chunkSize);
      if (payload) {
        if (type === 'EXIF' && !exifMeta) {
          exifMeta = parseMaybePrefixedExif(payload);
        } else if (type === 'XMP ' && !xmpMeta) {
          xmpMeta = parseXmpMetadata(utf8Decoder.decode(new Uint8Array(payload)));
        }
      }
    }

    offset = dataStart + chunkSize + (chunkSize & 1); // RIFF chunks are even-byte padded
  }

  return mergeMetadata(exifMeta, xmpMeta);
}

function parseMaybePrefixedExif(buffer: ArrayBuffer): ExtractedMetadata | null {
  const view = new DataView(buffer);
  const startOffset = startsWithBytes(view, 0, view.byteLength, EXIF_HEADER)
    ? EXIF_HEADER.length
    : 0;
  return parseTiffExif(view, startOffset);
}

function startsWithBytes(
  view: DataView,
  offset: number,
  length: number,
  expected: readonly number[],
): boolean {
  if (length < expected.length || offset + expected.length > view.byteLength) return false;
  for (let i = 0; i < expected.length; i++) {
    if (view.getUint8(offset + i) !== expected[i]) return false;
  }
  return true;
}

function readAscii(view: DataView, offset: number, length: number): string {
  if (offset + length > view.byteLength) return '';
  let str = '';
  for (let i = 0; i < length; i++) {
    str += String.fromCharCode(view.getUint8(offset + i));
  }
  return str;
}
