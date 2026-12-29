import { ComponentFixture, TestBed } from '@angular/core/testing';
import { CustomField, MediaType, SearchFilter } from '../../../core/models';
import { FilterGroupEditorComponent } from './filter-group-editor.component';
import { buildFilterFieldCatalog, summarizeFilter } from './filter-group.utils';

describe('FilterGroupEditorComponent & utils', () => {
  let fixture: ComponentFixture<FilterGroupEditorComponent>;
  let component: FilterGroupEditorComponent;

  const customFields: CustomField[] = [
    { id: 1, name: 'anomaly', type: 'BOOLEAN', is_indexed: true },
    { id: 2, name: 'score', type: 'REAL' },
    { id: 3, name: 'location', type: 'COORDINATE' },
  ];

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [FilterGroupEditorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(FilterGroupEditorComponent);
    component = fixture.componentInstance;
    component.customFields = customFields;
    fixture.detectChanges();
  });

  it('includes media_type and all unified media fields in the catalog', () => {
    const catalog = buildFilterFieldCatalog(customFields);
    const names = catalog.map((f) => f.name);
    expect(names).toContain('media_type');
    expect(names).toContain('width');
    expect(names).toContain('height');
    expect(names).toContain('duration');
    expect(names).toContain('channels');

    component.addCondition();
    component.conditions.at(0).controls.field.setValue('media_type');
    fixture.detectChanges();
    expect(component.rowMeta[0].fieldType).toBe('MEDIA_TYPE');
    expect(component.conditions.at(0).controls.value.value).toBe(MediaType.Image);
  });

  it('hydrates an existing FilterGroup and round-trips typed values', () => {
    const existing: SearchFilter = {
      operator: 'or',
      conditions: [
        { field: 'anomaly', operator: '=', value: true },
        { field: 'score', operator: '>=', value: 0.85 },
        { field: 'filename', operator: 'ILIKE', value: 'clip_%' },
      ],
    };

    component.reset(existing);
    fixture.detectChanges();

    expect(component.conditions.length).toBe(3);
    expect(component.isValid()).toBeTrue();
    expect(component.getFilter()).toEqual(existing);
    expect(summarizeFilter(existing)).toBe(
      'anomaly = true OR score >= 0.85 OR filename ILIKE clip_%',
    );
  });

  it('preserves deleted custom fields visibly until edited or removed and blocks saving until updated', () => {
    component.reset({
      operator: 'and',
      conditions: [{ field: 'removed_col', operator: '>', value: 5 }],
    });
    fixture.detectChanges();

    expect(component.rowMeta[0].deletedFieldName).toBe('removed_col');
    expect(component.rowMeta[0].operators).toContain('>');
    expect(component.isValid()).toBeFalse();
    expect(component.getFilter()).toEqual({
      operator: 'and',
      conditions: [{ field: 'removed_col', operator: '>', value: 5 }],
    });
  });

  it('does not coerce blank coordinate bounds to 0', () => {
    component.addCondition();
    component.conditions.at(0).get('field')?.setValue('location');
    fixture.detectChanges();

    expect(component.isValid()).toBeFalse();
    expect(component.getFilter()).toBeNull();
  });

  it('emits filterChange once on field change or removal and refreshes validators when customFields resolve late', () => {
    const emissions: Array<SearchFilter | null> = [];
    const sub = component.filterChange.subscribe((f) => emissions.push(f));

    component.addCondition();
    emissions.length = 0;

    component.conditions.at(0).controls.field.setValue('score');
    expect(emissions.length).toBe(1);

    component.removeCondition(0);
    expect(emissions.length).toBe(2);
    expect(emissions[1]).toBeNull();
    sub.unsubscribe();

    // Hydrate before late_box exists in customFields, then provide customFields via setInput
    component.reset({
      operator: 'and',
      conditions: [
        {
          field: 'late_box',
          operator: 'in_box',
          value: { min_lat: 10, max_lat: 20, min_lng: 30, max_lng: 40 },
        },
      ],
    });
    expect(component.rowMeta[0].deletedFieldName).toBe('late_box');

    fixture.componentRef.setInput('customFields', [
      ...customFields,
      { id: 4, name: 'late_box', type: 'COORDINATE' },
    ]);
    fixture.detectChanges();

    expect(component.rowMeta[0].deletedFieldName).toBeNull();
    expect(component.rowMeta[0].fieldType).toBe('COORDINATE');
    expect(component.isValid()).toBeTrue();
    expect(component.getFilter()).toEqual({
      operator: 'and',
      conditions: [
        {
          field: 'late_box',
          operator: 'in_box',
          value: { min_lat: 10, max_lat: 20, min_lng: 30, max_lng: 40 },
        },
      ],
    });
  });

  it('canonicalizes media_type/status aliases and codes, matches operators case-insensitively, and rejects whitespace-only TEXT', () => {
    component.reset({
      operator: 'and',
      conditions: [
        { field: 'media_type', operator: '=', value: 'IMG' },
        { field: 'media_type', operator: '!=', value: 3 },
        { field: 'status', operator: '=', value: 'READY' },
        { field: 'status', operator: '=', value: 4 },
        { field: 'filename', operator: 'ilike', value: '%clip%' },
      ],
    });
    fixture.detectChanges();

    expect(component.isValid()).toBeTrue();
    expect(component.conditions.at(0).controls.value.value).toBe(MediaType.Image);
    expect(component.conditions.at(1).controls.value.value).toBe(MediaType.Video);
    expect(component.conditions.at(2).controls.value.value).toBe('ready');
    expect(component.conditions.at(3).controls.value.value).toBe('queued');
    expect(component.conditions.at(4).controls.operator.value).toBe('ILIKE');

    component.conditions.at(4).controls.value.setValue('   ');
    expect(component.conditions.at(4).controls.value.hasError('required')).toBeTrue();
    expect(component.isValid()).toBeFalse();
  });

  it('preserves nested filter.groups unchanged until explicitly replaced and summarizes them', () => {
    const nested = {
      operator: 'and',
      conditions: [],
      groups: [
        {
          operator: 'or',
          conditions: [{ field: 'filename', operator: 'ILIKE', value: '%cat%' }],
        },
      ],
    };
    component.reset(nested);
    fixture.detectChanges();

    expect(component.hasUnsupportedNestedGroups).toBeTrue();
    expect(component.isValid()).toBeTrue();
    expect(component.getFilter()).toEqual(nested);
    expect(summarizeFilter(nested, 'All')).toBe('1 nested group');

    component.replaceNestedFilter();
    expect(component.hasUnsupportedNestedGroups).toBeFalse();
    expect(component.getFilter()).toBeNull();
  });
});
