import { Coordinate } from '../../../core/models';
import {
  ExtractedMetadata,
  mergeMetadata,
  parseFlexibleDate,
  parseIso6709Coordinates,
  parseXmpMetadata,
} from './date-parsing';
import { parseTiffExif } from './tiff-exif';

const MP4_SLICE_BYTES = 2 * 1024 * 1024;
const MAX_ITEM_BYTES = 1024 * 1024;
const SECONDS_FROM_1904_TO_1970 = 2082844800;
const utf8Decoder = new TextDecoder('utf-8', { fatal: false });

interface BoxHeader {
  type: string;
  headerSize: number;
  boxSize: number;
}

interface Mp4MoovResult {
  mvhdDate: Date | null;
  udtaDate: Date | null;
  quickTimeDate: Date | null;
  coordinates: Coordinate | null;
}

interface IlocEntry {
  constructionMethod: number;
  offset: number;
  length: number;
}

function readFourCC(view: DataView, offset: number): string {
  return String.fromCharCode(
    view.getUint8(offset),
    view.getUint8(offset + 1),
    view.getUint8(offset + 2),
    view.getUint8(offset + 3),
  );
}

export function readBoxHeader(
  view: DataView,
  offset: number,
  limit: number = view.byteLength,
): BoxHeader | null {
  if (offset < 0 || offset + 8 > limit) return null;

  const size = view.getUint32(offset);
  const type = readFourCC(view, offset + 4);
  const headerSize = size === 1 ? 16 : 8;

  let boxSize: number;
  if (size === 1) {
    if (offset + 16 > limit) return null;
    const bigSize = view.getBigUint64(offset + 8);
    if (bigSize > BigInt(Number.MAX_SAFE_INTEGER)) return null;
    boxSize = Number(bigSize);
  } else if (size === 0) {
    boxSize = limit - offset;
  } else {
    boxSize = size;
  }

  if (boxSize < headerSize) return null;
  return { type, headerSize, boxSize };
}

/**
 * Extracts timestamp and ISO 6709 GPS coordinates from MP4/MOV/M4A/M4V files.
 * Reads the head 2 MiB slice first and checks the trailing 2 MiB slice when `moov` is not at the front.
 */
export async function extractMp4MetadataFromFile(file: File): Promise<ExtractedMetadata | null> {
  const headSlice = file.slice(0, Math.min(file.size, MP4_SLICE_BYTES));
  const headBuffer = await headSlice.arrayBuffer();
  let result = extractMp4FromBuffer(headBuffer, false);

  if (!result && file.size > MP4_SLICE_BYTES) {
    const tailStart = Math.max(0, file.size - MP4_SLICE_BYTES);
    const tailSlice = file.slice(tailStart);
    const tailBuffer = await tailSlice.arrayBuffer();
    result = extractMp4FromBuffer(tailBuffer, true);
  }

  return result;
}

function extractMp4FromBuffer(buffer: ArrayBuffer, scanUnaligned: boolean): ExtractedMetadata | null {
  const view = new DataView(buffer);
  let offset = 0;

  while (offset + 8 <= view.byteLength) {
    const header = readBoxHeader(view, offset);
    if (!header) break;

    if (header.type === 'moov') {
      return moovResultToMetadata(
        parseMoov(view, offset + header.headerSize, Math.min(offset + header.boxSize, view.byteLength)),
      );
    }

    offset += header.boxSize;
  }

  // Trailing slices of non-faststart files often start mid-mdat rather than on a box boundary.
  if (scanUnaligned) {
    for (let i = 4; i <= view.byteLength - 4; i++) {
      if (
        view.getUint8(i) === 0x6d && // 'm'
        view.getUint8(i + 1) === 0x6f && // 'o'
        view.getUint8(i + 2) === 0x6f && // 'o'
        view.getUint8(i + 3) === 0x76 // 'v'
      ) {
        const boxStart = i - 4;
        const header = readBoxHeader(view, boxStart);
        if (header && header.type === 'moov') {
          const meta = moovResultToMetadata(
            parseMoov(
              view,
              boxStart + header.headerSize,
              Math.min(boxStart + header.boxSize, view.byteLength),
            ),
          );
          if (meta) return meta;
        }
      }
    }
  }

  return null;
}

