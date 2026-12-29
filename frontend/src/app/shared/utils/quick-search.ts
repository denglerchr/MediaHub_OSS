import { CustomField, EntryStatus, MediaType, SearchCondition, SearchFilter } from '../../core/models';

export const MAX_SEARCH_FILTER_CONDITIONS = 100;

export interface QuickSearchToken {
  raw: string;
  start: number;
  end: number;
  value: string;
  quoted: boolean;
  field?: string;
  operator?: string;
}

export interface QuickSearchChip {
  id: string;
  label: string;
  tokenIndex: number;
  token: QuickSearchToken;
}

export interface QuickSearchTranslation {
  tokens: QuickSearchToken[];
  groups: SearchFilter[];
  chips: QuickSearchChip[];
}

const MEDIA_TYPE_ALIASES: Readonly<Record<string, MediaType>> = {
  image: MediaType.Image,
  images: MediaType.Image,
  img: MediaType.Image,
  audio: MediaType.Audio,
  aud: MediaType.Audio,
  video: MediaType.Video,
  videos: MediaType.Video,
  vid: MediaType.Video,
  generic: MediaType.Generic,
  gen: MediaType.Generic,
  other: MediaType.Generic,
  file: MediaType.Generic,
  files: MediaType.Generic,
  bin: MediaType.Generic,
  binary: MediaType.Generic,
};

const VALID_STATUSES: ReadonlySet<string> = new Set(Object.values(EntryStatus));
const INT_PATTERN = /^-?\d+$/;
const DECIMAL_PATTERN = /^-?\d+\.\d+$/;
const NUMERIC_OP_PATTERN = /^(>=|<=|!=|>|<|=)(.+)$/;

/**
 * Tokenizes a quick-search query into whitespace-separated tokens, keeping
 * double-quoted `"exact phrases"` intact and supporting `\"` escapes and
 * `field:value` / `field:"exact phrase"` shorthand. Gracefully treats an
 * unclosed trailing quote as a phrase so live typing never errors.
 */
export function tokenizeQuickSearch(raw: string): QuickSearchToken[] {
  const tokens: QuickSearchToken[] = [];
  let i = 0;
  const len = raw.length;

  while (i < len) {
    while (i < len && /\s/.test(raw[i])) {
      i++;
    }
    if (i >= len) {
      break;
    }

    const start = i;
    if (raw[i] === '"') {
      const { value, nextIdx } = readQuoted(raw, i);
      i = nextIdx;
      if (value.length > 0) {
        tokens.push({
          raw: raw.slice(start, i),
          start,
          end: i,
          value,
          quoted: true,
        });
      }
      continue;
    }

    // Read until whitespace, checking for optional `field:"quoted phrase"` shorthand.
    let colonIdx = -1;
    let quotedShorthand = false;
    while (i < len && !/\s/.test(raw[i])) {
      if (raw[i] === ':' && colonIdx === -1) {
        colonIdx = i;
        if (i + 1 < len && raw[i + 1] === '"') {
          quotedShorthand = true;
          const field = raw.slice(start, colonIdx);
          const { value, nextIdx } = readQuoted(raw, i + 1);
          i = nextIdx;
          if (field.length > 0 && value.length > 0) {
            tokens.push({
              raw: raw.slice(start, i),
              start,
              end: i,
              field,
              value,
              quoted: true,
            });
          } else if (value.length > 0) {
            tokens.push({
              raw: raw.slice(start, i),
              start,
              end: i,
              value,
              quoted: true,
            });
          }
          break;
        }
      }
      i++;
    }

    if (quotedShorthand) {
      continue;
    }

    const slice = raw.slice(start, i);
    if (!slice) {
      continue;
    }

    if (colonIdx > start && colonIdx < i - 1) {
      const field = raw.slice(start, colonIdx);
      const rawVal = raw.slice(colonIdx + 1, i);
      tokens.push({
        raw: slice,
        start,
        end: i,
        field,
        value: rawVal,
        quoted: false,
      });
    } else {
      tokens.push({
        raw: slice,
        start,
        end: i,
        value: slice,
        quoted: false,
      });
    }
  }

  return tokens;
}

function readQuoted(raw: string, openIdx: number): { value: string; nextIdx: number } {
  let i = openIdx + 1;
  let value = '';
  while (i < raw.length) {
    const ch = raw[i];
    if (ch === '\\' && i + 1 < raw.length && (raw[i + 1] === '"' || raw[i + 1] === '\\')) {
      value += raw[i + 1];
      i += 2;
      continue;
    }
    if (ch === '"') {
      return { value, nextIdx: i + 1 };
    }
    value += ch;
    i++;
  }
  return { value, nextIdx: i };
}

