import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  DestroyRef,
  EventEmitter,
  Input,
  OnChanges,
  OnDestroy,
  OnInit,
  Output,
  SimpleChanges,
  inject,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import {
  AbstractControl,
  FormArray,
  FormControl,
  FormGroup,
  NonNullableFormBuilder,
  ReactiveFormsModule,
  ValidationErrors,
  Validators,
} from '@angular/forms';
import { Subject } from 'rxjs';
import { takeUntil } from 'rxjs/operators';
import { CustomField, SearchCondition, SearchFilter } from '../../../core/models';
import { ALL_MEDIA_TYPES, EntryStatus, MediaType } from '../../../core/models/enums';
import { coordinateBoxValidator, sanitizeCoordinateBox } from '../../utils/coordinates';
import { CUSTOM_FIELD_INTEGER_PATTERN } from '../../utils/custom-fields';
import { parseDatetimeLocalToMs, toDatetimeLocal } from '../../utils/datetime';
import { MEDIA_TYPE_OPTIONS } from '../../utils/entry-domain';
import { trimmedRequiredValidator } from '../../utils/validation';
import {
  buildFilterFieldCatalog,
  FilterFieldOption,
  FilterFieldType,
  getOperatorsForFilterFieldType,
  MEDIA_FILTER_FIELDS,
  STANDARD_FILTER_FIELDS,
} from './filter-group.utils';

interface ConditionRowMeta {
  fieldType: FilterFieldType | 'UNKNOWN' | null;
  operators: string[];
  deletedFieldName: string | null;
  deletedRawValue?: unknown;
  destroy$: Subject<void>;
}

type ConditionFormGroup = FormGroup<{
  field: FormControl<string>;
  operator: FormControl<string>;
  value: FormControl<unknown>;
}>;

type BboxCoordKey = 'min_lat' | 'max_lat' | 'min_lng' | 'max_lng';

const DEFAULT_OPERATORS: readonly string[] = ['=', '!='];
const ALL_ENTRY_STATUSES: readonly EntryStatus[] = Object.values(EntryStatus);

const MEDIA_TYPE_CODE_MAP: Readonly<Record<number, MediaType>> = {
  1: MediaType.Image,
  2: MediaType.Audio,
  3: MediaType.Video,
  4: MediaType.Generic,
};

const MEDIA_TYPE_ALIAS_MAP: Readonly<Record<string, MediaType>> = {
  image: MediaType.Image,
  img: MediaType.Image,
  images: MediaType.Image,
  audio: MediaType.Audio,
  aud: MediaType.Audio,
  video: MediaType.Video,
  vid: MediaType.Video,
  videos: MediaType.Video,
  generic: MediaType.Generic,
  gen: MediaType.Generic,
  other: MediaType.Generic,
  file: MediaType.Generic,
  files: MediaType.Generic,
  bin: MediaType.Generic,
  binary: MediaType.Generic,
};

const STATUS_CODE_MAP: Readonly<Record<number, EntryStatus>> = {
  0: EntryStatus.Ready,
  1: EntryStatus.Processing,
  2: EntryStatus.Error,
  3: EntryStatus.Deleting,
  4: EntryStatus.Queued,
};

function normalizeMediaTypeFilterValue(value: unknown): MediaType | '' {
  if (typeof value === 'number' && Number.isInteger(value)) {
    return MEDIA_TYPE_CODE_MAP[value] ?? '';
  }
  if (typeof value === 'string') {
    const normalized = value.trim().toLowerCase();
    return MEDIA_TYPE_ALIAS_MAP[normalized] ?? '';
  }
  return '';
}

function normalizeStatusFilterValue(value: unknown): EntryStatus | '' {
  if (typeof value === 'number' && Number.isInteger(value)) {
    return STATUS_CODE_MAP[value] ?? '';
  }
  if (typeof value === 'string') {
    const normalized = value.trim().toLowerCase() as EntryStatus;
    return ALL_ENTRY_STATUSES.includes(normalized) ? normalized : '';
  }
  return '';
}

function mediaTypeValidator(control: AbstractControl): ValidationErrors | null {
  return ALL_MEDIA_TYPES.includes(control.value) ? null : { invalidMediaType: true };
}

