import { ComponentFixture, TestBed } from '@angular/core/testing';
import { SyncStaticFieldsEditorComponent } from './sync-static-fields-editor.component';

describe('SyncStaticFieldsEditorComponent', () => {
  let fixture: ComponentFixture<SyncStaticFieldsEditorComponent>;
  let component: SyncStaticFieldsEditorComponent;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [SyncStaticFieldsEditorComponent],
    }).compileComponents();

    fixture = TestBed.createComponent(SyncStaticFieldsEditorComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('seeds typed values from initial object and round-trips payload types', () => {
    component.reset({
      site: 'plant-1',
      priority: 4,
      ratio: 0.75,
      active: true,
      origin: { latitude: 48.1, longitude: 11.5 },
    });
    fixture.detectChanges();

    expect(component.rowsArray.length).toBe(5);
    expect(component.isValid()).toBeTrue();
    expect(component.getStaticFields()).toEqual({
      site: 'plant-1',
      priority: 4,
      ratio: 0.75,
      active: true,
      origin: { latitude: 48.1, longitude: 11.5 },
    });
  });

  it('rejects reserved keys, duplicate keys, and invalid integers/coordinates', () => {
    component.addRow('filename', 'TEXT', 'bad');
    expect(component.isValid()).toBeFalse();
    expect(component.rowError(0)).toContain('reserved');

    component.removeRow(0);
    component.addRow('site', 'INTEGER', '1.5');
    expect(component.isValid()).toBeFalse();
    expect(component.rowError(0)).toContain('whole integer');

    component.rowsArray.at(0).patchValue({ type: 'TEXT', value: 'a' });
    component.addRow('site', 'TEXT', 'b');
    expect(component.isValid()).toBeFalse();
    expect(component.rowError(0)).toContain('Duplicate');
    expect(component.rowError(1)).toContain('Duplicate');

    component.removeRow(1);
    expect(component.isValid()).toBeTrue();
  });

  it('renders validation errors under OnPush when markAllAsTouched() is called imperatively', () => {
    component.addRow('', 'TEXT', 'value');
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.form-error')).toBeNull();

    component.markAllAsTouched();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.form-error')?.textContent).toContain(
      'Field key is required.',
    );
  });
});
