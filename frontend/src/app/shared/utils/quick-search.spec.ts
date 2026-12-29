import { CustomField } from '../../core/models';
import {
  composeSearchFilter,
  countFilterConditions,
  removeQuickSearchToken,
  tokenizeQuickSearch,
  translateQuickSearch,
} from './quick-search';

describe('quick-search', () => {
  const customFields: CustomField[] = [
    { id: 1, name: 'artist', type: 'TEXT' },
    { id: 2, name: 'rating', type: 'INTEGER' },
    { id: 3, name: 'score', type: 'REAL' },
    { id: 4, name: 'favorite', type: 'BOOLEAN' },
    { id: 5, name: 'location', type: 'COORDINATE' },
  ];

  it('tokenizes words, quoted exact phrases, escapes, unclosed quotes, and quoted shorthand', () => {
    const tokens = tokenizeQuickSearch('vacation "golden hour" artist:"john \\"j\\" doe" "open');
    expect(tokens.map((t) => ({ field: t.field, value: t.value, quoted: t.quoted }))).toEqual([
      { field: undefined, value: 'vacation', quoted: false },
      { field: undefined, value: 'golden hour', quoted: true },
      { field: 'artist', value: 'john "j" doe', quoted: true },
      { field: undefined, value: 'open', quoted: true },
    ]);
  });

  it('translates unquoted integers to id + numeric custom fields + text fields, while quoted numbers stay text-only', () => {
    const intRes = translateQuickSearch('15', customFields);
    const intConds = intRes.groups[0].conditions ?? [];
    expect(intConds.some((c) => c.field === 'id' && c.operator === '=' && c.value === 15)).toBeTrue();
    expect(intConds.some((c) => c.field === 'rating' && c.value === 15)).toBeTrue();
    expect(intConds.some((c) => c.field === 'score' && c.value === 15)).toBeTrue();
    expect(intConds.some((c) => c.field === 'filename' && c.operator === 'ILIKE' && c.value === '%15%')).toBeTrue();
    expect(intConds.some((c) => c.field === 'timestamp' || c.field === 'filesize')).toBeFalse();

    const quotedRes = translateQuickSearch('"15"', customFields);
    const quotedConds = quotedRes.groups[0].conditions ?? [];
    expect(quotedConds.some((c) => c.field === 'id')).toBeFalse();
    expect(quotedConds.some((c) => c.field === 'rating')).toBeFalse();
    expect(quotedConds.every((c) => c.operator === 'ILIKE')).toBeTrue();
  });

  it('supports shorthand prefixes with comparison operators and falls back cleanly on unknown prefixes', () => {
    const res = translateQuickSearch('id:>100 type:vid rating:>=4 favorite:true 12:30', customFields);
    expect(res.groups[0].conditions).toEqual([{ field: 'id', operator: '>', value: 100 }]);
    expect(res.groups[1].conditions).toEqual([{ field: 'media_type', operator: '=', value: 'video' }]);
    expect(res.groups[2].conditions).toEqual([{ field: 'rating', operator: '>=', value: 4 }]);
    expect(res.groups[3].conditions).toEqual([{ field: 'favorite', operator: '=', value: true }]);
    // Unknown prefix 12:30 falls back to plain text search.
    expect(res.groups[4].operator).toBe('or');
    expect(res.groups[4].conditions?.some((c) => c.value === '%12:30%')).toBeTrue();
  });

  it('composes Advanced Filters and Quick Search groups cleanly and counts conditions', () => {
    const qs = translateQuickSearch('vacation "golden hour"', customFields);
    const composed = composeSearchFilter(
      [{ field: 'media_type', operator: '=', value: 'image' }],
      qs.groups,
    );
    expect(composed?.operator).toBe('and');
    expect(composed?.conditions?.length).toBe(1);
    expect(composed?.groups?.length).toBe(2);
    expect(countFilterConditions(composed)).toBe(7); // 1 + 3 + 3

    // Removing a token keeps the remaining raw query intact.
    expect(removeQuickSearchToken('vacation "golden hour" 15', 1)).toBe('vacation 15');
  });
});
