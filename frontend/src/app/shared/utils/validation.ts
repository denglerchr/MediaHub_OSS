// frontend/src/app/utils/validation.ts

import { AbstractControl, ValidationErrors, ValidatorFn } from '@angular/forms';

export const CUSTOM_FIELD_NAME_PATTERN = /^[a-zA-Z_][a-zA-Z0-9_]*$/;
export const CUSTOM_FIELD_NAME_MAX_LENGTH = 64;

export const DATABASE_NAME_MAX_LENGTH = 64;

/**
 * Validates that a database display name does not contain Unicode control characters
 * (C0: 0x00–0x1F, DEL/C1: 0x7F–0x9F). Uses charCodeAt to avoid no-control-regex lint errors.
 */
export const databaseNameValidator: ValidatorFn = (
  control: AbstractControl,
): ValidationErrors | null => {
  const value = control.value;
  if (typeof value !== 'string') {
    return null;
  }
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code <= 0x1f || (code >= 0x7f && code <= 0x9f)) {
      return { controlChars: true };
    }
  }
  return null;
};

/**
 * FE-049: custom-field names colliding with the standard entry/media fields break
 * the UI (duplicate trackBy keys, wrong filter column) and are now rejected by the
 * backend in AddField (internal/httpserver/databasehandler — see
 * AI/Concept/03_01_Database_Dynamic.md). Kept in sync with the Go-side
 * `reservedCustomFieldNames` list. `created_at`, `updated_at` and
 * `preview_filesize` are the standard *search* fields
 * (internal/repository/sqlite/entries_utils.go `standardFields`) — a custom field
 * with one of those names would silently resolve to the standard column in
 * search/filter instead of its own column.
 */
export const RESERVED_CUSTOM_FIELD_NAMES: ReadonlySet<string> = new Set([
  'id',
  'status',
  'timestamp',
  'filename',
  'filesize',
  'mime_type',
  'media_type',
  'width',
  'height',
  'duration',
  'channels',
  'created_at',
  'updated_at',
  'preview_filesize',
]);

/**
 * Validates whether a custom field name starts with a letter or underscore
 * and contains only alphanumeric characters or underscores.
 */
export function isValidCustomFieldName(name: string): boolean {
  return CUSTOM_FIELD_NAME_PATTERN.test(name);
}

/**
 * FE-049: true when the name is one of the reserved standard/media field names.
 */
export function isReservedCustomFieldName(name: string): boolean {
  return RESERVED_CUSTOM_FIELD_NAMES.has(name.trim().toLowerCase());
}

/**
 * FE-049/FE-053: reactive-form validator companion of isReservedCustomFieldName —
 * surfaces `{ reserved: true }` so templates can render a specific error instead of
 * silently disabling the submit button.
 */
export function reservedCustomFieldNameValidator(
  control: AbstractControl,
): ValidationErrors | null {
  const value = control.value;
  return typeof value === 'string' && isReservedCustomFieldName(value) ? { reserved: true } : null;
}

/**
 * Validates a custom field name against emptiness, max length, pattern, reserved
 * standard/media names, and case-insensitive duplicates in `existingNames`.
 * Returns a human-readable error message or `null` if valid.
 */
export function validateCustomFieldName(
  name: string,
  existingNames: readonly string[],
  options?: { ignoreName?: string },
): string | null {
  if (!name || !name.trim()) {
    return 'Field name is required.';
  }
  if (name.length > CUSTOM_FIELD_NAME_MAX_LENGTH) {
    return `Field name cannot exceed ${CUSTOM_FIELD_NAME_MAX_LENGTH} characters.`;
  }
  if (!isValidCustomFieldName(name)) {
    return 'Field name must start with a letter or underscore and contain only alphanumeric characters or underscores.';
  }
  if (isReservedCustomFieldName(name)) {
    return `Field name '${name}' is reserved (standard/media field). Please choose another name.`;
  }

  const normalized = name.toLowerCase();
  const ignored = options?.ignoreName?.toLowerCase();
  const isDuplicate = existingNames.some((existing) => {
    const existingLower = existing.toLowerCase();
    return existingLower !== ignored && existingLower === normalized;
  });
  if (isDuplicate) {
    return `A custom field named '${name}' already exists.`;
  }

  return null;
}

