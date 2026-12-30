import { extractMetadata } from './metadata-extractor';

describe('MetadataExtractor', () => {
  function createJpegWithExif(
    tiffPayloadBuilder: (view: DataView) => { byteLength: number },
  ): File {
    // APP1 Header: SOI (2) + APP1 Marker (2) + Length (2) + "Exif\0\0" (6) = 12 bytes
    const buffer = new ArrayBuffer(1024);
    const view = new DataView(buffer);

    // JPEG SOI marker
    view.setUint16(0, 0xffd8);
    // APP1 marker
    view.setUint16(2, 0xffe1);

    // EXIF header
    view.setUint8(6, 0x45); // 'E'
    view.setUint8(7, 0x78); // 'x'
    view.setUint8(8, 0x69); // 'i'
    view.setUint8(9, 0x66); // 'f'
    view.setUint8(10, 0x00);
    view.setUint8(11, 0x00);

    // Build TIFF payload starting at offset 12
    const tiffView = new DataView(buffer, 12);
    const { byteLength: tiffLength } = tiffPayloadBuilder(tiffView);

    // Set APP1 length: 2 (length field itself) + 6 (Exif\0\0) + tiffLength
    view.setUint16(4, 2 + 6 + tiffLength);

    return new File([buffer], 'test-image.jpg', { type: 'image/jpeg' });
  }

  it('should extract GPS coordinates and timestamp from JPEG EXIF (Little Endian)', async () => {
    const file = createJpegWithExif((view) => {
      // Little Endian: "II" (0x4949)
      view.setUint16(0, 0x4949);
      view.setUint16(2, 0x002a, true); // 42
      view.setUint32(4, 8, true); // Offset of IFD0 is 8 bytes from TIFF start

      // IFD0 at offset 8:
      // Number of entries: 2 (ExifSubIFD + GPSInfo)
      view.setUint16(8, 2, true);

      // Entry 1: ExifSubIFD tag (0x8769)
      view.setUint16(10, 0x8769, true); // Tag
      view.setUint16(12, 4, true); // Type: LONG
      view.setUint32(14, 1, true); // Count: 1
      view.setUint32(18, 50, true); // Offset to ExifSubIFD: 50

      // Entry 2: GPSInfo tag (0x8825)
      view.setUint16(22, 0x8825, true); // Tag
      view.setUint16(24, 4, true); // Type: LONG
      view.setUint32(26, 1, true); // Count: 1
      view.setUint32(30, 100, true); // Offset to GPS SubIFD: 100

      // ExifSubIFD at offset 50:
      // Number of entries: 1 (DateTimeOriginal 0x9003)
      view.setUint16(50, 1, true);
      view.setUint16(52, 0x9003, true); // Tag
      view.setUint16(54, 2, true); // Type: ASCII
      view.setUint32(56, 20, true); // Count: 20 bytes
      view.setUint32(60, 70, true); // Offset to string: 70

      // Date string at offset 70: "2024:06:15 14:30:00\0"
      const dateStr = '2024:06:15 14:30:00\0';
      for (let i = 0; i < dateStr.length; i++) {
        view.setUint8(70 + i, dateStr.charCodeAt(i));
      }

      // GPS SubIFD at offset 100:
      // Number of entries: 4 (GPSLatitudeRef, GPSLatitude, GPSLongitudeRef, GPSLongitude)
      view.setUint16(100, 4, true);

      // Entry 1: GPSLatitudeRef (0x0001), ASCII, Count 2, Value: 'N\0'
      view.setUint16(102, 0x0001, true);
      view.setUint16(104, 2, true); // ASCII
      view.setUint32(106, 2, true); // Count 2
      view.setUint8(110, 0x4e); // 'N'
      view.setUint8(111, 0x00);

      // Entry 2: GPSLatitude (0x0002), RATIONAL, Count 3, Offset: 160
      view.setUint16(114, 0x0002, true);
      view.setUint16(116, 5, true); // RATIONAL
      view.setUint32(118, 3, true); // Count 3
      view.setUint32(122, 160, true); // Offset 160

      // Entry 3: GPSLongitudeRef (0x0003), ASCII, Count 2, Value: 'E\0'
      view.setUint16(126, 0x0003, true);
      view.setUint16(128, 2, true);
      view.setUint32(130, 2, true);
      view.setUint8(134, 0x45); // 'E'
      view.setUint8(135, 0x00);

      // Entry 4: GPSLongitude (0x0004), RATIONAL, Count 3, Offset: 184
      view.setUint16(138, 0x0004, true);
      view.setUint16(140, 5, true);
      view.setUint32(142, 3, true);
      view.setUint32(146, 184, true);

      // Latitude rationals at offset 160: 48 deg, 8 min, 13.7544 sec (48 + 8/60 + 13.7544/3600 = 48.137154)
      // Deg: 48 / 1
      view.setUint32(160, 48, true);
      view.setUint32(164, 1, true);
      // Min: 8 / 1
      view.setUint32(168, 8, true);
      view.setUint32(172, 1, true);
      // Sec: 137544 / 10000 = 13.7544
      view.setUint32(176, 137544, true);
      view.setUint32(180, 10000, true);

      // Longitude rationals at offset 184: 11 deg, 34 min, 34.0464 sec (11 + 34/60 + 34.0464/3600 = 11.576124)
      // Deg: 11 / 1
      view.setUint32(184, 11, true);
      view.setUint32(188, 1, true);
      // Min: 34 / 1
      view.setUint32(192, 34, true);
      view.setUint32(196, 1, true);
      // Sec: 340464 / 10000
      view.setUint32(200, 340464, true);
      view.setUint32(204, 10000, true);

      return { byteLength: 220 };
    });

    const result = await extractMetadata(file);
    expect(result).not.toBeNull();
    expect(result?.timestamp).toBeDefined();
    expect(result?.timestamp?.getFullYear()).toBe(2024);
    expect(result?.timestamp?.getMonth()).toBe(5); // June (0-indexed)
    expect(result?.coordinates).toBeDefined();
    expect(result?.coordinates?.latitude).toBeCloseTo(48.137154, 5);
    expect(result?.coordinates?.longitude).toBeCloseTo(11.576124, 5);
  });

  it('should handle South and West coordinates correctly with negative values', async () => {
    const file = createJpegWithExif((view) => {
      view.setUint16(0, 0x4949);
      view.setUint16(2, 0x002a, true);
      view.setUint32(4, 8, true);

      view.setUint16(8, 1, true); // 1 entry: GPSInfo
      view.setUint16(10, 0x8825, true);
      view.setUint16(12, 4, true);
      view.setUint32(14, 1, true);
      view.setUint32(18, 30, true); // Offset 30

      // GPS SubIFD at offset 30
      view.setUint16(30, 4, true);

      // Lat Ref: 'S'
      view.setUint16(32, 0x0001, true);
      view.setUint16(34, 2, true);
      view.setUint32(36, 2, true);
      view.setUint8(40, 0x53); // 'S'
      view.setUint8(41, 0x00);

      // Lat value at 90: 33 deg 51 min 54 sec (-33.865)
      view.setUint16(44, 0x0002, true);
      view.setUint16(46, 5, true);
      view.setUint32(48, 3, true);
      view.setUint32(52, 90, true);

      // Lng Ref: 'W'
      view.setUint16(56, 0x0003, true);
      view.setUint16(58, 2, true);
      view.setUint32(60, 2, true);
      view.setUint8(64, 0x57); // 'W'
      view.setUint8(65, 0x00);

      // Lng value at 114: 70 deg 40 min 12 sec (-70.67)
      view.setUint16(68, 0x0004, true);
      view.setUint16(70, 5, true);
      view.setUint32(72, 3, true);
      view.setUint32(76, 114, true);

      // Lat values: 33/1, 51/1, 54/1
      view.setUint32(90, 33, true);
      view.setUint32(94, 1, true);
      view.setUint32(98, 51, true);
      view.setUint32(102, 1, true);
      view.setUint32(106, 54, true);
      view.setUint32(110, 1, true);

      // Lng values: 70/1, 40/1, 12/1
      view.setUint32(114, 70, true);
      view.setUint32(118, 1, true);
      view.setUint32(122, 40, true);
      view.setUint32(126, 1, true);
      view.setUint32(130, 12, true);
      view.setUint32(134, 1, true);

      return { byteLength: 150 };
    });

    const result = await extractMetadata(file);
    expect(result?.coordinates).toBeDefined();
    expect(result?.coordinates?.latitude).toBeCloseTo(-33.865, 3);
    expect(result?.coordinates?.longitude).toBeCloseTo(-70.67, 2);
  });

  it('should return null coordinates if out of bounds', async () => {
    const file = createJpegWithExif((view) => {
      view.setUint16(0, 0x4949);
      view.setUint16(2, 0x002a, true);
      view.setUint32(4, 8, true);

      view.setUint16(8, 1, true);
      view.setUint16(10, 0x8825, true);
      view.setUint16(12, 4, true);
      view.setUint32(14, 1, true);
      view.setUint32(18, 30, true);

      view.setUint16(30, 4, true);

      view.setUint16(32, 0x0001, true);
      view.setUint16(34, 2, true);
      view.setUint32(36, 2, true);
      view.setUint8(40, 0x4e); // 'N'

      // Invalid latitude: 120 degrees (> 90)
      view.setUint16(44, 0x0002, true);
      view.setUint16(46, 5, true);
      view.setUint32(48, 3, true);
      view.setUint32(52, 90, true);

      view.setUint16(56, 0x0003, true);
      view.setUint16(58, 2, true);
      view.setUint32(60, 2, true);
      view.setUint8(64, 0x45); // 'E'

      view.setUint16(68, 0x0004, true);
      view.setUint16(70, 5, true);
      view.setUint32(72, 3, true);
      view.setUint32(76, 114, true);

      view.setUint32(90, 120, true);
      view.setUint32(94, 1, true);
      view.setUint32(98, 0, true);
      view.setUint32(102, 1, true);
      view.setUint32(106, 0, true);
      view.setUint32(110, 1, true);

      view.setUint32(114, 10, true);
      view.setUint32(118, 1, true);
      view.setUint32(122, 0, true);
      view.setUint32(126, 1, true);
      view.setUint32(130, 0, true);
      view.setUint32(134, 1, true);

      return { byteLength: 150 };
    });

    const result = await extractMetadata(file);
    expect(result?.coordinates).toBeUndefined();
  });

  function createJpegWithExifDate(dateStr: string): File {
    return createJpegWithExif((view) => {
      view.setUint16(0, 0x4949);
      view.setUint16(2, 0x002a, true);
      view.setUint32(4, 8, true);

      view.setUint16(8, 1, true);
      view.setUint16(10, 0x8769, true);
      view.setUint16(12, 4, true);
      view.setUint32(14, 1, true);
      view.setUint32(18, 30, true);

      view.setUint16(30, 1, true);
      view.setUint16(32, 0x9003, true);
      view.setUint16(34, 2, true);
      view.setUint32(36, dateStr.length + 1, true);
      view.setUint32(40, 50, true);

      for (let i = 0; i < dateStr.length; i++) {
        view.setUint8(50 + i, dateStr.charCodeAt(i));
      }
      view.setUint8(50 + dateStr.length, 0);

      return { byteLength: 50 + dateStr.length + 1 };
    });
  }

  it('should return no timestamp for zeroed EXIF date "0000:00:00 00:00:00"', async () => {
    const file = createJpegWithExifDate('0000:00:00 00:00:00');
    const result = await extractMetadata(file);
    expect(result?.timestamp).toBeUndefined();
  });

  it('should return no timestamp for calendar-invalid EXIF date "2024:02:31 12:00:00"', async () => {
    const file = createJpegWithExifDate('2024:02:31 12:00:00');
    const result = await extractMetadata(file);
    expect(result?.timestamp).toBeUndefined();
  });

  it('should return no coordinates when GPS rational denominators are zero (0/0)', async () => {
    const file = createJpegWithExif((view) => {
      view.setUint16(0, 0x4949);
      view.setUint16(2, 0x002a, true);
      view.setUint32(4, 8, true);

      view.setUint16(8, 1, true);
      view.setUint16(10, 0x8825, true);
      view.setUint16(12, 4, true);
      view.setUint32(14, 1, true);
      view.setUint32(18, 30, true);

      view.setUint16(30, 4, true);

      view.setUint16(32, 0x0001, true);
      view.setUint16(34, 2, true);
      view.setUint32(36, 2, true);
      view.setUint8(40, 0x4e); // 'N'

      view.setUint16(44, 0x0002, true);
      view.setUint16(46, 5, true);
      view.setUint32(48, 3, true);
      view.setUint32(52, 90, true);

      view.setUint16(56, 0x0003, true);
      view.setUint16(58, 2, true);
      view.setUint32(60, 2, true);
      view.setUint8(64, 0x45); // 'E'

      view.setUint16(68, 0x0004, true);
      view.setUint16(70, 5, true);
      view.setUint32(72, 3, true);
      view.setUint32(76, 114, true);

      // 0/0 rationals for latitude and longitude
      for (let offset = 90; offset < 138; offset += 4) {
        view.setUint32(offset, 0, true);
      }

      return { byteLength: 150 };
    });

    const result = await extractMetadata(file);
    expect(result?.coordinates).toBeUndefined();
  });

  function writeBoxType(view: DataView, offset: number, type: string): void {
    for (let i = 0; i < 4; i++) {
      view.setUint8(offset + i, type.charCodeAt(i));
    }
  }

  it('should return null when MP4 mvhd has size === 1 and truncated 64-bit size header', async () => {
    // moov box (32 bytes): 8-byte header + mvhd box (size=1, truncated to 12 bytes < 16)
    const buffer = new ArrayBuffer(20);
    const view = new DataView(buffer);
    view.setUint32(0, 20);
    writeBoxType(view, 4, 'moov');
    view.setUint32(8, 1);
    writeBoxType(view, 12, 'mvhd');

    const file = new File([buffer], 'truncated.mp4', { type: 'video/mp4' });
    const result = await extractMetadata(file);
    expect(result).toBeNull();
  });

  it('should extract MP4 timestamp when mvhd has size === 0 extending to EOF', async () => {
    // moov box (size=0 -> EOF) containing mvhd box (size=0 -> EOF)
    const buffer = new ArrayBuffer(32);
    const view = new DataView(buffer);
    view.setUint32(0, 0);
    writeBoxType(view, 4, 'moov');

    view.setUint32(8, 0);
    writeBoxType(view, 12, 'mvhd');
    // mvhd payload at offset 16: version 0, flags 0, creation_time at offset 20
    const creationTime1975 = 2082844800 + 157766400; // 1975-01-01T00:00:00Z
    view.setUint8(16, 0);
    view.setUint32(20, creationTime1975);

    const file = new File([buffer], 'eof-box.mp4', { type: 'video/mp4' });
    const result = await extractMetadata(file);
    expect(result?.timestamp).toBeDefined();
    expect(result?.timestamp?.getUTCFullYear()).toBe(1975);
  });

  // --- Helpers for extended container & edge-case tests ---

  function buildTiffBuffer(
    builder: (view: DataView) => number,
    totalSize = 512,
  ): Uint8Array {
    const buffer = new ArrayBuffer(totalSize);
    const view = new DataView(buffer);
    const used = builder(view);
    return new Uint8Array(buffer, 0, used);
  }

  function writeAscii(view: DataView, offset: number, text: string): void {
    for (let i = 0; i < text.length; i++) {
      view.setUint8(offset + i, text.charCodeAt(i));
    }
  }

  function buildAsciiEntry(
    view: DataView,
    entryOffset: number,
    tag: number,
    value: string,
    dataOffset: number,
  ): number {
    const bytes = value.length + 1;
    view.setUint16(entryOffset, tag, true);
    view.setUint16(entryOffset + 2, 2, true); // ASCII
    view.setUint32(entryOffset + 4, bytes, true);
    if (bytes <= 4) {
      writeAscii(view, entryOffset + 8, value);
      view.setUint8(entryOffset + 8 + value.length, 0);
      return dataOffset;
    }
    view.setUint32(entryOffset + 8, dataOffset, true);
    writeAscii(view, dataOffset, value);
    view.setUint8(dataOffset + value.length, 0);
    return dataOffset + bytes;
  }

  function buildTiffWithExifAndGps(options: {
    exifTags?: { tag: number; value: string }[];
    gps?: {
      latRef?: string;
      lngRef?: string;
      latType?: number;
      lngType?: number;
      latRationals?: [number, number][];
      lngRationals?: [number, number][];
      gpsDateStamp?: string;
      gpsTimeRationals?: [number, number][];
    };
  }): Uint8Array {
    return buildTiffBuffer((view) => {
      const exifTags = options.exifTags ?? [];
      const gps = options.gps;
      const ifd0Count = (exifTags.length > 0 ? 1 : 0) + (gps ? 1 : 0);

      view.setUint16(0, 0x4949); // Little Endian
      view.setUint16(2, 0x002a, true);
      view.setUint32(4, 8, true);

      view.setUint16(8, ifd0Count, true);
      let ifd0Entry = 10;
      let cursor = 10 + ifd0Count * 12 + 4;

      if (exifTags.length > 0) {
        const exifIfdOffset = cursor;
        view.setUint16(ifd0Entry, 0x8769, true);
        view.setUint16(ifd0Entry + 2, 4, true);
        view.setUint32(ifd0Entry + 4, 1, true);
        view.setUint32(ifd0Entry + 8, exifIfdOffset, true);
        ifd0Entry += 12;

        view.setUint16(exifIfdOffset, exifTags.length, true);
        let entry = exifIfdOffset + 2;
        cursor = exifIfdOffset + 2 + exifTags.length * 12 + 4;
        for (const item of exifTags) {
          cursor = buildAsciiEntry(view, entry, item.tag, item.value, cursor);
          entry += 12;
        }
      }

      if (gps) {
        const gpsIfdOffset = cursor;
        view.setUint16(ifd0Entry, 0x8825, true);
        view.setUint16(ifd0Entry + 2, 4, true);
        view.setUint32(ifd0Entry + 4, 1, true);
        view.setUint32(ifd0Entry + 8, gpsIfdOffset, true);

        const count =
          (gps.latRef ? 1 : 0) +
          (gps.latRationals ? 1 : 0) +
          (gps.lngRef ? 1 : 0) +
          (gps.lngRationals ? 1 : 0) +
          (gps.gpsDateStamp ? 1 : 0) +
          (gps.gpsTimeRationals ? 1 : 0);

        view.setUint16(gpsIfdOffset, count, true);
        let entry = gpsIfdOffset + 2;
        cursor = gpsIfdOffset + 2 + count * 12 + 4;

        const writeRationalsEntry = (tag: number, pairs: [number, number][], type = 5) => {
          view.setUint16(entry, tag, true);
          view.setUint16(entry + 2, type, true);
          view.setUint32(entry + 4, pairs.length, true);
          view.setUint32(entry + 8, cursor, true);
          for (const [num, den] of pairs) {
            if (type === 10) {
              view.setInt32(cursor, num, true);
              view.setInt32(cursor + 4, den, true);
            } else {
              view.setUint32(cursor, num, true);
              view.setUint32(cursor + 4, den, true);
            }
            cursor += 8;
          }
          entry += 12;
        };

        if (gps.latRef) {
          cursor = buildAsciiEntry(view, entry, 0x0001, gps.latRef, cursor);
          entry += 12;
        }
        if (gps.latRationals) {
          writeRationalsEntry(0x0002, gps.latRationals, gps.latType ?? 5);
        }
        if (gps.lngRef) {
          cursor = buildAsciiEntry(view, entry, 0x0003, gps.lngRef, cursor);
          entry += 12;
        }
        if (gps.lngRationals) {
          writeRationalsEntry(0x0004, gps.lngRationals, gps.lngType ?? 5);
        }
        if (gps.gpsTimeRationals) {
          writeRationalsEntry(0x0007, gps.gpsTimeRationals, 5);
        }
        if (gps.gpsDateStamp) {
          cursor = buildAsciiEntry(view, entry, 0x001d, gps.gpsDateStamp, cursor);
        }
      }

      return cursor;
    });
  }

  function makeApp1Segment(prefix: Uint8Array, payload: Uint8Array): Uint8Array {
    const segLen = 2 + prefix.length + payload.length;
    const out = new Uint8Array(2 + segLen);
    out[0] = 0xff;
    out[1] = 0xe1;
    out[2] = (segLen >> 8) & 0xff;
    out[3] = segLen & 0xff;
    out.set(prefix, 4);
    out.set(payload, 4 + prefix.length);
    return out;
  }

  function concatBytes(parts: readonly Uint8Array[]): Uint8Array<ArrayBuffer> {
    const total = parts.reduce((sum, p) => sum + p.length, 0);
    const out = new Uint8Array(new ArrayBuffer(total));
    let offset = 0;
    for (const part of parts) {
      out.set(part, offset);
      offset += part.length;
    }
    return out;
  }

  function makePaddingApp2(payloadBytes: number): Uint8Array {
    const segLen = 2 + payloadBytes;
    const out = new Uint8Array(2 + segLen);
    out[0] = 0xff;
    out[1] = 0xe2;
    out[2] = (segLen >> 8) & 0xff;
    out[3] = segLen & 0xff;
    return out;
  }

  const EXIF_PREFIX = new Uint8Array([0x45, 0x78, 0x69, 0x66, 0x00, 0x00]);
  const XMP_PREFIX = new TextEncoder().encode('http://ns.adobe.com/xap/1.0/\0');
  const JPEG_SOI = new Uint8Array([0xff, 0xd8]);
  const JPEG_EOI = new Uint8Array([0xff, 0xd9]);

  function makeChunk(type: string, payload: Uint8Array): Uint8Array {
    const out = new Uint8Array(8 + payload.length + 4);
    const view = new DataView(out.buffer);
    view.setUint32(0, payload.length);
    writeAscii(view, 4, type);
    out.set(payload, 8);
    return out;
  }

  function makeRiffChunk(type: string, payload: Uint8Array): Uint8Array {
    const pad = payload.length & 1;
    const out = new Uint8Array(8 + payload.length + pad);
    const view = new DataView(out.buffer);
    writeAscii(view, 0, type);
    view.setUint32(4, payload.length, true);
    out.set(payload, 8);
    return out;
  }

  function makeMp4Box(type: string, payload: Uint8Array): Uint8Array<ArrayBuffer> {
    const out = new Uint8Array(new ArrayBuffer(8 + payload.length));
    const view = new DataView(out.buffer);
    view.setUint32(0, out.length);
    writeAscii(view, 4, type);
    out.set(payload, 8);
    return out;
  }

  it('should extract EXIF located past 128 KB and past the initial 512 KB slice', async () => {
    const tiff = buildTiffWithExifAndGps({
      exifTags: [{ tag: 0x9003, value: '2024:09:10 11:12:13' }],
      gps: {
        latRef: 'N',
        latRationals: [[49, 1], [36, 1], [42, 1]],
        lngRef: 'E',
        lngRationals: [[6, 1], [7, 1], [55, 1]],
      },
    });
    const padding = concatBytes(Array.from({ length: 10 }, () => makePaddingApp2(60_000))); // ~600 KB
    const jpeg = concatBytes([JPEG_SOI, padding, makeApp1Segment(EXIF_PREFIX, tiff), JPEG_EOI]);
    const file = new File([jpeg], 'ultra-hdr.jpg', { type: 'image/jpeg' });

    const result = await extractMetadata(file);
    expect(result?.timestamp?.getFullYear()).toBe(2024);
    expect(result?.timestamp?.getMonth()).toBe(8);
    expect(result?.coordinates?.latitude).toBeCloseTo(49.611667, 5);
    expect(result?.coordinates?.longitude).toBeCloseTo(6.131944, 5);
  });

  it('should parse OffsetTimeOriginal (+02:00 and -05:00) and SubSecTimeOriginal', async () => {
    const tiffPlus = buildTiffWithExifAndGps({
      exifTags: [
        { tag: 0x9003, value: '2024:06:15 14:30:00' },
        { tag: 0x9011, value: '+02:00' },
        { tag: 0x9291, value: '456' },
      ],
    });
    const resPlus = await extractMetadata(
      new File([concatBytes([JPEG_SOI, makeApp1Segment(EXIF_PREFIX, tiffPlus), JPEG_EOI])], 'a.jpg', {
        type: 'image/jpeg',
      }),
    );
    expect(resPlus?.timestamp?.toISOString()).toBe('2024-06-15T12:30:00.456Z');

    const tiffMinus = buildTiffWithExifAndGps({
      exifTags: [
        { tag: 0x9003, value: '2024:06:15 14:30:00' },
        { tag: 0x9011, value: '-05:00' },
        { tag: 0x9291, value: '5' },
      ],
    });
    const resMinus = await extractMetadata(
      new File([concatBytes([JPEG_SOI, makeApp1Segment(EXIF_PREFIX, tiffMinus), JPEG_EOI])], 'b.jpg', {
        type: 'image/jpeg',
      }),
    );
    expect(resMinus?.timestamp?.toISOString()).toBe('2024-06-15T19:30:00.500Z');
  });

  it('should fall back to GPSDateStamp + GPSTimeStamp as UTC when DateTimeOriginal is absent', async () => {
    const tiff = buildTiffWithExifAndGps({
      gps: {
        latRef: 'N',
        latRationals: [[48, 1], [8, 1], [0, 1]],
        lngRef: 'E',
        lngRationals: [[11, 1], [34, 1], [0, 1]],
        gpsDateStamp: '2024:07:04',
        gpsTimeRationals: [[9, 1], [15, 1], [305, 10]],
      },
    });
    const file = new File([concatBytes([JPEG_SOI, makeApp1Segment(EXIF_PREFIX, tiff), JPEG_EOI])], 'gps-time.jpg', {
      type: 'image/jpeg',
    });

    const result = await extractMetadata(file);
    expect(result?.timestamp?.toISOString()).toBe('2024-07-04T09:15:30.500Z');
  });

  it('should handle SRATIONAL negative coords, trailing 0/0 seconds, 1-element decimal degrees, and reject (0,0)', async () => {
    const srat = buildTiffWithExifAndGps({
      gps: {
        latType: 10,
        lngType: 10,
        latRationals: [[-33, 1], [51, 1], [54, 1]],
        lngRationals: [[-70, 1], [40, 1], [12, 1]],
      },
    });
    const sratRes = await extractMetadata(
      new File([concatBytes([JPEG_SOI, makeApp1Segment(EXIF_PREFIX, srat), JPEG_EOI])], 'srat.jpg', {
        type: 'image/jpeg',
      }),
    );
    expect(sratRes?.coordinates?.latitude).toBeCloseTo(-33.865, 5);
    expect(sratRes?.coordinates?.longitude).toBeCloseTo(-70.67, 5);

    const trailingZero = buildTiffWithExifAndGps({
      gps: {
        latRef: 'N',
        latRationals: [[48, 1], [30, 1], [0, 0]],
        lngRef: 'E',
        lngRationals: [[11, 1], [15, 1], [0, 0]],
      },
    });
    const tzRes = await extractMetadata(
      new File([concatBytes([JPEG_SOI, makeApp1Segment(EXIF_PREFIX, trailingZero), JPEG_EOI])], 'tz.jpg', {
        type: 'image/jpeg',
      }),
    );
    expect(tzRes?.coordinates?.latitude).toBeCloseTo(48.5, 5);
    expect(tzRes?.coordinates?.longitude).toBeCloseTo(11.25, 5);

    const singleElem = buildTiffWithExifAndGps({
      gps: {
        latRef: 'N',
        latRationals: [[49611667, 1000000]],
        lngRef: 'E',
        lngRationals: [[6131944, 1000000]],
      },
    });
    const singleRes = await extractMetadata(
      new File([concatBytes([JPEG_SOI, makeApp1Segment(EXIF_PREFIX, singleElem), JPEG_EOI])], 'single.jpg', {
        type: 'image/jpeg',
      }),
    );
    expect(singleRes?.coordinates?.latitude).toBeCloseTo(49.611667, 5);
    expect(singleRes?.coordinates?.longitude).toBeCloseTo(6.131944, 5);

    const nullIsland = buildTiffWithExifAndGps({
      gps: {
        latRef: 'N',
        latRationals: [[0, 1], [0, 1], [0, 1]],
        lngRef: 'E',
        lngRationals: [[0, 1], [0, 1], [0, 1]],
      },
    });
    const nullRes = await extractMetadata(
      new File([concatBytes([JPEG_SOI, makeApp1Segment(EXIF_PREFIX, nullIsland), JPEG_EOI])], 'null.jpg', {
        type: 'image/jpeg',
      }),
    );
    expect(nullRes).toBeNull();
  });

  it('should parse XMP APP1 GPS/timestamp and merge XMP GPS with EXIF timestamp', async () => {
    const xmp = new TextEncoder().encode(
      `<x:xmpmeta><rdf:Description exif:GPSLatitude="49,36.7000N" exif:GPSLongitude="6,7.9167E" xmp:CreateDate="2024-05-01T08:15:00Z" /></x:xmpmeta>`,
    );
    const xmpOnlyFile = new File(
      [concatBytes([JPEG_SOI, makeApp1Segment(XMP_PREFIX, xmp), JPEG_EOI])],
      'xmp.jpg',
      { type: 'image/jpeg' },
    );
    const xmpRes = await extractMetadata(xmpOnlyFile);
    expect(xmpRes?.timestamp?.toISOString()).toBe('2024-05-01T08:15:00.000Z');
    expect(xmpRes?.coordinates?.latitude).toBeCloseTo(49.611667, 4);
    expect(xmpRes?.coordinates?.longitude).toBeCloseTo(6.131945, 4);

    const exifTimestampOnly = buildTiffWithExifAndGps({
      exifTags: [
        { tag: 0x9003, value: '2024:05:02 10:00:00' },
        { tag: 0x9011, value: 'Z' },
      ],
    });
    const mergedFile = new File(
      [
        concatBytes([
          JPEG_SOI,
          makeApp1Segment(EXIF_PREFIX, exifTimestampOnly),
          makeApp1Segment(XMP_PREFIX, xmp),
          JPEG_EOI,
        ]),
      ],
      'merged.jpg',
      { type: 'image/jpeg' },
    );
    const mergedRes = await extractMetadata(mergedFile);
    expect(mergedRes?.timestamp?.toISOString()).toBe('2024-05-02T10:00:00.000Z');
    expect(mergedRes?.coordinates?.latitude).toBeCloseTo(49.611667, 4);
  });

  it('should extract WebP EXIF/XMP chunks and detect WebP misnamed as .jpg', async () => {
    const tiff = buildTiffWithExifAndGps({
      exifTags: [
        { tag: 0x9003, value: '2024:08:20 16:45:00' },
        { tag: 0x9011, value: 'Z' },
      ],
      gps: {
        latRef: 'N',
        latRationals: [[48, 1], [8, 1], [13, 1]],
        lngRef: 'E',
        lngRationals: [[11, 1], [34, 1], [34, 1]],
      },
    });
    const buildWebp = (exifPayload: Uint8Array, xmpText?: string): Uint8Array<ArrayBuffer> => {
      const chunks: Uint8Array[] = [makeRiffChunk('EXIF', exifPayload)];
      if (xmpText) {
        chunks.push(makeRiffChunk('XMP ', new TextEncoder().encode(xmpText)));
      }
      const body = concatBytes([new TextEncoder().encode('WEBP'), ...chunks]);
      const header = new Uint8Array(8);
      const hv = new DataView(header.buffer);
      writeAscii(hv, 0, 'RIFF');
      hv.setUint32(4, body.length, true);
      return concatBytes([header, body]);
    };

    const rawRes = await extractMetadata(new File([buildWebp(tiff)], 'photo.webp', { type: 'image/webp' }));
    expect(rawRes?.timestamp?.toISOString()).toBe('2024-08-20T16:45:00.000Z');
    expect(rawRes?.coordinates?.latitude).toBeCloseTo(48.136944, 5);

    const misnamedRes = await extractMetadata(
      new File([buildWebp(concatBytes([EXIF_PREFIX, tiff]))], 'photo.jpg', { type: 'image/jpeg' }),
    );
    expect(misnamedRes?.coordinates?.longitude).toBeCloseTo(11.576111, 5);

    const xmpWebp = new File(
      [
        concatBytes([
          (() => {
            const body = concatBytes([
              new TextEncoder().encode('WEBP'),
              makeRiffChunk(
                'XMP ',
                new TextEncoder().encode(
                  '<rdf:Description exif:GPSLatitude="48,8.0N" exif:GPSLongitude="11,34.0E" xmp:CreateDate="2024-08-21T09:00:00Z" />',
                ),
              ),
            ]);
            const header = new Uint8Array(8);
            const hv = new DataView(header.buffer);
            writeAscii(hv, 0, 'RIFF');
            hv.setUint32(4, body.length, true);
            return concatBytes([header, body]);
          })(),
        ]),
      ],
      'xmp.webp',
      { type: 'image/webp' },
    );
    const xmpWebpRes = await extractMetadata(xmpWebp);
    expect(xmpWebpRes?.timestamp?.toISOString()).toBe('2024-08-21T09:00:00.000Z');
    expect(xmpWebpRes?.coordinates?.latitude).toBeCloseTo(48.133333, 5);
  });

  it('should extract PNG eXIf, iTXt XMP, and tEXt Creation Time chunks', async () => {
    const pngSig = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
    const tiff = buildTiffWithExifAndGps({
      exifTags: [{ tag: 0x9003, value: '2024:03:10 12:00:00' }, { tag: 0x9011, value: 'Z' }],
      gps: {
        latRef: 'N',
        latRationals: [[52, 1], [31, 1], [0, 1]],
        lngRef: 'E',
        lngRationals: [[13, 1], [24, 1], [0, 1]],
      },
    });
    const pngExif = new File(
      [concatBytes([pngSig, makeChunk('eXIf', tiff), makeChunk('IEND', new Uint8Array())])],
      'photo.png',
      { type: 'image/png' },
    );
    const exifRes = await extractMetadata(pngExif);
    expect(exifRes?.timestamp?.toISOString()).toBe('2024-03-10T12:00:00.000Z');
    expect(exifRes?.coordinates?.latitude).toBeCloseTo(52.516667, 5);

    const enc = new TextEncoder();
    const itxtPayload = concatBytes([
      enc.encode('XML:com.adobe.xmp\0'),
      new Uint8Array([0, 0, 0, 0]),
      enc.encode('<rdf:Description exif:GPSLatitude="52,31.0N" exif:GPSLongitude="13,24.0E" />'),
    ]);
    const textPayload = enc.encode('Creation Time\0Mon, 15 Jun 2024 14:30:00 GMT');
    const pngText = new File(
      [
        concatBytes([
          pngSig,
          makeChunk('iTXt', itxtPayload),
          makeChunk('tEXt', textPayload),
          makeChunk('IEND', new Uint8Array()),
        ]),
      ],
      'text.png',
      { type: 'image/png' },
    );
    const textRes = await extractMetadata(pngText);
    expect(textRes?.timestamp?.toISOString()).toBe('2024-06-15T14:30:00.000Z');
    expect(textRes?.coordinates?.longitude).toBeCloseTo(13.4, 5);
  });

  it('should extract EXIF GPS and timestamp from AVIF iinf/iloc Exif item', async () => {
    const tiff = buildTiffWithExifAndGps({
      exifTags: [{ tag: 0x9003, value: '2024:11:05 08:30:00' }, { tag: 0x9011, value: 'Z' }],
      gps: {
        latRef: 'N',
        latRationals: [[48, 1], [51, 1], [24, 1]],
        lngRef: 'E',
        lngRationals: [[2, 1], [21, 1], [7, 1]],
      },
    });
    const exifItem = concatBytes([new Uint8Array([0, 0, 0, 0]), tiff]); // 4-byte exif_tiff_header_offset = 0

    // ftyp box: "avif" major brand
    const ftyp = makeMp4Box('ftyp', new TextEncoder().encode('avif\0\0\0\0avifmif1'));

    // infe v2 entry: item_id=1, protection=0, item_type='Exif', name='\0'
    const infePayload = new Uint8Array(13);
    const infeView = new DataView(infePayload.buffer);
    infePayload[0] = 2;
    infeView.setUint16(4, 1);
    writeAscii(infeView, 8, 'Exif');
    const iinfPayload = concatBytes([new Uint8Array([0, 0, 0, 0, 0, 1]), makeMp4Box('infe', infePayload)]);
    const iinfBox = makeMp4Box('iinf', iinfPayload);

    // iloc v0: offsetSize=4, lengthSize=4, baseOffsetSize=0; item_id=1 -> patch offset after header sizes known
    const ilocPayload = new Uint8Array(22);
    const ilocView = new DataView(ilocPayload.buffer);
    ilocPayload[0] = 0;
    ilocPayload[4] = 0x44;
    ilocPayload[5] = 0x00;
    ilocView.setUint16(6, 1); // item_count
    ilocView.setUint16(8, 1); // item_id
    ilocView.setUint16(10, 0); // data_reference_index
    ilocView.setUint16(12, 1); // extent_count
    const ilocBox = makeMp4Box('iloc', ilocPayload);

    const metaPayload = concatBytes([new Uint8Array([0, 0, 0, 0]), iinfBox, ilocBox]);
    const metaBox = makeMp4Box('meta', metaPayload);
    const exifOffsetInFile = ftyp.length + metaBox.length;

    const finalIlocView = new DataView(metaBox.buffer, 8 + 4 + iinfBox.length + 8);
    finalIlocView.setUint32(14, exifOffsetInFile);
    finalIlocView.setUint32(18, exifItem.length);

    const avif = concatBytes([ftyp, metaBox, exifItem]);
    const result = await extractMetadata(new File([avif], 'photo.avif', { type: 'image/avif' }));
    expect(result?.timestamp?.toISOString()).toBe('2024-11-05T08:30:00.000Z');
    expect(result?.coordinates?.latitude).toBeCloseTo(48.856667, 5);
    expect(result?.coordinates?.longitude).toBeCloseTo(2.351944, 5);
  });

  it('should extract MP4/MOV ISO 6709 GPS from udta ©xyz and QuickTime meta keys/ilst', async () => {
    const enc = new TextEncoder();
    const xyzText = enc.encode('+48.1371+011.5761+520.00/');
    const xyzPayload = new Uint8Array(4 + xyzText.length);
    new DataView(xyzPayload.buffer).setUint16(0, xyzText.length);
    xyzPayload.set(xyzText, 4);
    const moovUdta = makeMp4Box('moov', makeMp4Box('udta', makeMp4Box('\u00a9xyz', xyzPayload)));

    const udtaRes = await extractMetadata(new File([moovUdta], 'video.mp4', { type: 'video/mp4' }));
    expect(udtaRes?.coordinates?.latitude).toBeCloseTo(48.1371, 4);
    expect(udtaRes?.coordinates?.longitude).toBeCloseTo(11.5761, 4);

    // QuickTime moov -> meta (non-FullBox) -> keys/ilst
    const key1 = 'com.apple.quicktime.location.ISO6709';
    const key2 = 'com.apple.quicktime.creationdate';
    const makeKeyEntry = (name: string) => {
      const b = enc.encode(name);
      const out = new Uint8Array(8 + b.length);
      const v = new DataView(out.buffer);
      v.setUint32(0, out.length);
      writeAscii(v, 4, 'mdta');
      out.set(b, 8);
      return out;
    };
    const keysHeader = new Uint8Array(8);
    new DataView(keysHeader.buffer).setUint32(4, 2);
    const keysBox = makeMp4Box('keys', concatBytes([keysHeader, makeKeyEntry(key1), makeKeyEntry(key2)]));

    const makeIlstItem = (index: number, value: string) => {
      const valBytes = enc.encode(value);
      const dataPayload = new Uint8Array(8 + valBytes.length);
      dataPayload.set(valBytes, 8);
      const dataBox = makeMp4Box('data', dataPayload);
      const item = new Uint8Array(8 + dataBox.length);
      const v = new DataView(item.buffer);
      v.setUint32(0, item.length);
      v.setUint32(4, index);
      item.set(dataBox, 8);
      return item;
    };
    const ilstBox = makeMp4Box(
      'ilst',
      concatBytes([
        makeIlstItem(1, '+49.6117+006.1319+300.0/'),
        makeIlstItem(2, '2024-06-15T14:30:00+0200'),
      ]),
    );
    const moovQt = makeMp4Box('moov', makeMp4Box('meta', concatBytes([keysBox, ilstBox])));

    const qtRes = await extractMetadata(new File([moovQt], 'clip.mov', { type: 'video/quicktime' }));
    expect(qtRes?.coordinates?.latitude).toBeCloseTo(49.6117, 4);
    expect(qtRes?.coordinates?.longitude).toBeCloseTo(6.1319, 4);
    expect(qtRes?.timestamp?.toISOString()).toBe('2024-06-15T12:30:00.000Z');
  });

  it('should fall back to common filename timestamp patterns and let EXIF override filename', async () => {
    const pxl = await extractMetadata(new File([new Uint8Array(4)], 'PXL_20240615_123045123.jpg', { type: 'image/jpeg' }));
    expect(pxl?.timestamp?.toISOString()).toBe('2024-06-15T12:30:45.123Z');

    const img = await extractMetadata(new File([new Uint8Array(4)], 'IMG_20240615_143022.jpg', { type: 'image/jpeg' }));
    expect(img?.timestamp?.getFullYear()).toBe(2024);
    expect(img?.timestamp?.getMonth()).toBe(5);
    expect(img?.timestamp?.getDate()).toBe(15);
    expect(img?.timestamp?.getHours()).toBe(14);
    expect(img?.timestamp?.getMinutes()).toBe(30);
    expect(img?.timestamp?.getSeconds()).toBe(22);

    const shot = await extractMetadata(new File([new Uint8Array(4)], 'Screenshot_2024-06-15-14-30-22.png', { type: 'image/png' }));
    expect(shot?.timestamp?.getHours()).toBe(14);
    expect(shot?.timestamp?.getSeconds()).toBe(22);

    const waFull = await extractMetadata(
      new File([new Uint8Array(4)], 'WhatsApp Image 2024-06-15 at 14.30.22.jpeg', { type: 'image/jpeg' }),
    );
    expect(waFull?.timestamp?.getMinutes()).toBe(30);
    expect(waFull?.timestamp?.getSeconds()).toBe(22);

    const waShort = await extractMetadata(new File([new Uint8Array(4)], 'IMG-20240615-WA0001.jpg', { type: 'image/jpeg' }));
    expect(waShort?.timestamp?.getFullYear()).toBe(2024);
    expect(waShort?.timestamp?.getMonth()).toBe(5);
    expect(waShort?.timestamp?.getDate()).toBe(15);
    expect(waShort?.timestamp?.getHours()).toBe(0);

    // Embedded EXIF overrides filename timestamp
    const tiff = buildTiffWithExifAndGps({
      exifTags: [{ tag: 0x9003, value: '2022:01:02 03:04:05' }, { tag: 0x9011, value: 'Z' }],
    });
    const overrideFile = new File(
      [concatBytes([JPEG_SOI, makeApp1Segment(EXIF_PREFIX, tiff), JPEG_EOI])],
      'PXL_20240615_123045123.jpg',
      { type: 'image/jpeg' },
    );
    const overrideRes = await extractMetadata(overrideFile);
    expect(overrideRes?.timestamp?.toISOString()).toBe('2022-01-02T03:04:05.000Z');

    // Non-date and invalid calendar filenames return null
    expect(await extractMetadata(new File([new Uint8Array(4)], 'vacation.jpg', { type: 'image/jpeg' }))).toBeNull();
    expect(await extractMetadata(new File([new Uint8Array(4)], 'IMG_20240231_120000.jpg', { type: 'image/jpeg' }))).toBeNull();
  });
});
