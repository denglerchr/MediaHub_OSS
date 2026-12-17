import { CommonModule } from '@angular/common';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  DestroyRef,
  OnInit,
  ViewChild,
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
import { finalize } from 'rxjs/operators';
import {
  CustomFieldType,
  Database,
  DatabaseSync,
  SearchFilter,
  SyncCreatePayload,
  SyncModalData,
  SyncPatchPayload,
} from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { SyncService } from '../../../core/services/sync.service';
import { FilterGroupEditorComponent } from '../../../shared/components/filter-group-editor/filter-group-editor.component';
import {
  isValidHttpUrl,
  isValidUlid,
} from '../../../shared/components/filter-group-editor/filter-group.utils';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { ToggleSwitchComponent } from '../../../shared/components/toggle-switch/toggle-switch.component';
import { isCoordinate, sanitizeCoordinate } from '../../../shared/utils/coordinates';
import { extractHttpErrorMessage } from '../../../shared/utils/http-error';
import { isReservedCustomFieldName } from '../../../shared/utils/validation';

function trimmedRequiredValidator(control: AbstractControl): ValidationErrors | null {
  return typeof control.value === 'string' && control.value.trim().length > 0
    ? null
    : { required: true };
}

function httpUrlValidator(control: AbstractControl): ValidationErrors | null {
  const val = typeof control.value === 'string' ? control.value : '';
  if (!val.trim()) return null;
  return isValidHttpUrl(val) ? null : { invalidUrl: true };
}

function ulidValidator(control: AbstractControl): ValidationErrors | null {
  const val = typeof control.value === 'string' ? control.value : '';
  if (!val.trim()) return null;
  return isValidUlid(val) ? null : { invalidUlid: true };
}

const INTEGER_PATTERN = /^-?\d+$/;

