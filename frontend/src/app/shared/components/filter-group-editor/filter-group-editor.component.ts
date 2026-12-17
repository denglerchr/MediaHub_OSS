import { CommonModule } from '@angular/common';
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
  FormBuilder,
  FormGroup,
  ReactiveFormsModule,
  ValidationErrors,
  Validators,
} from '@angular/forms';
import { Subject } from 'rxjs';
import { takeUntil } from 'rxjs/operators';
import { ContentType, CustomField, SearchCondition, SearchFilter } from '../../../core/models';
import { EntryStatus } from '../../../core/models/enums';
import { coordinateBoxValidator } from '../../utils/coordinates';
import { parseDatetimeLocalToMs, toDatetimeLocal } from '../../utils/datetime';
import {
  buildFilterFieldCatalog,
  FilterFieldOption,
  getOperatorsForFilterFieldType,
} from './filter-group.utils';

interface ConditionRowMeta {
  fieldType: string | null;
  operators: string[];
  deletedFieldName: string | null;
  deletedRawValue?: unknown;
  destroy$: Subject<void>;
}

const INTEGER_PATTERN = /^-?\d+$/;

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
  imports: [CommonModule, ReactiveFormsModule],
  templateUrl: './filter-group-editor.component.html',
  styleUrls: ['./filter-group-editor.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class FilterGroupEditorComponent implements OnInit, OnChanges, OnDestroy {
  private static nextEditorId = 0;

  @Input() contentType: ContentType | string | undefined;
  @Input() customFields: readonly CustomField[] = [];
  @Input() initialFilter: SearchFilter | null | undefined = null;
  @Input() emptyHint = 'No filter rules set — all matching entry events will trigger this target.';

  @Output() filterChange = new EventEmitter<SearchFilter | null>();

  public readonly opSelectId = `filterGroupOp-${FilterGroupEditorComponent.nextEditorId++}`;
  public form: FormGroup;
  public fieldCatalog: FilterFieldOption[] = [];
  public customFieldOptions: FilterFieldOption[] = [];
  public mediaFieldOptions: FilterFieldOption[] = [];
  public standardFieldOptions: FilterFieldOption[] = [];
  public rowMeta: ConditionRowMeta[] = [];

  private isHydrating = false;
  private readonly destroyRef = inject(DestroyRef);

  constructor(
    private fb: FormBuilder,
    private cdr: ChangeDetectorRef,
  ) {
    this.form = this.fb.group({
      operator: ['and', Validators.required],
      conditions: this.fb.array([]),
    });
  }

  ngOnInit(): void {
    this.rebuildCatalog();
    this.hydrateFilter(this.initialFilter ?? null);

    this.form.valueChanges.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => {
      if (!this.isHydrating) {
        this.filterChange.emit(this.getFilter());
      }
      this.cdr.markForCheck();
    });
  }

  ngOnChanges(changes: SimpleChanges): void {
    if (changes['contentType'] || changes['customFields']) {
      this.rebuildCatalog();
      if (!changes['contentType']?.firstChange && !changes['customFields']?.firstChange) {
        this.refreshRowCatalogMetadata();
      }
    }
    if (changes['initialFilter'] && !changes['initialFilter'].firstChange) {
      this.hydrateFilter(this.initialFilter ?? null);
    }
  }

  get conditions(): FormArray {
    return this.form.get('conditions') as FormArray;
  }

  public reset(filter: SearchFilter | null = null): void {
    this.hydrateFilter(filter);
  }

  public isValid(): boolean {
    return this.form.valid && this.rowMeta.every((meta) => !meta.deletedFieldName);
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
    this.conditions.removeAt(index);
    if (!this.isHydrating) {
      this.filterChange.emit(this.getFilter());
    }
    this.cdr.markForCheck();
  }

  public clearConditions(): void {
    this.clearRows();
    this.form.get('operator')?.setValue('and', { emitEvent: false });
    if (!this.isHydrating) {
      this.filterChange.emit(null);
    }
    this.cdr.markForCheck();
  }

  public getFilter(): SearchFilter | null {
    const raw = this.form.getRawValue() as {
      operator: string;
      conditions: Array<{ field: string; operator: string; value: unknown }>;
    };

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

  public getBboxCoord(
    index: number,
    key: 'min_lat' | 'max_lat' | 'min_lng' | 'max_lng',
  ): string | number {
    const val = this.conditions.at(index)?.get('value')?.value;
    if (val && typeof val === 'object') {
      const coord = (val as Record<string, unknown>)[key];
      if (coord !== undefined && coord !== null) {
        return coord as string | number;
      }
    }
    return '';
  }

  public setBboxCoord(
    index: number,
    key: 'min_lat' | 'max_lat' | 'min_lng' | 'max_lng',
    event: Event,
  ): void {
    const input = event.target as HTMLInputElement;
    const ctrl = this.conditions.at(index)?.get('value');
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

  trackByIndex(index: number): number {
    return index;
  }

  private rebuildCatalog(): void {
    this.fieldCatalog = buildFilterFieldCatalog(this.contentType, this.customFields);
    this.customFieldOptions = this.fieldCatalog.filter((f) => f.group === 'Custom Fields');
    this.mediaFieldOptions = this.fieldCatalog.filter((f) => f.group === 'Media Fields');
    this.standardFieldOptions = this.fieldCatalog.filter((f) => f.group === 'Standard Fields');
  }

  private hydrateFilter(filter: SearchFilter | null): void {
    this.isHydrating = true;
    try {
      this.clearRows();
      const op = filter?.operator?.toLowerCase() === 'or' ? 'or' : 'and';
      this.form.get('operator')?.setValue(op, { emitEvent: false });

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

    const initialOp =
      seed && initialOperators.includes(seed.operator) ? seed.operator : initialOperators[0] || '=';
    const initialVal = seed
      ? preservesRawDeleted
        ? JSON.stringify(seed.value)
        : this.formatInitialValue(initialFieldType, seed.value)
      : '';

    const group = this.fb.group({
      field: [seed?.field ?? '', Validators.required],
      operator: [initialOp, Validators.required],
      value: this.fb.control<unknown>(initialVal, this.validatorsForType(initialFieldType)),
    });
    if (preservesRawDeleted) {
      group.get('value')?.disable({ emitEvent: false });
    }

    group
      .get('field')
      ?.valueChanges.pipe(takeUntil(meta.destroy$))
      .subscribe((selectedName: string | null) => {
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

        group.get('operator')?.setValue(row.operators[0] || '=', { emitEvent: false });

        const valCtrl = group.get('value');
        valCtrl?.enable({ emitEvent: false });
        valCtrl?.setValidators(this.validatorsForType(row.fieldType));
        if (row.fieldType === 'COORDINATE') {
          valCtrl?.setValue({ min_lat: '', max_lat: '', min_lng: '', max_lng: '' });
        } else if (row.fieldType === 'BOOLEAN') {
          valCtrl?.setValue('true');
        } else if (row.fieldType === 'STATUS') {
          valCtrl?.setValue(EntryStatus.Ready);
        } else {
          valCtrl?.setValue('');
        }
        valCtrl?.updateValueAndValidity();
      });

    this.conditions.push(group, { emitEvent: false });
    this.rowMeta.push(meta);
  }

  private validatorsForType(fieldType: string | null) {
    switch (fieldType) {
      case 'COORDINATE':
        return [coordinateBoxValidator];
      case 'INTEGER':
        return [Validators.required, Validators.pattern(INTEGER_PATTERN)];
      case 'REAL':
        return [finiteNumberValidator];
      case 'TIMESTAMP':
        return [validDatetimeLocalValidator];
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
    if (fieldType === 'BOOLEAN') {
      return value === true || value === 'true' || value === 1 ? 'true' : 'false';
    }
    if (fieldType === 'TIMESTAMP' && typeof value === 'number' && Number.isFinite(value)) {
      return toDatetimeLocal(value, 'seconds');
    }
    return value ?? '';
  }

  private coerceConditionValue(
    fieldType: string | null | undefined,
    operator: string,
    raw: unknown,
  ): unknown {
    if (fieldType === 'COORDINATE' && operator === 'in_box') {
      if (!raw || typeof raw !== 'object') {
        return undefined;
      }
      const box = raw as Record<string, unknown>;
      const rawCoords = [box['min_lat'], box['max_lat'], box['min_lng'], box['max_lng']];
      if (rawCoords.some((v) => v === null || v === undefined || String(v).trim() === '')) {
        return undefined;
      }
      const min_lat = Number(box['min_lat']);
      const max_lat = Number(box['max_lat']);
      const min_lng = Number(box['min_lng']);
      const max_lng = Number(box['max_lng']);
      if (
        !Number.isFinite(min_lat) ||
        !Number.isFinite(max_lat) ||
        !Number.isFinite(min_lng) ||
        !Number.isFinite(max_lng)
      ) {
        return undefined;
      }
      return { min_lat, max_lat, min_lng, max_lng };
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
      const fieldName = String(ctrl.get('field')?.value ?? '');
      if (!fieldName) return;
      const opt = this.fieldCatalog.find((f) => f.name === fieldName);
      if (opt) {
        meta.deletedFieldName = null;
        meta.deletedRawValue = undefined;
        meta.fieldType = opt.type;
        meta.operators = getOperatorsForFilterFieldType(opt.type);
        ctrl.get('value')?.enable({ emitEvent: false });
      } else {
        meta.deletedFieldName = fieldName;
      }
    });
    this.cdr.markForCheck();
  }

  ngOnDestroy(): void {
    this.clearRows();
  }
}