function moovResultToMetadata(parsed: Mp4MoovResult): ExtractedMetadata | null {
  const timestamp = parsed.quickTimeDate ?? parsed.udtaDate ?? parsed.mvhdDate;
  const coordinates = parsed.coordinates;
  if (!timestamp && !coordinates) return null;

  const result: ExtractedMetadata = {};
  if (timestamp) result.timestamp = timestamp;
  if (coordinates) result.coordinates = coordinates;
  return result;
}

function mergeMoovResults(target: Mp4MoovResult, source: Partial<Mp4MoovResult>): void {
  if (!target.mvhdDate && source.mvhdDate) target.mvhdDate = source.mvhdDate;
  if (!target.udtaDate && source.udtaDate) target.udtaDate = source.udtaDate;
  if (!target.quickTimeDate && source.quickTimeDate) target.quickTimeDate = source.quickTimeDate;
  if (!target.coordinates && source.coordinates) target.coordinates = source.coordinates;
}

function parseMoov(view: DataView, start: number, end: number): Mp4MoovResult {
  const result: Mp4MoovResult = {
    mvhdDate: null,
    udtaDate: null,
    quickTimeDate: null,
    coordinates: null,
  };
  const limit = Math.min(end, view.byteLength);
  let offset = start;

  while (offset + 8 <= limit) {
    const header = readBoxHeader(view, offset, limit);
    if (!header) break;
    const contentStart = offset + header.headerSize;
    const contentEnd = Math.min(offset + header.boxSize, limit);

    if (header.type === 'mvhd') {
      result.mvhdDate = result.mvhdDate ?? parseMvhdDate(view, contentStart, contentEnd);
    } else if (header.type === 'udta') {
      mergeMoovResults(result, parseUdta(view, contentStart, contentEnd));
    } else if (header.type === 'meta') {
      mergeMoovResults(result, parseQuickTimeMeta(view, contentStart, contentEnd));
    }

    offset += header.boxSize;
  }

  return result;
}

function parseMvhdDate(view: DataView, start: number, end: number): Date | null {
  if (start + 16 > end) return null;
  const version = view.getUint8(start);
  if (version !== 0 && version !== 1) return null;

  let creationTimeSec = 0;
  if (version === 1) {
    if (start + 12 > end) return null;
    const bigSec = view.getBigUint64(start + 4);
    if (bigSec > BigInt(Number.MAX_SAFE_INTEGER)) return null;
    creationTimeSec = Number(bigSec);
  } else {
    creationTimeSec = view.getUint32(start + 4);
  }

  if (creationTimeSec >= SECONDS_FROM_1904_TO_1970) {
    const date = new Date((creationTimeSec - SECONDS_FROM_1904_TO_1970) * 1000);
    if (Number.isFinite(date.getTime()) && date.getUTCFullYear() <= 2100) {
      return date;
    }
  }
  return null;
}

function readUdtaText(view: DataView, start: number, end: number): string {
  // QuickTime international text atom: 2-byte length + 2-byte language code + UTF-8 text.
  if (start + 4 <= end) {
    const strLen = view.getUint16(start);
    if (strLen > 0 && start + 4 + strLen <= end) {
      return utf8Decoder.decode(new Uint8Array(view.buffer, view.byteOffset + start + 4, strLen));
    }
  }
  return utf8Decoder.decode(new Uint8Array(view.buffer, view.byteOffset + start, end - start));
}