const RESERVED_WEBHOOK_HEADERS: ReadonlySet<string> = new Set([
  'webhook-id',
  'webhook-timestamp',
  'webhook-signature',
  'content-type',
  'content-length',
  'host',
]);

const ULID_PATTERN = /^[0-7][0-9A-HJKMNP-TV-Z]{25}$/i;
const ALL_ZERO_ULID = /^0{26}$/;
const HTTP_TOKEN_PATTERN = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;

export function isValidHttpUrl(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) {
    return false;
  }
  try {
    const parsed = new URL(trimmed);
    return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && parsed.hostname !== '';
  } catch {
    return false;
  }
}

export function isValidUlid(raw: string): boolean {
  const trimmed = raw.trim();
  return ULID_PATTERN.test(trimmed) && !ALL_ZERO_ULID.test(trimmed);
}

export function validateWebhookHeaderEntry(key: string, value: string): string | null {
  const trimmedKey = key.trim();
  if (!trimmedKey) {
    return 'Header name is required.';
  }
  if (RESERVED_WEBHOOK_HEADERS.has(trimmedKey.toLowerCase())) {
    return `Header '${trimmedKey}' is reserved and cannot be overridden.`;
  }
  if (!HTTP_TOKEN_PATTERN.test(trimmedKey)) {
    return `Invalid HTTP header name '${trimmedKey}'.`;
  }
  if (/[\r\n]/.test(value)) {
    return `Header '${trimmedKey}' must not contain CR or LF characters.`;
  }
  return null;
}

export const trimmedRequiredValidator: ValidatorFn = (
  control: AbstractControl,
): ValidationErrors | null => {
  const raw = typeof control.value === 'string' ? control.value.trim() : '';
  return raw ? null : { required: true };
};

export const httpUrlValidator: ValidatorFn = (
  control: AbstractControl,
): ValidationErrors | null => {
  const raw = typeof control.value === 'string' ? control.value.trim() : '';
  if (!raw) {
    return null;
  }
  return isValidHttpUrl(raw) ? null : { httpUrl: true };
};

export const ulidValidator: ValidatorFn = (control: AbstractControl): ValidationErrors | null => {
  const raw = typeof control.value === 'string' ? control.value.trim() : '';
  if (!raw) {
    return null;
  }
  return isValidUlid(raw) ? null : { ulid: true };
};

export const atLeastOneTrueValidator: ValidatorFn = (
  control: AbstractControl,
): ValidationErrors | null => {
  const value = control.value as Record<string, unknown> | null;
  if (!value || typeof value !== 'object') {
    return { noneSelected: true };
  }
  return Object.values(value).some(Boolean) ? null : { noneSelected: true };
};

export const optionalNonNegativeSafeIntValidator: ValidatorFn = (
  control: AbstractControl,
): ValidationErrors | null => {
  const raw =
    typeof control.value === 'string' ? control.value.trim() : String(control.value ?? '').trim();
  if (!raw) {
    return null;
  }
  if (!/^\d+$/.test(raw)) {
    return { nonNegativeInt: true };
  }
  const num = Number(raw);
  return Number.isSafeInteger(num) ? null : { nonNegativeInt: true };
};

export function isOutboundErrorActive(
  lastError: string,
  lastErrorAt: number | null | undefined,
  lastSuccessAt: number | null | undefined,
): boolean {
  if (!lastError) {
    return false;
  }
  if (!lastSuccessAt || !lastErrorAt) {
    return true;
  }
  return lastErrorAt >= lastSuccessAt;
}