@Component({
  selector: 'app-sync-modal',
  standalone: true,
  imports: [
    CommonModule,
    ReactiveFormsModule,
    ModalComponent,
    ToggleSwitchComponent,
    FilterGroupEditorComponent,
  ],
  templateUrl: './sync-modal.component.html',
  styleUrls: ['./sync-modal.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SyncModalComponent implements OnInit {
  public static readonly MODAL_ID = 'syncModal';
  public readonly modalId = SyncModalComponent.MODAL_ID;
  public readonly staticFieldTypes: readonly CustomFieldType[] = [
    'TEXT',
    'INTEGER',
    'REAL',
    'BOOLEAN',
    'COORDINATE',
  ];

  @ViewChild(FilterGroupEditorComponent) filterEditor?: FilterGroupEditorComponent;

  public syncForm: FormGroup;
  public database: Database | null = null;
  public editingSync: DatabaseSync | null = null;
  public isEditMode = false;
  public isSubmitting = false;
  public showApiKey = false;
  public serverError: string | null = null;
  public initialFilter: SearchFilter | null = null;

  private sessionSeq = 0;
  private readonly destroyRef = inject(DestroyRef);

  constructor(
    private fb: FormBuilder,
    private modalService: ModalService,
    private syncService: SyncService,
    private cdr: ChangeDetectorRef,
  ) {
    this.syncForm = this.fb.group({
      name: ['', [trimmedRequiredValidator, Validators.maxLength(64)]],
      remote_url: ['', [trimmedRequiredValidator, httpUrlValidator]],
      remote_database_id: ['', [trimmedRequiredValidator, ulidValidator]],
      api_key: [''],
      enabled: [true],
      backfill: [false],
      static_fields: this.fb.array([]),
    });
  }

  get staticFieldsArray(): FormArray {
    return this.syncForm.get('static_fields') as FormArray;
  }

  ngOnInit(): void {
    this.modalService
      .getModalEvents(SyncModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' && event.data) {
          this.openFromData(event.data as SyncModalData);
        } else if (event.action === 'close') {
          this.resetState();
        }
        this.cdr.markForCheck();
      });
  }

  private openFromData(data: SyncModalData): void {
    this.sessionSeq++;
    this.serverError = null;
    this.isSubmitting = false;
    this.showApiKey = false;
    this.database = data.database;
    this.editingSync = data.syncRule ?? null;
    this.isEditMode = Boolean(this.editingSync);

    const apiKeyCtrl = this.syncForm.get('api_key');
    const urlCtrl = this.syncForm.get('remote_url');
    const dbCtrl = this.syncForm.get('remote_database_id');

    this.staticFieldsArray.clear();

    if (this.editingSync) {
      const rule = this.editingSync;
      apiKeyCtrl?.clearValidators();
      urlCtrl?.disable({ emitEvent: false });
      dbCtrl?.disable({ emitEvent: false });

      this.syncForm.patchValue({
        name: rule.name,
        remote_url: rule.remote_url,
        remote_database_id: rule.remote_database_id,
        api_key: '',
        enabled: rule.enabled,
        backfill: false,
      });

      Object.entries(rule.static_fields || {}).forEach(([k, v]) => {
        this.addSeededStaticField(k, v);
      });
      this.initialFilter = rule.filter ?? null;
    } else {
      apiKeyCtrl?.setValidators([trimmedRequiredValidator]);
      urlCtrl?.enable({ emitEvent: false });
      dbCtrl?.enable({ emitEvent: false });

      this.syncForm.patchValue({
        name: '',
        remote_url: '',
        remote_database_id: '',
        api_key: '',
        enabled: true,
        backfill: false,
      });
      this.initialFilter = null;
    }

    apiKeyCtrl?.updateValueAndValidity({ emitEvent: false });
    this.syncForm.markAsPristine();
    this.syncForm.markAsUntouched();
    if (this.filterEditor) {
      this.filterEditor.reset(this.initialFilter);
    }
  }

  private resetState(): void {
    this.sessionSeq++;
    this.database = null;
    this.editingSync = null;
    this.isEditMode = false;
    this.isSubmitting = false;
    this.showApiKey = false;
    this.serverError = null;
    this.initialFilter = null;
    this.staticFieldsArray.clear();
    this.syncForm.reset({
      name: '',
      remote_url: '',
      remote_database_id: '',
      api_key: '',
      enabled: true,
      backfill: false,
    });
  }

  private addSeededStaticField(key: string, val: unknown): void {
    if (typeof val === 'boolean') {
      this.addStaticFieldRow(key, 'BOOLEAN', val ? 'true' : 'false');
      return;
    }
    if (typeof val === 'number') {
      const type: CustomFieldType = Number.isInteger(val) ? 'INTEGER' : 'REAL';
      this.addStaticFieldRow(key, type, String(val));
      return;
    }
    if (isCoordinate(val)) {
      this.addStaticFieldRow(key, 'COORDINATE', '', String(val.latitude), String(val.longitude));
      return;
    }
    this.addStaticFieldRow(key, 'TEXT', val == null ? '' : String(val));
  }

  addStaticFieldRow(
    key = '',
    type: CustomFieldType = 'TEXT',
    value = '',
    lat = '',
    lng = '',
  ): void {
    const row = this.fb.group({
      key: [key],
      type: [type],
      value: [type === 'BOOLEAN' && !value ? 'true' : value],
      lat: [lat],
      lng: [lng],
    });
    this.staticFieldsArray.push(row);
    this.cdr.markForCheck();
  }

  onStaticFieldTypeChange(index: number): void {
    const row = this.staticFieldsArray.at(index);
    if (!row) return;
    const type = row.get('type')?.value as CustomFieldType;
    if (type === 'BOOLEAN') {
      row.patchValue({ value: 'true', lat: '', lng: '' });
    } else if (type === 'COORDINATE') {
      row.patchValue({ value: '' });
    } else {
      row.patchValue({ value: '', lat: '', lng: '' });
    }
    this.cdr.markForCheck();
  }

  removeStaticFieldRow(index: number): void {
    this.staticFieldsArray.removeAt(index);
    this.cdr.markForCheck();
  }

  getStaticFieldRowError(index: number): string | null {
    const row = this.staticFieldsArray.at(index);
    if (!row) return null;

    const raw = row.value as {
      key: string;
      type: CustomFieldType;
      value: string;
      lat: string;
      lng: string;
    };
    const key = (raw.key || '').trim();
    if (!key) {
      return 'Field key is required.';
    }
    if (key.length > 64) {
      return 'Field key cannot exceed 64 characters.';
    }
    if (isReservedCustomFieldName(key)) {
      return `Field key '${key}' is reserved and cannot be used in static_fields.`;
    }

    for (let i = 0; i < this.staticFieldsArray.length; i++) {
      if (i === index) continue;
      const otherKey = String(this.staticFieldsArray.at(i).get('key')?.value ?? '').trim();
      if (otherKey && otherKey === key) {
        return `Duplicate static field key '${key}'.`;
      }
    }

    switch (raw.type) {
      case 'INTEGER': {
        const str = String(raw.value ?? '').trim();
        if (!str || !INTEGER_PATTERN.test(str)) {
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

  hasStaticFieldErrors(): boolean {
    for (let i = 0; i < this.staticFieldsArray.length; i++) {
      if (this.getStaticFieldRowError(i) !== null) {
        return true;
      }
    }
    return false;
  }

  private buildStaticFieldsPayload(): Record<string, unknown> {
    const out: Record<string, unknown> = {};
    for (let i = 0; i < this.staticFieldsArray.length; i++) {
      const row = this.staticFieldsArray.at(i).value as {
        key: string;
        type: CustomFieldType;
        value: string;
        lat: string;
        lng: string;
      };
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

  onSubmit(): void {
    this.serverError = null;
    this.syncForm.markAllAsTouched();
    this.filterEditor?.markAllAsTouched();

    if (
      !this.database ||
      this.isSubmitting ||
      this.syncForm.invalid ||
      this.hasStaticFieldErrors() ||
      (this.filterEditor && !this.filterEditor.isValid())
    ) {
      this.cdr.markForCheck();
      return;
    }

    const raw = this.syncForm.getRawValue() as {
      name: string;
      remote_url: string;
      remote_database_id: string;
      api_key: string;
      enabled: boolean;
      backfill: boolean;
    };

    const filter = this.filterEditor ? this.filterEditor.getFilter() : this.initialFilter;
    const staticFields = this.buildStaticFieldsPayload();

    const seq = ++this.sessionSeq;
    this.isSubmitting = true;
    this.cdr.markForCheck();

    let request$;
    if (this.isEditMode && this.editingSync) {
      const patchPayload: SyncPatchPayload = {
        name: raw.name.trim(),
        filter,
        static_fields: staticFields,
        enabled: raw.enabled,
      };
      const trimmedKey = (raw.api_key || '').trim();
      if (trimmedKey) {
        patchPayload.api_key = trimmedKey;
      }
      request$ = this.syncService.updateSync(this.database.id, this.editingSync.id, patchPayload, {
        silent: true,
      });
    } else {
      const createPayload: SyncCreatePayload = {
        name: raw.name.trim(),
        remote_url: raw.remote_url.trim(),
        remote_database_id: raw.remote_database_id.trim(),
        api_key: raw.api_key.trim(),
        filter,
        static_fields: staticFields,
        enabled: raw.enabled,
        backfill: Boolean(raw.backfill),
      };
      request$ = this.syncService.createSync(this.database.id, createPayload, { silent: true });
    }

    request$
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.sessionSeq) {
            this.isSubmitting = false;
            this.cdr.markForCheck();
          }
        }),
      )
      .subscribe({
        next: () => {
          if (seq !== this.sessionSeq) return;
          this.modalService.close(SyncModalComponent.MODAL_ID, true);
        },
        error: (err) => {
          if (seq !== this.sessionSeq) return;
          extractHttpErrorMessage(err, { fallback: 'Failed to save sync target.' })
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe((msg) => {
              if (seq !== this.sessionSeq) return;
              this.serverError = msg;
              this.cdr.markForCheck();
            });
        },
      });
  }

  onCancel(): void {
    this.modalService.close(SyncModalComponent.MODAL_ID, false);
  }

  trackByIndex(index: number): number {
    return index;
  }
}