function parseUdta(view: DataView, start: number, end: number): Partial<Mp4MoovResult> {
  const result: Partial<Mp4MoovResult> = {};
  let offset = start;

  while (offset + 8 <= end) {
    const header = readBoxHeader(view, offset, end);
    if (!header) break;
    const contentStart = offset + header.headerSize;
    const contentEnd = Math.min(offset + header.boxSize, end);

    if (header.type === '\u00a9xyz') {
      const coords = parseIso6709Coordinates(readUdtaText(view, contentStart, contentEnd));
      if (coords && !result.coordinates) {
        result.coordinates = coords;
      }
    } else if (header.type === '\u00a9day') {
      const date = parseFlexibleDate(readUdtaText(view, contentStart, contentEnd));
      if (date && !result.udtaDate) {
        result.udtaDate = date;
      }
    } else if (header.type === 'meta') {
      const metaRes = parseQuickTimeMeta(view, contentStart, contentEnd);
      if (!result.quickTimeDate && metaRes.quickTimeDate) {
        result.quickTimeDate = metaRes.quickTimeDate;
      }
      if (!result.coordinates && metaRes.coordinates) {
        result.coordinates = metaRes.coordinates;
      }
    }

    offset += header.boxSize;
  }

  return result;
}

function isKnownMetaChild(type: string): boolean {
  return type === 'hdlr' || type === 'keys' || type === 'ilst' || type === 'iinf' || type === 'iloc';
}

function getMetaChildrenStart(view: DataView, start: number, end: number): number {
  // QuickTime `meta` can omit the 4-byte FullBox version/flags and start directly with a child box.
  if (start + 8 <= end) {
    const direct = readBoxHeader(view, start, end);
    if (direct && isKnownMetaChild(direct.type) && start + direct.boxSize <= end) {
      return start;
    }
  }
  return start + 4;
}

function parseQuickTimeMeta(view: DataView, start: number, end: number): Partial<Mp4MoovResult> {
  const result: Partial<Mp4MoovResult> = {};
  const childrenStart = getMetaChildrenStart(view, start, end);
  if (childrenStart >= end) return result;

  const keys: string[] = [];
  let ilstRange: { start: number; end: number } | null = null;
  let offset = childrenStart;

  while (offset + 8 <= end) {
    const header = readBoxHeader(view, offset, end);
    if (!header) break;
    const contentStart = offset + header.headerSize;
    const contentEnd = Math.min(offset + header.boxSize, end);

    if (header.type === 'keys') {
      parseMdtaKeys(view, contentStart, contentEnd, keys);
    } else if (header.type === 'ilst') {
      ilstRange = { start: contentStart, end: contentEnd };
    }

    offset += header.boxSize;
  }

  if (!ilstRange || keys.length === 0) return result;

  let itemOffset = ilstRange.start;
  while (itemOffset + 8 <= ilstRange.end) {
    const itemHeader = readBoxHeader(view, itemOffset, ilstRange.end);
    if (!itemHeader) break;
    const keyIndex = view.getUint32(itemOffset + 4);
    const keyName = keyIndex >= 1 && keyIndex <= keys.length ? keys[keyIndex - 1] : '';

    if (
      keyName === 'com.apple.quicktime.location.ISO6709' ||
      keyName === 'com.apple.quicktime.creationdate'
    ) {
      const value = readIlstDataText(
        view,
        itemOffset + itemHeader.headerSize,
        Math.min(itemOffset + itemHeader.boxSize, ilstRange.end),
      );
      if (value) {
        if (keyName === 'com.apple.quicktime.location.ISO6709' && !result.coordinates) {
          result.coordinates = parseIso6709Coordinates(value);
        } else if (keyName === 'com.apple.quicktime.creationdate' && !result.quickTimeDate) {
          result.quickTimeDate = parseFlexibleDate(value);
        }
      }
    }

    itemOffset += itemHeader.boxSize;
  }

  return result;
}

function parseMdtaKeys(view: DataView, start: number, end: number, outKeys: string[]): void {
  // keys box: version(1) + flags(3) + entry_count(4) + repeated { key_size(4) + namespace(4) + value }
  if (start + 8 > end) return;
  const entryCount = view.getUint32(start + 4);
  let offset = start + 8;

  for (let i = 0; i < entryCount; i++) {
    if (offset + 8 > end) break;
    const keySize = view.getUint32(offset);
    if (keySize < 8 || offset + keySize > end) break;
    const valueLen = keySize - 8;
    const key = utf8Decoder.decode(new Uint8Array(view.buffer, view.byteOffset + offset + 8, valueLen));
    outKeys.push(key);
    offset += keySize;
  }
}

