import { CommonModule } from '@angular/common';
import {
  Component,
  Input,
  Output,
  EventEmitter,
  OnChanges,
  SimpleChanges,
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  DestroyRef,
  OnInit,
  OnDestroy,
  inject,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import {
  FormBuilder,
  FormGroup,
  FormArray,
  Validators,
  AbstractControl,
  ReactiveFormsModule,
} from '@angular/forms';
import { Subject } from 'rxjs';
import { takeUntil } from 'rxjs/operators';
import { SearchFilter, SearchCondition } from '../../../core/models';
import { EntryStatus, MediaType } from '../../../core/models/enums';
import { DatetimeDefaultDirective } from '../../../shared/directives/datetime-default.directive';
import { coordinateBoxValidator, sanitizeCoordinateBox } from '../../../shared/utils/coordinates';
import { CUSTOM_FIELD_INTEGER_PATTERN } from '../../../shared/utils/custom-fields';
import { MEDIA_TYPE_OPTIONS } from '../../../shared/utils/entry-domain';
import {
  AvailableFilter,
  DEFAULT_SORT_OPTIONS,
  EMPTY_FILTER_STATE,
  FilterChipDescriptor,
  SerializedCustomFilterRow,
  SerializedFilterState,
  TimestampSortField,
  compileFilterState,
  isTimestampSortField,
} from './entry-query.utils';

export type { AvailableFilter, FilterChipDescriptor, SerializedFilterState };

export interface FilterChangedEvent {
  filter: SearchFilter | undefined;
  conditions: SearchCondition[];
  limit: number;
  sortField: TimestampSortField;
  sortDirection: 'asc' | 'desc';
  state: SerializedFilterState;
  chips: FilterChipDescriptor[];
}

interface FilterRowMeta {
  fieldType: string | null;
  operators: string[];
  destroy$: Subject<void>;
}

@Component({
  selector: 'app-entry-filter',
  templateUrl: './entry-filter.component.html',
  styleUrls: ['./entry-filter.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
  standalone: true,
  imports: [CommonModule, ReactiveFormsModule, DatetimeDefaultDirective],
})
export class EntryFilterComponent implements OnInit, OnChanges, OnDestroy {
  @Input() availableFilters: AvailableFilter[] = [];
  @Input() filterState: SerializedFilterState = EMPTY_FILTER_STATE;
  @Input() sortField: TimestampSortField = 'timestamp';
  @Input() sortDirection: 'asc' | 'desc' = 'desc';
  @Input() sortFieldOptions: ReadonlyArray<{ value: TimestampSortField; label: string }> =
    DEFAULT_SORT_OPTIONS;
  @Input() isCollapsed = true;
  @Input() isLoading = false;
  @Input() defaultLimit = 200;

  @Output() filterApplied = new EventEmitter<FilterChangedEvent>();
  @Output() activeFiltersCountChange = new EventEmitter<number>();
  @Output() isCollapsedChange = new EventEmitter<boolean>();

  public filterForm: FormGroup;
  public filterRows: FilterRowMeta[] = [];
  public activeFiltersCount = 0;

  public readonly MediaType = MediaType;
  public readonly mediaTypeOptions = MEDIA_TYPE_OPTIONS;
  public readonly statusOptions = Object.values(EntryStatus);
  public readonly bboxInputs: ReadonlyArray<{
    key: 'min_lat' | 'max_lat' | 'min_lng' | 'max_lng';
    min: number;
    max: number;
    placeholder: string;
    title: string;
  }> = [
    { key: 'min_lat', min: -90, max: 90, placeholder: 'Min Lat', title: 'Min Latitude (-90 to 90)' },
    { key: 'max_lat', min: -90, max: 90, placeholder: 'Max Lat', title: 'Max Latitude (-90 to 90)' },
    {
      key: 'min_lng',
      min: -180,
      max: 180,
      placeholder: 'Min Lng',
      title: 'Min Longitude (-180 to 180)',
    },
    {
      key: 'max_lng',
      min: -180,
      max: 180,
      placeholder: 'Max Lng',
      title: 'Max Longitude (-180 to 180)',
    },
  ];

  private readonly destroyRef = inject(DestroyRef);
  private inOnChanges = false;
  private isDestroyed = false;

  constructor(
    private fb: FormBuilder,
    private cdr: ChangeDetectorRef,
  ) {
    this.filterForm = this.fb.group({
      mediaTypeFilter: [''],
      limitPerPage: [
        200,
        [Validators.required, Validators.min(1), Validators.max(999), Validators.pattern(/^\d+$/)],
      ],
      tstart: [''],
      tend: [''],
      sortField: ['timestamp'],
      sortDirection: ['desc'],
      customFilters: this.fb.array([]),
    });
  }

  ngOnInit(): void {
    this.filterForm.valueChanges.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => {
      this.recomputeActiveFilters();
      this.cdr.markForCheck();
    });
  }

  ngOnChanges(changes: SimpleChanges): void {
    if (changes['defaultLimit'] && changes['defaultLimit'].currentValue) {
      const lim = Number(changes['defaultLimit'].currentValue);
      if (Number.isFinite(lim) && lim >= 1 && lim <= 999) {
        this.filterForm.get('limitPerPage')?.setValue(Math.trunc(lim), { emitEvent: false });
      }
    }
    if (changes['filterState'] || (changes['availableFilters'] && !changes['availableFilters'].firstChange)) {
      this.inOnChanges = true;
      try {
        this.syncFormFromState(this.filterState ?? EMPTY_FILTER_STATE);
        this.cdr.markForCheck();
      } finally {
        this.inOnChanges = false;
      }
    }
    if (changes['sortField'] || changes['sortDirection']) {
      this.inOnChanges = true;
      try {
        this.filterForm.patchValue(
          {
            sortField: this.sortField ?? 'timestamp',
            sortDirection: this.sortDirection ?? 'desc',
          },
          { emitEvent: false },
        );
        this.recomputeActiveFilters();
        this.cdr.markForCheck();
      } finally {
        this.inOnChanges = false;
      }
    }
  }

  public toggleSortDirection(): void {
    const ctrl = this.filterForm.get('sortDirection');
    if (!ctrl) return;
    ctrl.setValue(ctrl.value === 'desc' ? 'asc' : 'desc');
  }

  toggleCollapse(): void {
    this.isCollapsed = !this.isCollapsed;
    this.isCollapsedChange.emit(this.isCollapsed);
    this.cdr.markForCheck();
  }

  private recomputeActiveFilters(): void {
    let count = 0;
    const formValue = this.filterForm.value;

    if (formValue.mediaTypeFilter) count++;
    if (formValue.tstart) count++;
    if (formValue.tend) count++;
    if (
      (formValue.sortField || 'timestamp') !== 'timestamp' ||
      (formValue.sortDirection || 'desc') !== 'desc'
    ) {
      count++;
    }

    formValue.customFilters.forEach((filter: { field?: string; value?: unknown }) => {
      if (filter.field && filter.value !== null && filter.value !== undefined) {
        if (typeof filter.value === 'object' && 'min_lat' in filter.value) {
          if (sanitizeCoordinateBox(filter.value) !== null) {
            count++;
          }
        } else if (String(filter.value).trim() !== '') {
          count++;
        }
      }
    });

    if (this.activeFiltersCount !== count) {
      this.activeFiltersCount = count;
      if (this.inOnChanges) {
        queueMicrotask(() => {
          if (!this.isDestroyed && this.activeFiltersCount === count) {
            this.activeFiltersCountChange.emit(count);
          }
        });
      } else {
        this.activeFiltersCountChange.emit(count);
      }
    }
  }

  get customFilters(): FormArray {
    return this.filterForm.get('customFilters') as FormArray;
  }

  addCustomFilter(expand = true): void {
    const newGroup: FormGroup = this.fb.group({
      field: ['', Validators.required],
      operator: ['='],
      value: this.fb.control<unknown>('', Validators.required),
    });

    const meta: FilterRowMeta = {
      fieldType: null,
      operators: ['=', '!='],
      destroy$: new Subject<void>(),
    };

    newGroup
      .get('field')
      ?.valueChanges.pipe(takeUntil(meta.destroy$))
      .subscribe(() => {
        const index = this.customFilters.controls.indexOf(newGroup);
        if (index === -1) return;
        this.configureRowForField(newGroup, this.filterRows[index]);
      });

    this.customFilters.push(newGroup);
    this.filterRows.push(meta);

    if (expand && this.isCollapsed) {
      this.isCollapsed = false;
      this.isCollapsedChange.emit(false);
    }
  }

  private configureRowForField(group: FormGroup, rowMeta: FilterRowMeta): void {
    const fieldType = this.getSelectedFieldTypeForGroup(group);
    rowMeta.fieldType = fieldType;
    rowMeta.operators = this.getOperatorsForFieldType(fieldType);
    group.get('operator')?.setValue(rowMeta.operators[0] || '=', { emitEvent: false });

    if (fieldType === 'COORDINATE') {
      group.setControl(
        'value',
        this.fb.group(
          { min_lat: [''], max_lat: [''], min_lng: [''], max_lng: [''] },
          { validators: [coordinateBoxValidator] },
        ),
        { emitEvent: false },
      );
      return;
    }

    const validators =
      fieldType === 'INTEGER'
        ? [Validators.required, Validators.pattern(CUSTOM_FIELD_INTEGER_PATTERN)]
        : [Validators.required];
    let defaultValue = '';
    if (fieldType === 'BOOLEAN') {
      defaultValue = 'true';
    } else if (fieldType === 'STATUS') {
      defaultValue = EntryStatus.Ready;
    } else if (fieldType === 'MEDIA_TYPE') {
      defaultValue = MediaType.Image;
    }
    const existingValueControl = group.get('value');
    if (existingValueControl instanceof FormGroup) {
      group.setControl('value', this.fb.control<unknown>(defaultValue, validators), {
        emitEvent: false,
      });
    } else {
      existingValueControl?.setValidators(validators);
      existingValueControl?.setValue(defaultValue, { emitEvent: false });
      existingValueControl?.updateValueAndValidity({ emitEvent: false });
    }
  }

  removeCustomFilter(index: number): void {
    const meta = this.filterRows[index];
    if (meta) {
      meta.destroy$.next();
      meta.destroy$.complete();
      this.filterRows.splice(index, 1);
    }
    this.customFilters.removeAt(index);
    this.recomputeActiveFilters();
    this.cdr.markForCheck();
  }

  private clearCustomFilterRows(): void {
    this.filterRows.forEach((meta) => {
      meta.destroy$.next();
      meta.destroy$.complete();
    });
    this.filterRows = [];
    this.customFilters.clear({ emitEvent: false });
  }

  private syncFormFromState(state: SerializedFilterState): void {
    this.clearCustomFilterRows();
    this.filterForm.patchValue(
      {
        mediaTypeFilter: state.mediaTypeFilter ?? '',
        tstart: state.tstart ?? '',
        tend: state.tend ?? '',
        limitPerPage: this.defaultLimit || 200,
      },
      { emitEvent: false },
    );

    for (const row of state.customFilters ?? []) {
      if (!row?.field) {
        continue;
      }
      this.addCustomFilter(false);
      const idx = this.customFilters.length - 1;
      const group = this.customFilters.at(idx) as FormGroup;
      group.get('field')?.setValue(row.field, { emitEvent: false });
      this.configureRowForField(group, this.filterRows[idx]);
      const normalizedOp = row.operator === 'LIKE' ? 'ILIKE' : row.operator;
      if (normalizedOp && this.filterRows[idx]?.operators.includes(normalizedOp)) {
        group.get('operator')?.setValue(normalizedOp, { emitEvent: false });
      }
      if (row.value !== undefined && row.value !== null) {
        group.get('value')?.setValue(row.value, { emitEvent: false });
      }
    }

    this.recomputeActiveFilters();
  }

  applyFilters(): void {
    if (this.filterForm.invalid) {
      this.filterForm.markAllAsTouched();
      return;
    }

    this.filterApplied.emit(this.buildFilterEvent());

    if (window.innerWidth < 768) {
      this.isCollapsed = true;
      this.isCollapsedChange.emit(true);
    }
  }

  private buildFilterEvent(): FilterChangedEvent {
    const formValue = this.filterForm.value;
    const rawState: SerializedFilterState = {
      mediaTypeFilter: formValue.mediaTypeFilter || '',
      tstart: formValue.tstart || '',
      tend: formValue.tend || '',
      customFilters: (formValue.customFilters as SerializedCustomFilterRow[]) ?? [],
    };
    const compiled = compileFilterState(rawState, this.availableFilters);
    const sortField: TimestampSortField = isTimestampSortField(formValue.sortField)
      ? formValue.sortField
      : 'timestamp';
    const sortDirection: 'asc' | 'desc' = formValue.sortDirection === 'asc' ? 'asc' : 'desc';
    return {
      filter: compiled.filter,
      conditions: compiled.conditions,
      limit: formValue.limitPerPage,
      sortField,
      sortDirection,
      state: compiled.state,
      chips: compiled.chips,
    };
  }

  getOperatorsForFieldType(fieldType: string | null | undefined): string[] {
    switch (fieldType) {
      case 'INTEGER':
      case 'REAL':
        return ['=', '!=', '>', '>=', '<', '<='];
      case 'BOOLEAN':
      case 'STATUS':
      case 'MEDIA_TYPE':
        return ['=', '!='];
      case 'TEXT':
        return ['=', '!=', 'ILIKE'];
      case 'COORDINATE':
        return ['in_box'];
      default:
        return ['=', '!='];
    }
  }

  trackByRow(_index: number, control: AbstractControl): AbstractControl {
    return control;
  }

  trackByFieldName(_index: number, field: AvailableFilter): string {
    return field.name;
  }

  trackByOperator(_index: number, op: string): string {
    return op;
  }

  private getSelectedFieldTypeForGroup(group: AbstractControl | null): string | null {
    if (!group) return null;
    const fieldName = group.get('field')?.value;
    const fieldDefinition = this.availableFilters.find((f) => f.name === fieldName);
    return fieldDefinition ? fieldDefinition.type : null;
  }

  ngOnDestroy(): void {
    this.isDestroyed = true;
    this.filterRows.forEach((meta) => {
      meta.destroy$.next();
      meta.destroy$.complete();
    });
    this.filterRows = [];
  }
}
