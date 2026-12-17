import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ContentType, CustomField, SearchFilter } from '../../../core/models';
import { FilterGroupEditorComponent } from './filter-group-editor.component';
import { summarizeFilter, validateWebhookHeaderEntry } from './filter-group.utils';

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
    component.contentType = ContentType.Video;
    component.customFields = customFields;
    fixture.detectChanges();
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

  it('validates webhook header names and rejects reserved or CR/LF values', () => {
    expect(validateWebhookHeaderEntry('X-Hook-Token', 'abc123')).toBeNull();
    expect(validateWebhookHeaderEntry('webhook-id', 'abc')).toContain('reserved');
    expect(validateWebhookHeaderEntry('X-Test', 'a\r\nb')).toContain('CR or LF');
    expect(validateWebhookHeaderEntry('Invalid Header', 'x')).toContain('Invalid HTTP header');
  });
});
