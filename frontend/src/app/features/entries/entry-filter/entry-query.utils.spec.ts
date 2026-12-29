import { convertToParamMap } from '@angular/router';
import {
  DEFAULT_SORT_OPTIONS,
  buildSortOptions,
  clearCoordinateBoxInState,
  compileFilterState,
  parseEntryListQueryParams,
  removeFilterChipFromState,
  serializeEntryListQueryParams,
  setCoordinateBoxInState,
} from './entry-query.utils';

describe('entry-query.utils', () => {
  const availableFilters = [
    { name: 'media_type', type: 'MEDIA_TYPE' as const },
    { name: 'filename', type: 'TEXT' as const },
    { name: 'rating', type: 'INTEGER' as const },
    { name: 'location', type: 'COORDINATE' as const },
  ];

  it('compiles filter state without double-escaping % across URL round-trips', () => {
    const compiled = compileFilterState(
      {
        mediaTypeFilter: 'image',
        tstart: '',
        tend: '',
        customFilters: [
          { field: 'filename', operator: 'ILIKE', value: '100%_test' },
          { field: 'rating', operator: '>=', value: '4' },
        ],
      },
      availableFilters,
    );

    expect(compiled.conditions).toEqual([
      { field: 'media_type', operator: '=', value: 'image' },
      { field: 'filename', operator: 'ILIKE', value: '%100\\%\\_test%' },
      { field: 'rating', operator: '>=', value: 4 },
    ]);
    // Serialized state keeps unescaped literal text so re-hydrating never double-escapes.
    expect(compiled.state.customFilters[0].value).toBe('100%_test');

    const qp = serializeEntryListQueryParams({
      page: 2,
      quickSearchText: 'sunset',
      sortField: 'created_at',
      sortDirection: 'asc',
      filterState: compiled.state,
    });
    const parsed = parseEntryListQueryParams(
      convertToParamMap(Object.fromEntries(Object.entries(qp).filter(([, v]) => v !== null))),
    );
    expect(parsed.page).toBe(2);
    expect(parsed.quickSearchText).toBe('sunset');
    expect(parsed.sortField).toBe('created_at');
    expect(parsed.sortDirection).toBe('asc');
    expect(parsed.filterState.customFilters[0].value).toBe('100%_test');
  });

  it('restricts sort options to timestamp fields and coerces invalid URL sorts to timestamp', () => {
    expect(DEFAULT_SORT_OPTIONS.map((o) => o.value)).toEqual([
      'timestamp',
      'created_at',
      'updated_at',
    ]);
    expect(buildSortOptions().map((o) => o.value)).toEqual([
      'timestamp',
      'created_at',
      'updated_at',
    ]);

    const coerced = parseEntryListQueryParams(convertToParamMap({ sort: 'filename:asc' }));
    expect(coerced.sortField).toBe('timestamp');
    expect(coerced.sortDirection).toBe('asc');
  });

  it('updates coordinate box and removes chips immutably', () => {
    const box = { min_lat: 1, max_lat: 2, min_lng: 3, max_lng: 4 };
    const withBox = setCoordinateBoxInState(
      { mediaTypeFilter: 'video', tstart: '', tend: '', customFilters: [] },
      'location',
      box,
    );
    expect(withBox.customFilters.length).toBe(1);

    const withoutType = removeFilterChipFromState(withBox, {
      id: 'adv-media_type',
      label: 'Type: Video',
      kind: 'media_type',
    });
    expect(withoutType.mediaTypeFilter).toBe('');
    expect(withoutType.customFilters.length).toBe(1);

    const cleared = clearCoordinateBoxInState(withoutType, 'location');
    expect(cleared.customFilters.length).toBe(0);
  });
});