function readIlstDataText(view: DataView, start: number, end: number): string | null {
  let offset = start;
  while (offset + 8 <= end) {
    const header = readBoxHeader(view, offset, end);
    if (!header) break;
    if (header.type === 'data') {
      const payloadStart = offset + header.headerSize + 8; // 4-byte type indicator + 4-byte locale
      const payloadEnd = Math.min(offset + header.boxSize, end);
      if (payloadStart < payloadEnd) {
        return utf8Decoder.decode(
          new Uint8Array(view.buffer, view.byteOffset + payloadStart, payloadEnd - payloadStart),
        );
      }
    }
    offset += header.boxSize;
  }
  return null;
}

/**
 * Extracts EXIF and XMP metadata from AVIF/HEIF ISOBMFF images via top-level `meta` (`iinf` + `iloc`).
 */
export async function extractIsobmffImageMetadata(
  file: File,
  initialBuffer: ArrayBuffer,
): Promise<ExtractedMetadata | null> {
  const metaRange = await findTopLevelMetaBox(file, initialBuffer);
  if (!metaRange) return null;

  const metaBuffer =
    metaRange.contentEnd <= initialBuffer.byteLength
      ? initialBuffer.slice(metaRange.contentStart, metaRange.contentEnd)
      : await file.slice(metaRange.contentStart, metaRange.contentEnd).arrayBuffer();

  const metaView = new DataView(metaBuffer);
  // Top-level `meta` in AVIF/HEIF is a FullBox (4-byte version + flags).
  if (metaView.byteLength <= 4) return null;

  let exifItemId: number | null = null;
  let xmpItemId: number | null = null;
  let ilocRange: { start: number; end: number } | null = null;
  let idatFileOffset: number | null = null;

  let offset = 4;
  while (offset + 8 <= metaView.byteLength) {
    const header = readBoxHeader(metaView, offset);
    if (!header) break;
    const childStart = offset + header.headerSize;
    const childEnd = Math.min(offset + header.boxSize, metaView.byteLength);

    if (header.type === 'iinf') {
      const ids = parseIinf(metaView, childStart, childEnd);
      exifItemId = ids.exifItemId;
      xmpItemId = ids.xmpItemId;
    } else if (header.type === 'iloc') {
      ilocRange = { start: childStart, end: childEnd };
    } else if (header.type === 'idat') {
      idatFileOffset = metaRange.contentStart + childStart;
    }

    offset += header.boxSize;
  }

  if (!ilocRange || (exifItemId === null && xmpItemId === null)) {
    return null;
  }

  const targetIds = new Set<number>();
  if (exifItemId !== null) targetIds.add(exifItemId);
  if (xmpItemId !== null) targetIds.add(xmpItemId);
  const locations = parseIloc(metaView, ilocRange.start, ilocRange.end, targetIds);

  let exifMeta: ExtractedMetadata | null = null;
  if (exifItemId !== null) {
    const loc = locations.get(exifItemId);
    if (loc) {
      const itemBuffer = await readIlocItem(file, initialBuffer, loc, idatFileOffset);
      if (itemBuffer && itemBuffer.byteLength >= 12) {
        const itemView = new DataView(itemBuffer);
        const tiffHeaderOffset = itemView.getUint32(0);
        let tiffStart = 4 + tiffHeaderOffset;
        if (
          tiffHeaderOffset === 0 &&
          tiffStart + 6 <= itemView.byteLength &&
          itemView.getUint8(tiffStart) === 0x45 &&
          itemView.getUint8(tiffStart + 1) === 0x78 &&
          itemView.getUint8(tiffStart + 2) === 0x69 &&
          itemView.getUint8(tiffStart + 3) === 0x66 &&
          itemView.getUint8(tiffStart + 4) === 0x00 &&
          itemView.getUint8(tiffStart + 5) === 0x00
        ) {
          tiffStart += 6;
        }
        exifMeta = parseTiffExif(itemView, tiffStart);
      }
    }
  }

  let xmpMeta: ExtractedMetadata | null = null;
  if (xmpItemId !== null) {
    const loc = locations.get(xmpItemId);
    if (loc) {
      const itemBuffer = await readIlocItem(file, initialBuffer, loc, idatFileOffset);
      if (itemBuffer && itemBuffer.byteLength > 0) {
        xmpMeta = parseXmpMetadata(utf8Decoder.decode(new Uint8Array(itemBuffer)));
      }
    }
  }

  return mergeMetadata(exifMeta, xmpMeta);
}