function parseNumericWithOp(rawVal: string): { operator: string; num: number } | null {
  let op = '=';
  let numStr = rawVal.trim();
  const match = NUMERIC_OP_PATTERN.exec(numStr);
  if (match) {
    op = match[1];
    numStr = match[2].trim();
  }
  if (!numStr || (!INT_PATTERN.test(numStr) && !DECIMAL_PATTERN.test(numStr))) {
    return null;
  }
  const num = Number(numStr);
  if (!Number.isFinite(num)) {
    return null;
  }
  return { operator: op, num };
}

export function escapeLikePattern(value: string): string {
  return value.replace(/[\\%_]/g, '\\$&');
}

function buildTextConditions(pattern: string, textFields: readonly string[]): SearchCondition[] {
  const likeValue = `%${escapeLikePattern(pattern)}%`;
  return textFields.map((field) => ({ field, operator: 'ILIKE', value: likeValue }));
}

const BOOL_ALIASES: Readonly<Record<string, boolean>> = {
  true: true,
  '1': true,
  yes: true,
  false: false,
  '0': false,
  no: false,
};

function singleAndFilter(
  field: string,
  operator: string,
  value: unknown,
  label: string,
): { filter: SearchFilter; label: string } {
  return {
    filter: { operator: 'and', conditions: [{ field, operator, value }] },
    label,
  };
}

function buildNumericTextOrFilter(
  rawValue: string,
  numericFields: readonly string[],
  textFields: readonly string[],
  includeId: boolean,
): { filter: SearchFilter; label: string } {
  const conditions: SearchCondition[] = [];
  const num = Number(rawValue);
  if (Number.isFinite(num) && (!includeId || Number.isSafeInteger(num))) {
    if (includeId && num >= 1) {
      conditions.push({ field: 'id', operator: '=', value: num });
    }
    for (const f of numericFields) {
      conditions.push({ field: f, operator: '=', value: num });
    }
  }
  conditions.push(...buildTextConditions(rawValue, textFields));
  return {
    filter: { operator: 'or', conditions },
    label: `Search: ${rawValue}`,
  };
}

function translateToken(
  token: QuickSearchToken,
  customFields: readonly CustomField[],
  textFields: readonly string[],
  intCustomFields: readonly string[],
  realCustomFields: readonly string[],
): { filter: SearchFilter; label: string } {
  // 1. Optional `field:value` shorthand with graceful fallback to plain text.
  if (token.field) {
    const shorthand = translateShorthand(token, customFields);
    if (shorthand) {
      return shorthand;
    }
    return {
      filter: { operator: 'or', conditions: buildTextConditions(token.raw, textFields) },
      label: `Search: ${token.raw}`,
    };
  }

  // 2. Quoted phrases (including `"15"`) strictly match text fields only.
  if (token.quoted) {
    return {
      filter: { operator: 'or', conditions: buildTextConditions(token.value, textFields) },
      label: `Phrase: "${token.value}"`,
    };
  }

  // 3. Unquoted integer -> id (= if >= 1), INTEGER & REAL custom fields, plus text ILIKE.
  if (INT_PATTERN.test(token.value)) {
    return buildNumericTextOrFilter(
      token.value,
      [...intCustomFields, ...realCustomFields],
      textFields,
      true,
    );
  }

  // 4. Unquoted decimal -> REAL custom fields + text ILIKE.
  if (DECIMAL_PATTERN.test(token.value)) {
    return buildNumericTextOrFilter(token.value, realCustomFields, textFields, false);
  }

  // 5. Plain unquoted text -> text fields + optional canonical media_type alias.
  const conditions: SearchCondition[] = [];
  const alias = MEDIA_TYPE_ALIASES[token.value.toLowerCase()];
  if (alias) {
    conditions.push({ field: 'media_type', operator: '=', value: alias });
  }
  conditions.push(...buildTextConditions(token.value, textFields));
  return {
    filter: { operator: 'or', conditions },
    label: `Search: ${token.value}`,
  };
}

