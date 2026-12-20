import { FormControl } from '@angular/forms';
import {
  CUSTOM_FIELD_NAME_MAX_LENGTH,
  CUSTOM_FIELD_NAME_PATTERN,
  DATABASE_NAME_MAX_LENGTH,
  RESERVED_CUSTOM_FIELD_NAMES,
  atLeastOneTrueValidator,
  databaseNameValidator,
  httpUrlValidator,
  isOutboundErrorActive,
  isReservedCustomFieldName,
  isValidCustomFieldName,
  isValidHttpUrl,
  isValidUlid,
  optionalNonNegativeSafeIntValidator,
  reservedCustomFieldNameValidator,
  trimmedRequiredValidator,
  ulidValidator,
  validateCustomFieldName,
  validateWebhookHeaderEntry,
} from './validation';

describe('validation utilities', () => {
  it('exports expected name patterns, max lengths, and reserved names', () => {
    expect(CUSTOM_FIELD_NAME_MAX_LENGTH).toBe(64);
    expect(DATABASE_NAME_MAX_LENGTH).toBe(64);
    expect(CUSTOM_FIELD_NAME_PATTERN.test('_field_1')).toBeTrue();
    expect(databaseNameValidator(new FormControl('Dengler Billerrumm'))).toBeNull();
    expect(databaseNameValidator(new FormControl('Fotos — 2026 (München)'))).toBeNull();
    expect(databaseNameValidator(new FormControl('写真'))).toBeNull();
    expect(databaseNameValidator(new FormControl('bad\nname'))).toEqual({ controlChars: true });
    expect(databaseNameValidator(new FormControl('bad\tname'))).toEqual({ controlChars: true });
    expect(databaseNameValidator(new FormControl('bad\0name'))).toEqual({ controlChars: true });
    expect(RESERVED_CUSTOM_FIELD_NAMES.has('timestamp')).toBeTrue();
    expect(RESERVED_CUSTOM_FIELD_NAMES.has('preview_filesize')).toBeTrue();
  });

  it('isValidCustomFieldName and isReservedCustomFieldName enforce rules', () => {
    expect(isValidCustomFieldName('artist')).toBeTrue();
    expect(isValidCustomFieldName('1artist')).toBeFalse();
    expect(isValidCustomFieldName('my-field')).toBeFalse();

    expect(isReservedCustomFieldName('WIDTH')).toBeTrue();
    expect(isReservedCustomFieldName(' filename ')).toBeTrue();
    expect(isReservedCustomFieldName('custom_tag')).toBeFalse();
  });

  it('reservedCustomFieldNameValidator returns { reserved: true } for reserved names', () => {
    expect(reservedCustomFieldNameValidator(new FormControl('duration'))).toEqual({
      reserved: true,
    });
    expect(reservedCustomFieldNameValidator(new FormControl('album'))).toBeNull();
  });

  describe('validateCustomFieldName', () => {
    const existing = ['Artist', 'rating'];

    it('returns null for valid unique names', () => {
      expect(validateCustomFieldName('album_name', existing)).toBeNull();
      expect(validateCustomFieldName('_meta2', existing)).toBeNull();
    });

    it('rejects empty or whitespace-only names', () => {
      expect(validateCustomFieldName('', existing)).toBe('Field name is required.');
      expect(validateCustomFieldName('   ', existing)).toBe('Field name is required.');
    });

    it('rejects names exceeding 64 characters', () => {
      const longName = 'a'.repeat(CUSTOM_FIELD_NAME_MAX_LENGTH + 1);
      expect(validateCustomFieldName(longName, existing)).toBe(
        `Field name cannot exceed ${CUSTOM_FIELD_NAME_MAX_LENGTH} characters.`,
      );
      expect(validateCustomFieldName('a'.repeat(64), existing)).toBeNull();
    });

    it('rejects invalid identifier syntax', () => {
      expect(validateCustomFieldName('9lives', existing)).toContain('must start with a letter');
      expect(validateCustomFieldName('bad-name', existing)).toContain('must start with a letter');
    });

    it('rejects reserved standard/media names regardless of case', () => {
      expect(validateCustomFieldName('Timestamp', existing)).toContain('is reserved');
      expect(validateCustomFieldName('width', existing)).toContain('is reserved');
    });

    it('rejects case-insensitive duplicates unless ignored via options.ignoreName', () => {
      expect(validateCustomFieldName('artist', existing)).toContain('already exists');
      expect(validateCustomFieldName('RATING', existing)).toContain('already exists');

      expect(validateCustomFieldName('artist', existing, { ignoreName: 'Artist' })).toBeNull();
      expect(validateCustomFieldName('Artist', existing, { ignoreName: 'artist' })).toBeNull();
      expect(validateCustomFieldName('rating', existing, { ignoreName: 'Artist' })).toContain(
        'already exists',
      );
    });
  });

  describe('outbound validation helpers', () => {
    it('validates HTTP URLs, ULIDs, and reserved webhook headers', () => {
      expect(isValidHttpUrl('https://hooks.example.com/path')).toBeTrue();
      expect(isValidHttpUrl('ftp://hooks.example.com')).toBeFalse();
      expect(isValidUlid('01J2A9Z8X7W6V5T4S3R2Q1P0N9')).toBeTrue();
      expect(isValidUlid('81J2A9Z8X7W6V5T4S3R2Q1P0N9')).toBeFalse();
      expect(isValidUlid('0'.repeat(26))).toBeFalse();
      expect(isValidUlid('not-a-ulid')).toBeFalse();
      expect(validateWebhookHeaderEntry('X-Auth', 'secret')).toBeNull();
      expect(validateWebhookHeaderEntry('Webhook-Id', 'x')).toContain('reserved');
      expect(validateWebhookHeaderEntry('X-Bad', 'a\nb')).toContain('CR or LF');
    });

    it('provides reactive validators and active-error detection', () => {
      expect(trimmedRequiredValidator(new FormControl('   '))).toEqual({ required: true });
      expect(trimmedRequiredValidator(new FormControl(' ok '))).toBeNull();
      expect(httpUrlValidator(new FormControl('notaurl'))).toEqual({ httpUrl: true });
      expect(ulidValidator(new FormControl('bad'))).toEqual({ ulid: true });
      expect(atLeastOneTrueValidator(new FormControl({ a: false, b: false }))).toEqual({
        noneSelected: true,
      });
      expect(atLeastOneTrueValidator(new FormControl({ a: false, b: true }))).toBeNull();
      expect(optionalNonNegativeSafeIntValidator(new FormControl('9007199254740992'))).toEqual({
        nonNegativeInt: true,
      });
      expect(optionalNonNegativeSafeIntValidator(new FormControl('42'))).toBeNull();
      expect(isOutboundErrorActive('boom', 200, 100)).toBeTrue();
      expect(isOutboundErrorActive('boom', 100, 200)).toBeFalse();
      expect(isOutboundErrorActive('', 200, 100)).toBeFalse();
    });
  });
});