async function findTopLevelMetaBox(
  file: File,
  initialBuffer: ArrayBuffer,
): Promise<{ contentStart: number; contentEnd: number } | null> {
  const view = new DataView(initialBuffer);
  let fileOffset = 0;

  while (fileOffset + 8 <= file.size) {
    let header: BoxHeader | null = null;
    if (fileOffset + 8 <= initialBuffer.byteLength) {
      header = readBoxHeader(view, fileOffset, initialBuffer.byteLength);
      const rawSize = view.getUint32(fileOffset);
      if ((rawSize === 0 || (rawSize === 1 && fileOffset + 16 > initialBuffer.byteLength)) && file.size > initialBuffer.byteLength) {
        const raw = await file.slice(fileOffset, Math.min(file.size, fileOffset + 16)).arrayBuffer();
        const hdrView = new DataView(raw);
        header = readBoxHeader(hdrView, 0, raw.byteLength);
        if (header && hdrView.getUint32(0) === 0) {
          header = { ...header, boxSize: file.size - fileOffset };
        }
      }
    } else {
      const raw = await file.slice(fileOffset, Math.min(file.size, fileOffset + 16)).arrayBuffer();
      const hdrView = new DataView(raw);
      header = readBoxHeader(hdrView, 0, raw.byteLength);
      if (header && hdrView.getUint32(0) === 0) {
        header = { ...header, boxSize: file.size - fileOffset };
      }
    }

    if (!header) return null;

    if (header.type === 'meta') {
      const contentStart = fileOffset + header.headerSize;
      const contentEnd = Math.min(fileOffset + header.boxSize, file.size);
      if (contentEnd - contentStart > MAX_ITEM_BYTES) return null;
      return { contentStart, contentEnd };
    }

    fileOffset += header.boxSize;
  }

  return null;
}

function readNullTerminatedAscii(view: DataView, start: number, end: number): { value: string; next: number } {
  let str = '';
  let i = start;
  while (i < end) {
    const ch = view.getUint8(i++);
    if (ch === 0) break;
    str += String.fromCharCode(ch);
  }
  return { value: str, next: i };
}

function parseIinf(
  view: DataView,
  start: number,
  end: number,
): { exifItemId: number | null; xmpItemId: number | null } {
  let exifItemId: number | null = null;
  let xmpItemId: number | null = null;
  if (start + 6 > end) return { exifItemId, xmpItemId };

  const version = view.getUint8(start);
  const countOffset = start + 4;
  const headerLen = version === 0 ? 6 : 8;
  if (countOffset + (version === 0 ? 2 : 4) > end) return { exifItemId, xmpItemId };
  const entryCount = version === 0 ? view.getUint16(countOffset) : view.getUint32(countOffset);

  let offset = start + headerLen;
  for (let i = 0; i < entryCount && offset + 8 <= end; i++) {
    const infe = readBoxHeader(view, offset, end);
    if (!infe) break;
    const itemStart = offset + infe.headerSize;
    const itemEnd = Math.min(offset + infe.boxSize, end);

    if (infe.type === 'infe' && itemStart + 8 <= itemEnd) {
      const infeVersion = view.getUint8(itemStart);
      if (infeVersion === 2 || infeVersion === 3) {
        const idLen = infeVersion === 2 ? 2 : 4;
        if (itemStart + 4 + idLen + 2 + 4 <= itemEnd) {
          const itemId =
            infeVersion === 2 ? view.getUint16(itemStart + 4) : view.getUint32(itemStart + 4);
          const itemType = readFourCC(view, itemStart + 4 + idLen + 2);
          if (itemType === 'Exif' && exifItemId === null) {
            exifItemId = itemId;
          } else if (itemType === 'mime' && xmpItemId === null) {
            const nameField = readNullTerminatedAscii(view, itemStart + 4 + idLen + 6, itemEnd);
            const contentType = readNullTerminatedAscii(view, nameField.next, itemEnd).value;
            if (contentType.toLowerCase().includes('application/rdf+xml')) {
              xmpItemId = itemId;
            }
          }
        }
      }
    }

    offset += infe.boxSize;
  }

  return { exifItemId, xmpItemId };
}