function statusValidator(control: AbstractControl): ValidationErrors | null {
  return ALL_ENTRY_STATUSES.includes(control.value) ? null : { invalidStatus: true };
}

function finiteNumberValidator(control: AbstractControl): ValidationErrors | null {
  const raw = control.value;
  if (raw === null || raw === undefined || String(raw).trim() === '') {
    return { required: true };
  }
  const num = Number(raw);
  return Number.isFinite(num) ? null : { invalidNumber: true };
}

function validDatetimeLocalValidator(control: AbstractControl): ValidationErrors | null {
  const raw = control.value;
  if (raw === null || raw === undefined || String(raw).trim() === '') {
    return { required: true };
  }
  return parseDatetimeLocalToMs(String(raw)) !== null ? null : { invalidDate: true };
}

@Component({
  selector: 'app-filter-group-editor',
  standalone: true,
  imports: [ReactiveFormsModule],
  templateUrl: './filter-group-editor.component.html',
  styleUrls: ['./filter-group-editor.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class FilterGroupEditorComponent implements OnInit, OnChanges, OnDestroy {
  private static nextEditorId = 0;

  @Input() customFields: readonly CustomField[] = [];
  @Input() initialFilter: SearchFilter | null | undefined = null;
  @Input() emptyHint = 'No filter rules set — all matching entry events will trigger this target.';

  @Output() filterChange = new EventEmitter<SearchFilter | null>();

  private readonly fb = inject(NonNullableFormBuilder);
  private readonly cdr = inject(ChangeDetectorRef);
  private readonly destroyRef = inject(DestroyRef);

  public readonly opSelectId = `filterGroupOp-${FilterGroupEditorComponent.nextEditorId++}`;
  protected readonly defaultOperators = DEFAULT_OPERATORS;
  protected readonly statusOptions = ALL_ENTRY_STATUSES;
  protected readonly mediaTypeOptions = MEDIA_TYPE_OPTIONS;
  protected readonly bboxInputs: ReadonlyArray<{
    key: BboxCoordKey;
    min: number;
    max: number;
    placeholder: string;
    ariaLabel: string;
  }> = [
    { key: 'min_lat', min: -90, max: 90, placeholder: 'Min Lat', ariaLabel: 'Minimum latitude' },
    { key: 'max_lat', min: -90, max: 90, placeholder: 'Max Lat', ariaLabel: 'Maximum latitude' },
    { key: 'min_lng', min: -180, max: 180, placeholder: 'Min Lng', ariaLabel: 'Minimum longitude' },
    { key: 'max_lng', min: -180, max: 180, placeholder: 'Max Lng', ariaLabel: 'Maximum longitude' },
  ];

  public form: FormGroup<{
    operator: FormControl<'and' | 'or'>;
    conditions: FormArray<ConditionFormGroup>;
  }> = this.fb.group({
    operator: this.fb.control<'and' | 'or'>('and', Validators.required),
    conditions: this.fb.array<ConditionFormGroup>([]),
  });
  public fieldCatalog: FilterFieldOption[] = [];
  public customFieldOptions: FilterFieldOption[] = [];
  public readonly mediaFieldOptions: ReadonlyArray<FilterFieldOption> = MEDIA_FILTER_FIELDS;
  public readonly standardFieldOptions: ReadonlyArray<FilterFieldOption> = STANDARD_FILTER_FIELDS;
  public rowMeta: ConditionRowMeta[] = [];
  public hasUnsupportedNestedGroups = false;

  private preservedNestedFilter: SearchFilter | null = null;
  private isHydrating = false;
  private initialized = false;

  ngOnInit(): void {
    this.rebuildCatalog();
    this.hydrateFilter(this.initialFilter ?? null);
    this.initialized = true;

    this.form.valueChanges.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => {
      if (!this.isHydrating) {
        this.filterChange.emit(this.getFilter());
      }
      this.cdr.markForCheck();
    });
  }

  ngOnChanges(changes: SimpleChanges): void {
    const initialFilterChanged =
      Boolean(changes['initialFilter']) && !changes['initialFilter'].firstChange;

    if (changes['customFields']) {
      this.rebuildCatalog();
      if (this.initialized && !initialFilterChanged) {
        this.refreshRowCatalogMetadata();
      }
    }
    if (initialFilterChanged) {
      this.hydrateFilter(this.initialFilter ?? null);
    }
  }

  get conditions(): FormArray<ConditionFormGroup> {
    return this.form.controls.conditions;
  }

  public reset(filter: SearchFilter | null = null): void {
    this.hydrateFilter(filter);
  }

  public isValid(): boolean {
    if (this.hasUnsupportedNestedGroups) {
      return true;
    }
    return this.form.valid && this.rowMeta.every((meta) => !meta.deletedFieldName);
  }

  public replaceNestedFilter(): void {
    this.hasUnsupportedNestedGroups = false;
    this.preservedNestedFilter = null;
    this.clearRows();
    this.form.controls.operator.setValue('and', { emitEvent: false });
    this.form.markAsDirty();
    this.filterChange.emit(null);
    this.cdr.markForCheck();
  }

  public markAllAsTouched(): void {
    this.form.markAllAsTouched();
    this.cdr.markForCheck();
  }

  public addCondition(): void {
    this.appendConditionRow(null);
    this.filterChange.emit(this.getFilter());
    this.cdr.markForCheck();
  }

  public removeCondition(index: number): void {
    const meta = this.rowMeta[index];
    if (meta) {
      meta.destroy$.next();
      meta.destroy$.complete();
      this.rowMeta.splice(index, 1);
    }
    this.conditions.removeAt(index, { emitEvent: false });
    if (!this.isHydrating) {
      this.filterChange.emit(this.getFilter());
    }
    this.cdr.markForCheck();
  }

  public clearConditions(): void {
    this.clearRows();
    this.form.controls.operator.setValue('and', { emitEvent: false });
    if (!this.isHydrating) {
      this.filterChange.emit(null);
    }
    this.cdr.markForCheck();
  }

  public getFilter(): SearchFilter | null {
    if (this.hasUnsupportedNestedGroups) {
      return this.preservedNestedFilter;
    }
    const raw = this.form.getRawValue();

    if (!raw.conditions || raw.conditions.length === 0) {
      return null;
    }

    const built: SearchCondition[] = [];
    raw.conditions.forEach((row, index) => {
      const field = (row.field || '').trim();
      if (!field) {
        return;
      }
      const meta = this.rowMeta[index];
      const fieldType = meta?.fieldType;
      const converted =
        meta?.deletedFieldName && meta.deletedRawValue !== undefined
          ? meta.deletedRawValue
          : this.coerceConditionValue(fieldType, row.operator, row.value);
      if (converted !== undefined) {
        built.push({ field, operator: row.operator, value: converted });
      }
    });

    if (built.length === 0) {
      return null;
    }

    return {
      operator: raw.operator === 'or' ? 'or' : 'and',
      conditions: built,
    };
  }

  public getBboxCoord(index: number, key: BboxCoordKey): string | number {
    const val = this.conditions.at(index)?.controls.value.value;
    if (val && typeof val === 'object') {
      const coord = (val as Record<string, unknown>)[key];
      if (coord !== undefined && coord !== null) {
        return coord as string | number;
      }
    }
    return '';
  }

  public setBboxCoord(index: number, key: BboxCoordKey, event: Event): void {
    const input = event.target as HTMLInputElement;
    const ctrl = this.conditions.at(index)?.controls.value;
    const current = (ctrl?.value && typeof ctrl.value === 'object' ? ctrl.value : {}) as Record<
      string,
      unknown
    >;
    const trimmed = input.value.trim();
    ctrl?.setValue({
      ...current,
      [key]: trimmed === '' ? null : trimmed,
    });
    ctrl?.markAsTouched();
  }

  private rebuildCatalog(): void {
    this.fieldCatalog = buildFilterFieldCatalog(this.customFields);
    this.customFieldOptions = this.fieldCatalog.filter((f) => f.group === 'Custom Fields');
  }

  private hydrateFilter(filter: SearchFilter | null): void {
    this.isHydrating = true;
    try {
      this.clearRows();
      if (filter?.groups?.length) {
        this.hasUnsupportedNestedGroups = true;
        this.preservedNestedFilter = filter;
        this.form.markAsPristine();
        return;
      }
      this.hasUnsupportedNestedGroups = false;
      this.preservedNestedFilter = null;
      const op = filter?.operator?.toLowerCase() === 'or' ? 'or' : 'and';
      this.form.controls.operator.setValue(op, { emitEvent: false });

      if (filter?.conditions?.length) {
        filter.conditions.forEach((cond) => this.appendConditionRow(cond));
      }
      this.form.markAsPristine();
    } finally {
      this.isHydrating = false;
      this.cdr.markForCheck();
    }
  }

  private clearRows(): void {
    this.rowMeta.forEach((meta) => {
      meta.destroy$.next();
      meta.destroy$.complete();
    });
    this.rowMeta = [];
    this.conditions.clear({ emitEvent: false });
  }

  private appendConditionRow(seed: SearchCondition | null): void {
    const catalogOpt = seed ? this.fieldCatalog.find((f) => f.name === seed.field) : undefined;
    const isDeleted = Boolean(seed && seed.field && !catalogOpt);
    const initialFieldType = catalogOpt?.type ?? (isDeleted ? 'UNKNOWN' : null);
    const baseOperators = getOperatorsForFilterFieldType(initialFieldType);
    const initialOperators =
      isDeleted && seed && !baseOperators.includes(seed.operator)
        ? [seed.operator, ...baseOperators]
        : baseOperators;

    const preservesRawDeleted =
      isDeleted && seed !== null && seed.value !== null && typeof seed.value === 'object';

    const meta: ConditionRowMeta = {
      fieldType: initialFieldType,
      operators: initialOperators,
      deletedFieldName: isDeleted && seed ? seed.field : null,
      deletedRawValue: preservesRawDeleted && seed ? seed.value : undefined,
      destroy$: new Subject<void>(),
    };

    const matchedOp = seed
      ? initialOperators.find((op) => op.toLowerCase() === seed.operator.toLowerCase())
      : undefined;
    const initialOp = matchedOp ?? (initialOperators[0] || '=');
    const initialVal = seed
      ? preservesRawDeleted
        ? JSON.stringify(seed.value)
        : this.formatInitialValue(initialFieldType, seed.value)
      : '';

    const group: ConditionFormGroup = this.fb.group({
      field: this.fb.control(seed?.field ?? '', Validators.required),
      operator: this.fb.control(initialOp, Validators.required),
      value: new FormControl<unknown>(initialVal, {
        nonNullable: false,
        validators: this.validatorsForType(initialFieldType),
      }),
    });
    if (preservesRawDeleted) {
      group.controls.value.disable({ emitEvent: false });
    }

    group.controls.field.valueChanges
      .pipe(takeUntil(meta.destroy$))
      .subscribe((selectedName: string) => {
        const idx = this.conditions.controls.indexOf(group);
        if (idx === -1) return;
        const row = this.rowMeta[idx];
        const opt = selectedName
          ? this.fieldCatalog.find((f) => f.name === selectedName)
          : undefined;
        row.deletedFieldName = null;
        row.deletedRawValue = undefined;
        row.fieldType = opt ? opt.type : null;
        row.operators = getOperatorsForFilterFieldType(row.fieldType);

        group.controls.operator.setValue(row.operators[0] || '=', { emitEvent: false });

        const valCtrl = group.controls.value;
        valCtrl.enable({ emitEvent: false });
        valCtrl.setValidators(this.validatorsForType(row.fieldType));
        if (row.fieldType === 'COORDINATE') {
          valCtrl.setValue(
            { min_lat: '', max_lat: '', min_lng: '', max_lng: '' },
            { emitEvent: false },
          );
        } else if (row.fieldType === 'BOOLEAN') {
          valCtrl.setValue('true', { emitEvent: false });
        } else if (row.fieldType === 'STATUS') {
          valCtrl.setValue(EntryStatus.Ready, { emitEvent: false });
        } else if (row.fieldType === 'MEDIA_TYPE') {
          valCtrl.setValue(MediaType.Image, { emitEvent: false });
        } else {
          valCtrl.setValue('', { emitEvent: false });
        }
        valCtrl.updateValueAndValidity({ emitEvent: false, onlySelf: true });
      });

    this.conditions.push(group, { emitEvent: false });
    this.rowMeta.push(meta);
  }

  private validatorsForType(fieldType: string | null) {
    switch (fieldType) {
      case 'COORDINATE':
        return [coordinateBoxValidator];
      case 'INTEGER':
        return [Validators.required, Validators.pattern(CUSTOM_FIELD_INTEGER_PATTERN)];
      case 'REAL':
        return [finiteNumberValidator];
      case 'TIMESTAMP':
        return [validDatetimeLocalValidator];
      case 'MEDIA_TYPE':
        return [mediaTypeValidator];
      case 'STATUS':
        return [statusValidator];
      case 'TEXT':
        return [trimmedRequiredValidator];
      default:
        return [Validators.required];
    }
  }

  private formatInitialValue(fieldType: string | null, value: unknown): unknown {
    if (fieldType === 'COORDINATE') {
      if (value && typeof value === 'object') {
        const b = value as Record<string, unknown>;
        return {
          min_lat: b['min_lat'] ?? '',
          max_lat: b['max_lat'] ?? '',
          min_lng: b['min_lng'] ?? '',
          max_lng: b['max_lng'] ?? '',
        };
      }
      return { min_lat: '', max_lat: '', min_lng: '', max_lng: '' };
    }
    if (fieldType === 'MEDIA_TYPE') {
      return normalizeMediaTypeFilterValue(value);
    }
    if (fieldType === 'STATUS') {
      return normalizeStatusFilterValue(value);
    }
    if (fieldType === 'BOOLEAN') {
      return value === true || value === 'true' || value === 1 ? 'true' : 'false';
    }
    if (fieldType === 'TIMESTAMP' && typeof value === 'number' && Number.isFinite(value)) {
      return toDatetimeLocal(value, 'seconds');
    }
    return value ?? '';
  }

  private coerceConditionValue(
    fieldType: FilterFieldType | 'UNKNOWN' | null | undefined,
    operator: string,
    raw: unknown,
  ): unknown {
    if (fieldType === 'COORDINATE' && operator === 'in_box') {
      return sanitizeCoordinateBox(raw) ?? undefined;
    }

    if (fieldType === 'BOOLEAN') {
      return raw === true || raw === 'true' || raw === 1;
    }

    if (fieldType === 'TIMESTAMP') {
      if (typeof raw === 'number' && Number.isFinite(raw)) {
        return raw;
      }
      const ms = parseDatetimeLocalToMs(String(raw ?? ''));
      return ms !== null ? ms : undefined;
    }

    if (fieldType === 'INTEGER' || fieldType === 'REAL') {
      const str = String(raw ?? '').trim();
      if (!str) {
        return undefined;
      }
      const num = Number(str);
      return Number.isFinite(num) ? num : undefined;
    }

    if (typeof raw === 'boolean' || typeof raw === 'number') {
      return raw;
    }

    const str = String(raw ?? '');
    return str.trim() === '' ? undefined : str;
  }

  private refreshRowCatalogMetadata(): void {
    this.conditions.controls.forEach((ctrl, idx) => {
      const meta = this.rowMeta[idx];
      if (!meta) return;
      const fieldName = ctrl.controls.field.value;
      if (!fieldName) return;
      const opt = this.fieldCatalog.find((f) => f.name === fieldName);
      if (opt) {
        const wasDeleted = meta.deletedFieldName !== null;
        const preservedRaw = meta.deletedRawValue;
        const prevType = meta.fieldType;
        meta.deletedFieldName = null;
        meta.deletedRawValue = undefined;
        meta.fieldType = opt.type;
        meta.operators = getOperatorsForFilterFieldType(opt.type);

        if (!meta.operators.includes(ctrl.controls.operator.value)) {
          ctrl.controls.operator.setValue(meta.operators[0] || '=', { emitEvent: false });
        }

        const valCtrl = ctrl.controls.value;
        valCtrl.enable({ emitEvent: false });
        valCtrl.setValidators(this.validatorsForType(opt.type));
        if (wasDeleted || prevType !== opt.type) {
          valCtrl.setValue(this.formatInitialValue(opt.type, preservedRaw ?? valCtrl.value), {
            emitEvent: false,
          });
        }
        valCtrl.updateValueAndValidity({ emitEvent: false, onlySelf: true });
      } else {
        meta.deletedFieldName = fieldName;
      }
    });
    this.form.updateValueAndValidity({ emitEvent: false });
    this.cdr.markForCheck();
  }

  ngOnDestroy(): void {
    this.clearRows();
  }
}