function translateShorthand(
  token: QuickSearchToken,
  customFields: readonly CustomField[],
): { filter: SearchFilter; label: string } | null {
  const prefix = token.field!.toLowerCase();
  const val = token.value.trim();
  if (!val) {
    return null;
  }

  const textLabel = (field: string): string => `${field}: ${token.quoted ? `"${val}"` : val}`;

  switch (prefix) {
    case 'id': {
      const parsed = parseNumericWithOp(val);
      if (!parsed || !Number.isSafeInteger(parsed.num)) {
        return null;
      }
      return singleAndFilter('id', parsed.operator, parsed.num, `id ${parsed.operator} ${parsed.num}`);
    }
    case 'type':
    case 'media_type': {
      const mt = MEDIA_TYPE_ALIASES[val.toLowerCase()];
      return mt ? singleAndFilter('media_type', '=', mt, `type: ${mt}`) : null;
    }
    case 'mime':
      return singleAndFilter('mime_type', 'ILIKE', `%${escapeLikePattern(val)}%`, `mime: ${val}`);
    case 'ext': {
      const cleanExt = val.replace(/^\.+/, '');
      return cleanExt
        ? singleAndFilter('filename', 'ILIKE', `%.${escapeLikePattern(cleanExt)}`, `ext: .${cleanExt}`)
        : null;
    }
    case 'file':
    case 'filename':
      return singleAndFilter('filename', 'ILIKE', `%${escapeLikePattern(val)}%`, textLabel('filename'));
    case 'status': {
      const lower = val.toLowerCase();
      return VALID_STATUSES.has(lower)
        ? singleAndFilter('status', '=', lower, `status: ${lower}`)
        : null;
    }
  }

  const cf = customFields.find((f) => f.name.toLowerCase() === prefix);
  if (!cf || cf.type === 'COORDINATE') {
    return null;
  }
  if (cf.type === 'TEXT') {
    return singleAndFilter(cf.name, 'ILIKE', `%${escapeLikePattern(val)}%`, textLabel(cf.name));
  }
  if (cf.type === 'INTEGER' || cf.type === 'REAL') {
    const parsed = parseNumericWithOp(val);
    if (!parsed || (cf.type === 'INTEGER' && !Number.isSafeInteger(parsed.num))) {
      return null;
    }
    return singleAndFilter(
      cf.name,
      parsed.operator,
      parsed.num,
      `${cf.name} ${parsed.operator} ${parsed.num}`,
    );
  }
  if (cf.type === 'BOOLEAN') {
    const boolVal = BOOL_ALIASES[val.toLowerCase()];
    return boolVal !== undefined
      ? singleAndFilter(cf.name, '=', boolVal, `${cf.name}: ${boolVal}`)
      : null;
  }
  return null;
}

export function translateQuickSearch(
  rawQuery: string,
  customFields: readonly CustomField[],
): QuickSearchTranslation {
  const trimmed = rawQuery.trim();
  if (!trimmed) {
    return { tokens: [], groups: [], chips: [] };
  }

  const textFields = ['filename', 'mime_type'];
  const intCustomFields: string[] = [];
  const realCustomFields: string[] = [];

  for (const cf of customFields) {
    if (cf.type === 'TEXT') {
      textFields.push(cf.name);
    } else if (cf.type === 'INTEGER') {
      intCustomFields.push(cf.name);
    } else if (cf.type === 'REAL') {
      realCustomFields.push(cf.name);
    }
  }

  const tokens = tokenizeQuickSearch(rawQuery);
  const groups: SearchFilter[] = [];
  const chips: QuickSearchChip[] = [];

  tokens.forEach((token, idx) => {
    const { filter, label } = translateToken(
      token,
      customFields,
      textFields,
      intCustomFields,
      realCustomFields,
    );
    groups.push(filter);
    chips.push({
      id: `q-${idx}-${token.start}`,
      label,
      tokenIndex: idx,
      token,
    });
  });

  return { tokens, groups, chips };
}

/**
 * Composes Advanced Filter leaf conditions with Quick Search per-token groups
 * into a single flattened SearchFilter tree compatible with nested `groups`.
 */
export function composeSearchFilter(
  advancedConditions: readonly SearchCondition[] | undefined,
  quickGroups: readonly SearchFilter[],
): SearchFilter | undefined {
  const conditions = advancedConditions ? [...advancedConditions] : [];
  const groups: SearchFilter[] = [];

  for (const g of quickGroups) {
    const gConds = g.conditions ?? [];
    const gSub = g.groups ?? [];
    if (gConds.length === 1 && gSub.length === 0) {
      conditions.push(gConds[0]);
    } else if (gConds.length > 0 || gSub.length > 0) {
      groups.push(g);
    }
  }

  if (conditions.length === 0 && groups.length === 0) {
    return undefined;
  }
  if (conditions.length === 0 && groups.length === 1) {
    return groups[0];
  }

  const root: SearchFilter = { operator: 'and' };
  if (conditions.length > 0) {
    root.conditions = conditions;
  }
  if (groups.length > 0) {
    root.groups = groups;
  }
  return root;
}

export function countFilterConditions(filter: SearchFilter | undefined): number {
  if (!filter) {
    return 0;
  }
  let count = filter.conditions?.length ?? 0;
  if (filter.groups) {
    for (const sub of filter.groups) {
      count += countFilterConditions(sub);
    }
  }
  return count;
}

export function removeQuickSearchToken(rawQuery: string, tokenIndex: number): string {
  const tokens = tokenizeQuickSearch(rawQuery);
  if (tokenIndex < 0 || tokenIndex >= tokens.length) {
    return rawQuery;
  }
  return tokens
    .filter((_, idx) => idx !== tokenIndex)
    .map((t) => t.raw)
    .join(' ');
}
