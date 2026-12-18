import { CommonModule } from '@angular/common';
import { Component, DestroyRef, OnDestroy, OnInit, inject } from '@angular/core';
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
import { finalize } from 'rxjs/operators';
import { DatabaseService } from '../../../core/services/database.service';
import { ModalService } from '../../../core/services/modal.service';
import { createDefaultDatabaseConfig } from '../../../core/models';
import {
  CUSTOM_FIELD_NAME_MAX_LENGTH,
  CUSTOM_FIELD_NAME_PATTERN,
  DATABASE_NAME_MAX_LENGTH,
  DATABASE_NAME_PATTERN,
  reservedCustomFieldNameValidator,
} from '../../../shared/utils/validation';
import {
  HOUSEKEEPING_INTEGER_PATTERN,
  formatHousekeeping,
} from '../../../shared/utils/housekeeping';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import {
  DatabaseConfigFormGroup,
  DatabaseMediaConfigComponent,
  buildDatabaseConfigFormGroup,
  extractDatabaseConfig,
  patchDatabaseConfigFormGroup,
} from '../database-media-config/database-media-config.component';
import { HousekeepingFieldsComponent } from '../housekeeping-fields/housekeeping-fields.component';

@Component({
  selector: 'app-create-database-modal',
  templateUrl: './create-database-modal.component.html',
  styleUrls: ['./create-database-modal.component.css'],
  standalone: true,
  imports: [
    CommonModule,
    ReactiveFormsModule,
    ModalComponent,
    DatabaseMediaConfigComponent,
    HousekeepingFieldsComponent,
  ],
})
export class CreateDatabaseModalComponent implements OnInit, OnDestroy {
  public static readonly MODAL_ID = 'createDatabaseModal';
  createDbForm: FormGroup;
  isLoading = false;
  private readonly destroyRef = inject(DestroyRef);

  constructor(
    private fb: FormBuilder,
    private databaseService: DatabaseService,
    private modalService: ModalService,
  ) {
    this.createDbForm = this.fb.group({
      name: [
        '',
        [
          Validators.required,
          Validators.maxLength(DATABASE_NAME_MAX_LENGTH),
          Validators.pattern(DATABASE_NAME_PATTERN),
        ],
      ],
      n_max_queued: [
        0,
        [Validators.required, Validators.min(0), Validators.pattern(HOUSEKEEPING_INTEGER_PATTERN)],
      ],
      config: buildDatabaseConfigFormGroup(),

      housekeeping: this.fb.group({
        interval_value: [
          1,
          [
            Validators.required,
            Validators.min(0),
            Validators.pattern(HOUSEKEEPING_INTEGER_PATTERN),
          ],
        ],
        interval_unit: ['h'],
        disk_space_value: [
          100,
          [
            Validators.required,
            Validators.min(0),
            Validators.pattern(HOUSEKEEPING_INTEGER_PATTERN),
          ],
        ],
        disk_space_unit: ['G'],
        max_age_value: [
          0,
          [
            Validators.required,
            Validators.min(0),
            Validators.pattern(HOUSEKEEPING_INTEGER_PATTERN),
          ],
        ],
        max_age_unit: ['d'],
      }),
      custom_fields: this.fb.array([]),
    });
  }

  ngOnInit(): void {
    this.modalService
      .getModalEvents(CreateDatabaseModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' || event.action === 'close') {
          this.resetForm();
        }
      });

    this.customFields.valueChanges.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => {
      this.customFields.controls.forEach((ctrl) => {
        ctrl.get('name')?.updateValueAndValidity({ emitEvent: false });
      });
    });

    this.modalService.registerCloseGuard(
      CreateDatabaseModalComponent.MODAL_ID,
      () => !this.isLoading,
    );
  }

  private resetForm(): void {
    this.isLoading = false;
    this.createDbForm.reset(
      {
        name: '',
        n_max_queued: 0,
        housekeeping: {
          interval_value: 1,
          interval_unit: 'h',
          disk_space_value: 100,
          disk_space_unit: 'G',
          max_age_value: 0,
          max_age_unit: 'd',
        },
      },
      { emitEvent: false },
    );
    patchDatabaseConfigFormGroup(this.configGroup, createDefaultDatabaseConfig());
    this.customFields.clear();
  }

  private duplicateCustomFieldNameValidator = (
    control: AbstractControl,
  ): ValidationErrors | null => {
    const value = typeof control.value === 'string' ? control.value.trim().toLowerCase() : '';
    if (!value) {
      return null;
    }
    const group = control.parent;
    const array = group?.parent as FormArray | null;
    if (!array || !Array.isArray(array.controls)) {
      return null;
    }
    const isDuplicate = array.controls.some((sibling) => {
      if (sibling === group) {
        return false;
      }
      const siblingName = sibling.get('name')?.value;
      return typeof siblingName === 'string' && siblingName.trim().toLowerCase() === value;
    });
    return isDuplicate ? { duplicate: true } : null;
  };

  trackByIndex(index: number): number {
    return index;
  }

  get configGroup(): DatabaseConfigFormGroup {
    return this.createDbForm.get('config') as DatabaseConfigFormGroup;
  }

  get housekeepingGroup(): FormGroup {
    return this.createDbForm.get('housekeeping') as FormGroup;
  }

  get customFields(): FormArray {
    return this.createDbForm.get('custom_fields') as FormArray;
  }

  addCustomField(): void {
    const fieldGroup = this.fb.group({
      // FE-049/FE-053: reserved names are rejected up front (the backend refuses
      // them in AddField/toModel) and the row renders the specific error.
      name: [
        '',
        [
          Validators.required,
          Validators.maxLength(CUSTOM_FIELD_NAME_MAX_LENGTH),
          Validators.pattern(CUSTOM_FIELD_NAME_PATTERN),
          reservedCustomFieldNameValidator,
          this.duplicateCustomFieldNameValidator,
        ],
      ],
      type: ['TEXT', Validators.required],
      is_indexed: [true],
    });
    this.customFields.push(fieldGroup);
  }

  removeCustomField(index: number): void {
    this.customFields.removeAt(index);
  }

  onSubmit(): void {
    if (this.isLoading) return;

    if (this.createDbForm.invalid) {
      this.createDbForm.markAllAsTouched();
      return;
    }

    this.isLoading = true;
    const formValue = this.createDbForm.value;
    const config = extractDatabaseConfig(this.configGroup);

    const hkForm = formValue.housekeeping;
    const reconstructedHousekeeping = {
      interval: formatHousekeeping(hkForm.interval_value, hkForm.interval_unit, 'duration') ?? '0',
      disk_space:
        formatHousekeeping(hkForm.disk_space_value, hkForm.disk_space_unit, 'size') ?? '0',
      max_age: formatHousekeeping(hkForm.max_age_value, hkForm.max_age_unit, 'duration') ?? '0',
    };

    const payload = {
      name: formValue.name,
      n_max_queued: formValue.n_max_queued,
      config,
      housekeeping: reconstructedHousekeeping,
      custom_fields: formValue.custom_fields,
    };

    this.databaseService
      .createDatabase(payload)
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => (this.isLoading = false)),
      )
      .subscribe({
        next: () => {
          this.isLoading = false;
          this.modalService.close(CreateDatabaseModalComponent.MODAL_ID, true);
          this.resetForm();
        },
        error: () => {},
      });
  }

  closeModal(): void {
    this.modalService.close(CreateDatabaseModalComponent.MODAL_ID, false);
  }

  ngOnDestroy(): void {
    this.modalService.unregisterCloseGuard(CreateDatabaseModalComponent.MODAL_ID);
  }
}
