import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  OnInit,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NonNullableFormBuilder, ReactiveFormsModule, Validators } from '@angular/forms';
import { finalize } from 'rxjs/operators';
import {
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
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { ToggleSwitchComponent } from '../../../shared/components/toggle-switch/toggle-switch.component';
import { catchInlineHttpError } from '../../../shared/utils/http-error';
import {
  CUSTOM_FIELD_NAME_MAX_LENGTH,
  httpUrlValidator,
  trimmedRequiredValidator,
  ulidValidator,
} from '../../../shared/utils/validation';
import { SyncStaticFieldsEditorComponent } from '../sync-static-fields-editor/sync-static-fields-editor.component';

const DEFAULT_SYNC_FORM = {
  name: '',
  remote_url: '',
  remote_database_id: '',
  api_key: '',
  enabled: true,
  backfill: false,
};

@Component({
  selector: 'app-sync-modal',
  standalone: true,
  imports: [
    ReactiveFormsModule,
    ModalComponent,
    ToggleSwitchComponent,
    FilterGroupEditorComponent,
    SyncStaticFieldsEditorComponent,
  ],
  templateUrl: './sync-modal.component.html',
  styleUrls: ['../shared/outbound-modal.css', './sync-modal.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SyncModalComponent implements OnInit {
  public static readonly MODAL_ID = 'syncModal';
  public readonly modalId = SyncModalComponent.MODAL_ID;
  public readonly maxNameLength = CUSTOM_FIELD_NAME_MAX_LENGTH;

  private readonly fb = inject(NonNullableFormBuilder);
  private readonly modalService = inject(ModalService);
  private readonly syncService = inject(SyncService);
  private readonly destroyRef = inject(DestroyRef);

  readonly filterEditor = viewChild(FilterGroupEditorComponent);
  readonly staticFieldsEditor = viewChild(SyncStaticFieldsEditorComponent);

  public syncForm = this.fb.group({
    name: ['', [trimmedRequiredValidator, Validators.maxLength(CUSTOM_FIELD_NAME_MAX_LENGTH)]],
    remote_url: ['', [trimmedRequiredValidator, httpUrlValidator]],
    remote_database_id: ['', [trimmedRequiredValidator, ulidValidator]],
    api_key: [''],
    enabled: [true],
    backfill: [false],
  });

  readonly database = signal<Database | null>(null);
  readonly editingSync = signal<DatabaseSync | null>(null);
  readonly isEditMode = computed(() => this.editingSync() !== null);
  readonly modalTitle = computed(() =>
    this.isEditMode() ? 'Edit Sync Target' : 'Add Sync Target (Edge -> Central)',
  );
  readonly isSubmitting = signal(false);
  readonly showApiKey = signal(false);
  readonly serverError = signal<string | null>(null);
  readonly initialFilter = signal<SearchFilter | null>(null);
  readonly initialStaticFields = signal<Record<string, unknown> | null>(null);

  private sessionSeq = 0;

  ngOnInit(): void {
    this.modalService.registerCloseGuard(SyncModalComponent.MODAL_ID, () => !this.isSubmitting());
    this.destroyRef.onDestroy(() =>
      this.modalService.unregisterCloseGuard(SyncModalComponent.MODAL_ID),
    );

    this.modalService
      .getModalEvents(SyncModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' && event.data) {
          this.openFromData(event.data as SyncModalData);
        } else if (event.action === 'close') {
          this.resetState();
        }
      });
  }

  private openFromData(data: SyncModalData): void {
    this.sessionSeq++;
    this.serverError.set(null);
    this.isSubmitting.set(false);
    this.showApiKey.set(false);
    this.database.set(data.database);
    const rule = data.syncRule ?? null;
    this.editingSync.set(rule);

    const {
      api_key: apiKeyCtrl,
      remote_url: urlCtrl,
      remote_database_id: dbCtrl,
    } = this.syncForm.controls;

    if (rule) {
      apiKeyCtrl.clearValidators();
      urlCtrl.disable({ emitEvent: false });
      dbCtrl.disable({ emitEvent: false });

      this.syncForm.patchValue({
        name: rule.name,
        remote_url: rule.remote_url,
        remote_database_id: rule.remote_database_id,
        api_key: '',
        enabled: rule.enabled,
        backfill: false,
      });

      this.initialStaticFields.set({ ...(rule.static_fields || {}) });
      this.initialFilter.set(rule.filter ?? null);
    } else {
      apiKeyCtrl.setValidators([trimmedRequiredValidator]);
      urlCtrl.enable({ emitEvent: false });
      dbCtrl.enable({ emitEvent: false });

      this.syncForm.patchValue(DEFAULT_SYNC_FORM);
      this.initialStaticFields.set(null);
      this.initialFilter.set(null);
    }

    apiKeyCtrl.updateValueAndValidity({ emitEvent: false });
    this.syncForm.markAsPristine();
    this.syncForm.markAsUntouched();
    this.staticFieldsEditor()?.reset(this.initialStaticFields());
    this.filterEditor()?.reset(this.initialFilter());
  }

  private resetState(): void {
    this.sessionSeq++;
    this.database.set(null);
    this.editingSync.set(null);
    this.isSubmitting.set(false);
    this.showApiKey.set(false);
    this.serverError.set(null);
    this.initialFilter.set(null);
    this.initialStaticFields.set(null);
    this.syncForm.controls.remote_url.enable({ emitEvent: false });
    this.syncForm.controls.remote_database_id.enable({ emitEvent: false });
    this.syncForm.reset(DEFAULT_SYNC_FORM);
    this.staticFieldsEditor()?.reset(null);
    this.filterEditor()?.reset(null);
  }

  toggleShowApiKey(): void {
    this.showApiKey.update((v) => !v);
  }

  onSubmit(): void {
    this.serverError.set(null);
    this.syncForm.markAllAsTouched();
    const sfEditor = this.staticFieldsEditor();
    const fEditor = this.filterEditor();
    sfEditor?.markAllAsTouched();
    fEditor?.markAllAsTouched();

    const db = this.database();
    if (
      !db ||
      this.isSubmitting() ||
      this.syncForm.invalid ||
      (sfEditor && !sfEditor.isValid()) ||
      (fEditor && !fEditor.isValid())
    ) {
      return;
    }

    const raw = this.syncForm.getRawValue();
    const filter = fEditor ? fEditor.getFilter() : this.initialFilter();
    const staticFields = sfEditor ? sfEditor.getStaticFields() : (this.initialStaticFields() ?? {});

    const seq = ++this.sessionSeq;
    this.isSubmitting.set(true);

    const editing = this.editingSync();
    let request$;
    if (editing) {
      const patchPayload: SyncPatchPayload = {
        name: raw.name.trim(),
        filter,
        static_fields: staticFields,
        enabled: raw.enabled,
      };
      const trimmedKey = raw.api_key.trim();
      if (trimmedKey) {
        patchPayload.api_key = trimmedKey;
      }
      request$ = this.syncService.updateSync(db.id, editing.id, patchPayload, { silent: true });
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
      request$ = this.syncService.createSync(db.id, createPayload, { silent: true });
    }

    request$
      .pipe(
        catchInlineHttpError('Failed to save sync target.', (msg) => {
          if (seq === this.sessionSeq) {
            this.serverError.set(msg);
          }
        }),
        finalize(() => {
          if (seq === this.sessionSeq) {
            this.isSubmitting.set(false);
          }
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(() => {
        if (seq !== this.sessionSeq) return;
        this.isSubmitting.set(false);
        this.modalService.close(SyncModalComponent.MODAL_ID, true);
      });
  }

  onCancel(): void {
    this.modalService.close(SyncModalComponent.MODAL_ID, false);
  }
}
