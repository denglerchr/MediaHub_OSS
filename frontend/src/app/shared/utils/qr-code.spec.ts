import { generateQrMatrix, generateQrSvgData } from './qr-code';

describe('qr-code utility (ISO/IEC 18004 Byte mode, ECC Level M)', () => {
  function hasFinderAt(matrix: boolean[][], topR: number, leftC: number): boolean {
    for (let r = 0; r < 7; r++) {
      for (let c = 0; c < 7; c++) {
        const expected =
          r === 0 || r === 6 || c === 0 || c === 6 || (r >= 2 && r <= 4 && c >= 2 && c <= 4);
        if (matrix[topR + r][leftC + c] !== expected) {
          return false;
        }
      }
    }
    return true;
  }

  it('produces a valid Version 1 (21x21) matrix with finders, timing, and dark module', () => {
    const matrix = generateQrMatrix('HELLO');
    expect(matrix.length).toBe(21);
    expect(matrix.every((row) => row.length === 21)).toBeTrue();

    expect(hasFinderAt(matrix, 0, 0)).toBeTrue();
    expect(hasFinderAt(matrix, 0, 14)).toBeTrue();
    expect(hasFinderAt(matrix, 14, 0)).toBeTrue();

    // Dark module fixed at (size - 8, 8)
    expect(matrix[21 - 8][8]).toBeTrue();

    // Timing patterns alternating on row 6 and col 6
    for (let i = 8; i < 13; i++) {
      expect(matrix[6][i]).toBe(i % 2 === 0);
      expect(matrix[i][6]).toBe(i % 2 === 0);
    }
  });

  it('encodes typical share URLs into Version 7+ (45x45+) matrices with Golay version info', () => {
    const url =
      'https://mediahub.example.com/share/01JABCDEFGHJKMNPQRSTVWXYZ0#token=shr_' +
      'a'.repeat(64);
    expect(url.length).toBeGreaterThan(122);
    const matrix = generateQrMatrix(url);
    expect(matrix.length).toBeGreaterThanOrEqual(45);
    expect(matrix.length).toBeLessThanOrEqual(73);
    expect(hasFinderAt(matrix, 0, 0)).toBeTrue();
    expect(hasFinderAt(matrix, 0, matrix.length - 7)).toBeTrue();
    expect(hasFinderAt(matrix, matrix.length - 7, 0)).toBeTrue();
    expect(matrix[matrix.length - 8][8]).toBeTrue();

    // For Version 7+ (size 45..73), bottom-left and top-right version blocks are symmetric transposes.
    const size = matrix.length;
    for (let i = 0; i < 18; i++) {
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      expect(matrix[a][b]).toBe(matrix[b][a]);
    }
  });

  it('produces valid format information matching BCH(15,5) Level M table for the chosen mask', () => {
    const matrix = generateQrMatrix('https://example.org/test');
    const size = matrix.length;

    // Read primary format bits 14..0
    const primary: boolean[] = [];
    for (let i = 0; i <= 5; i++) primary.push(matrix[8][i]);
    primary.push(matrix[8][7], matrix[8][8], matrix[7][8]);
    for (let i = 5; i >= 0; i--) primary.push(matrix[i][8]);

    // Read secondary split copy bits 14..0
    const secondary: boolean[] = [];
    for (let i = 0; i < 7; i++) secondary.push(matrix[size - 1 - i][8]);
    for (let i = 0; i < 8; i++) secondary.push(matrix[8][size - 8 + i]);

    expect(primary).toEqual(secondary);

    const bits = primary.reduce((acc, b) => (acc << 1) | (b ? 1 : 0), 0);
    const validLevelMFormats = [
      0x5412, 0x5125, 0x5e7c, 0x5b4b, 0x45f9, 0x40ce, 0x4f97, 0x4aa0,
    ];
    expect(validLevelMFormats).toContain(bits);
  });

  it('generates SVG path data with the requested quiet zone', () => {
    const svg = generateQrSvgData('https://example.com', 4);
    expect(svg.size).toBe(25 + 8);
    expect(svg.viewBox).toBe(`0 0 ${svg.size} ${svg.size}`);
    expect(svg.pathD.startsWith('M')).toBeTrue();
    expect(svg.pathD).toContain('h');
    expect(svg.pathD).toContain('v1h-');
  });

  it('throws a descriptive error when input exceeds Version 14 capacity (362 bytes)', () => {
    expect(() => generateQrMatrix('x'.repeat(363))).toThrowError(/362 bytes/);
  });

  it('is deterministic for identical inputs and handles multi-byte UTF-8', () => {
    const a = generateQrMatrix('café');
    const b = generateQrMatrix('café');
    expect(a).toEqual(b);
  });
});