function readUIntN(view: DataView, offset: number, byteSize: number, limit: number): number | null {
  if (byteSize === 0) return 0;
  if (offset + byteSize > limit || offset + byteSize > view.byteLength) return null;
  if (byteSize === 4) return view.getUint32(offset);
  if (byteSize === 8) {
    const big = view.getBigUint64(offset);
    return big <= BigInt(Number.MAX_SAFE_INTEGER) ? Number(big) : null;
  }
  return null;
}

function parseIloc(
  view: DataView,
  start: number,
  end: number,
  targetIds: ReadonlySet<number>,
): Map<number, IlocEntry> {
  const result = new Map<number, IlocEntry>();
  if (start + 8 > end) return result;

  const version = view.getUint8(start);
  const sizes0 = view.getUint8(start + 4);
  const sizes1 = view.getUint8(start + 5);
  const offsetSize = (sizes0 >> 4) & 0x0f;
  const lengthSize = sizes0 & 0x0f;
  const baseOffsetSize = (sizes1 >> 4) & 0x0f;
  const indexSize = version === 1 || version === 2 ? sizes1 & 0x0f : 0;

  let offset = start + 6;
  const countSize = version < 2 ? 2 : 4;
  if (offset + countSize > end) return result;
  const itemCount = version < 2 ? view.getUint16(offset) : view.getUint32(offset);
  offset += countSize;

  for (let i = 0; i < itemCount && offset < end; i++) {
    const itemIdSize = version < 2 ? 2 : 4;
    if (offset + itemIdSize > end) break;
    const itemId = version < 2 ? view.getUint16(offset) : view.getUint32(offset);
    offset += itemIdSize;

    let constructionMethod = 0;
    if (version === 1 || version === 2) {
      if (offset + 2 > end) break;
      constructionMethod = view.getUint16(offset) & 0x0f;
      offset += 2;
    }

    // data_reference_index (2 bytes)
    if (offset + 2 > end) break;
    offset += 2;

    const baseOffset = readUIntN(view, offset, baseOffsetSize, end);
    if (baseOffset === null) break;
    offset += baseOffsetSize;

    if (offset + 2 > end) break;
    const extentCount = view.getUint16(offset);
    offset += 2;

    const extentSize = indexSize + offsetSize + lengthSize;
    if (offset + extentCount * extentSize > end) break;

    if (targetIds.has(itemId) && extentCount >= 1 && (constructionMethod === 0 || constructionMethod === 1)) {
      const extOffset = readUIntN(view, offset + indexSize, offsetSize, end);
      const extLength = readUIntN(view, offset + indexSize + offsetSize, lengthSize, end);
      if (extOffset !== null && extLength !== null && extLength > 0 && extLength <= MAX_ITEM_BYTES) {
        result.set(itemId, {
          constructionMethod,
          offset: baseOffset + extOffset,
          length: extLength,
        });
      }
    }

    offset += extentCount * extentSize;
  }

  return result;
}

async function readIlocItem(
  file: File,
  initialBuffer: ArrayBuffer,
  loc: IlocEntry,
  idatFileOffset: number | null,
): Promise<ArrayBuffer | null> {
  let fileOffset = loc.offset;
  if (loc.constructionMethod === 1) {
    if (idatFileOffset === null) return null;
    fileOffset = idatFileOffset + loc.offset;
  }

  const end = fileOffset + loc.length;
  if (fileOffset < 0 || end > file.size || loc.length > MAX_ITEM_BYTES) {
    return null;
  }

  if (end <= initialBuffer.byteLength) {
    return initialBuffer.slice(fileOffset, end);
  }
  return file.slice(fileOffset, end).arrayBuffer();
}
