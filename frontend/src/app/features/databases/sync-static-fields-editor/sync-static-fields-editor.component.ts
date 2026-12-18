import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  effect,
  inject,
  input,
} from '@angular/core';
import {
  AbstractControl,
  FormArray,
  FormControl,
  FormGroup,
  NonNullableFormBuilder,
  ReactiveFormsModule,
  ValidationErrors,
} from '@angular/forms';
import { CustomFieldType } from '../../../core/models';
import { isCoordinate, sanitizeCoordinate } from '../../../shared/utils/coordinates';
import { CUSTOM_FIELD_INTEGER_PATTERN } from '../../../shared/utils/custom-fields';
import {
  CUSTOM_FIELD_NAME_MAX_LENGTH,
  isReservedCustomFieldName,
} from '../../../shared/utils/validation';

export type StaticFieldRowForm = FormGroup<{
  key: FormControl<string>;
  type: FormControl<CustomFieldType>;
  value: FormControl<string>;
  lat: FormControl<string>;
  lng: FormControl<string>;
}>;

function validateStaticFieldRowValue(
  raw: {
    key: string;
    type: CustomFieldType;
    value: string;
    lat: string;
    lng: string;
  },
  counts: Map<string, number>,
): string | null {
  const key = raw.key.trim();
  if (!key) {
    return 'Field key is required.';
  }
  if (key.length > CUSTOM_FIELD_NAME_MAX_LENGTH) {
    return `Field key cannot exceed ${CUSTOM_FIELD_NAME_MAX_LENGTH} characters.`;
  }
  if (isReservedCustomFieldName(key)) {
    return `Field key '${key}' is reserved and cannot be used in static_fields.`;
  }
  if ((counts.get(key) ?? 0) > 1) {
    return `Duplicate static field key '${key}'.`;
  }

  switch (raw.type) {
    case 'INTEGER': {
      const str = String(raw.value ?? '').trim();
      if (!str || !CUSTOM_FIELD_INTEGER_PATTERN.test(str)) {
        return 'Enter a valid whole integer.';
      }
      return null;
    }
    case 'REAL': {
      const str = String(raw.value ?? '').trim();
      if (!str || !Number.isFinite(Number(str))) {
        return 'Enter a valid finite number.';
      }
      return null;
    }
    case 'COORDINATE': {
      const coord = sanitizeCoordinate({ latitude: raw.lat, longitude: raw.lng });
      if (!coord) {
        return 'Enter valid latitude (-90..90) and longitude (-180..180).';
      }
      return null;
    }
    default:
      return null;
  }
}

function staticFieldsArrayValidator(control: AbstractControl): ValidationErrors | null {
  const arr = control as FormArray<StaticFieldRowForm>;
  if (!arr.controls || arr.controls.length === 0) {
    return null;
  }

  const counts = new Map<string, number>();
  const raws = arr.controls.map((row) => row.getRawValue());
  for (const raw of raws) {
    const key = raw.key.trim();
    if (key) {
      counts.set(key, (counts.get(key) ?? 0) + 1);
    }
  }

  const rowErrors = raws.map((raw) => validateStaticFieldRowValue(raw, counts));
  return rowErrors.some((err) => err !== null) ? { rowErrors } : null;
}

@Component({
  selector: 'app-sync-static-fields-editor',
  standalone: true,
  imports: [ReactiveFormsModule],
  templateUrl: './sync-static-fields-editor.component.html',
  styleUrls: ['../shared/outbound-modal.css', './sync-static-fields-editor.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SyncStaticFieldsEditorComponent {
  private readonly fb = inject(NonNullableFormBuilder);
  private readonly cdr = inject(ChangeDetectorRef);

  readonly initialFields = input<Record<string, unknown> | null>(null);

  public readonly staticFieldTypes: readonly CustomFieldType[] = [
    'TEXT',
    'INTEGER',
    'REAL',
    'BOOLEAN',
    'COORDINATE',
  ];

  public readonly rowsArray: FormArray<StaticFieldRowForm> = this.fb.array<StaticFieldRowForm>([], {
    validators: [staticFieldsArrayValidator],
  });

  constructor() {
    effect(() => {
      this.reset(this.initialFields());
    });
  }

  public reset(initial: Record<string, unknown> | null = null): void {
    this.rowsArray.clear({ emitEvent: false });
    if (initial) {
      Object.entries(initial).forEach(([k, v]) => this.addSeededField(k, v));
    }
    this.rowsArray.updateValueAndValidity({ emitEvent: false });
    this.rowsArray.markAsPristine();
    this.rowsArray.markAsUntouched();
    this.cdr.markForCheck();
  }

  public addRow(key = '', type: CustomFieldType = 'TEXT', value = '', lat = '', lng = ''): void {
    const row = this.fb.group({
      key: [key],
      type: [type],
      value: [type === 'BOOLEAN' && !value ? 'true' : value],
      lat: [lat],
      lng: [lng],
    });
    this.rowsArray.push(row);
    this.cdr.markForCheck();
  }

  public removeRow(index: number): void {
    this.rowsArray.removeAt(index);
    this.cdr.markForCheck();
  }

  public onTypeChange(index: number): void {
    const row = this.rowsArray.at(index);
    if (!row) return;
    const type = row.controls.type.value;
    if (type === 'BOOLEAN') {
      row.patchValue({ value: 'true', lat: '', lng: '' });
    } else if (type === 'COORDINATE') {
      row.patchValue({ value: '' });
    } else {
      row.patchValue({ value: '', lat: '', lng: '' });
    }
    this.cdr.markForCheck();
  }

  public rowError(index: number): string | null {
    const errs = this.rowsArray.errors?.['rowErrors'] as Array<string | null> | undefined;
    return errs?.[index] ?? null;
  }

  public isValid(): boolean {
    return this.rowsArray.valid;
  }

  public markAllAsTouched(): void {
    this.rowsArray.markAllAsTouched();
    this.cdr.markForCheck();
  }

  public getStaticFields(): Record<string, unknown> {
    const out: Record<string, unknown> = {};
    for (const rowCtrl of this.rowsArray.controls) {
      const row = rowCtrl.getRawValue();
      const key = row.key.trim();
      if (!key) continue;

      switch (row.type) {
        case 'BOOLEAN':
          out[key] = row.value === 'true';
          break;
        case 'INTEGER':
        case 'REAL':
          out[key] = Number(String(row.value).trim());
          break;
        case 'COORDINATE':
          out[key] = sanitizeCoordinate({ latitude: row.lat, longitude: row.lng });
          break;
        default:
          out[key] = String(row.value ?? '');
          break;
      }
    }
    return out;
  }

  private addSeededField(key: string, val: unknown): void {
    if (typeof val === 'boolean') {
      this.addRow(key, 'BOOLEAN', val ? 'true' : 'false');
      return;
    }
    if (typeof val === 'number') {
      const type: CustomFieldType = Number.isInteger(val) ? 'INTEGER' : 'REAL';
      this.addRow(key, type, String(val));
      return;
    }
    if (isCoordinate(val)) {
      this.addRow(key, 'COORDINATE', '', String(val.latitude), String(val.longitude));
      return;
    }
    this.addRow(key, 'TEXT', val == null ? '' : String(val));
  }
}
