import { DecimalPipe } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  OnInit,
  computed,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import {
  FormControl,
  FormGroup,
  NonNullableFormBuilder,
  ReactiveFormsModule,
  Validators,
} from '@angular/forms';
import { EMPTY, of } from 'rxjs';
import { catchError, filter, finalize, switchMap } from 'rxjs/operators';
import { ConfirmationModalData, Database, normalizeDatabaseConfig } from '../../../core/models';
import { AppInfoService } from '../../../core/services/app-info.service';
import { AuthService } from '../../../core/services/auth.service';
import { DatabaseService, DatabaseUpdatePayload } from '../../../core/services/database.service';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import {
  DatabaseConfigFormGroup,
  DatabaseMediaConfigComponent,
  buildDatabaseConfigFormGroup,
} from '../database-media-config/database-media-config.component';
import {
  HOUSEKEEPING_INTEGER_PATTERN,
  formatHousekeeping,
  parseHousekeepingString,
} from '../../../shared/utils/housekeeping';
import { resolveDatabasePermissions } from '../../../shared/utils/permissions';
import {
  DATABASE_NAME_MAX_LENGTH,
  databaseNameValidator,
  trimmedRequiredValidator,
} from '../../../shared/utils/validation';
import {
  CollapsibleBadgeVariant,
  CollapsibleSectionComponent,
} from '../../../shared/components/collapsible-section/collapsible-section.component';
import { PageHeaderComponent } from '../../../shared/components/page-header/page-header.component';
import { FormatBytesPipe } from '../../../shared/pipes/format-bytes.pipe';
import { DatabaseCustomFieldsEditorComponent } from '../database-custom-fields-editor/database-custom-fields-editor.component';
import {
  DatabaseSharesSectionComponent,
  ShareLinksSummary,
} from '../database-shares-section/database-shares-section.component';
import {
  DatabaseSyncsSectionComponent,
  SyncsSummary,
} from '../database-syncs-section/database-syncs-section.component';
import {
  DatabaseWebhooksSectionComponent,
  WebhooksSummary,
} from '../database-webhooks-section/database-webhooks-section.component';
import { HousekeepingFieldsComponent } from '../housekeeping-fields/housekeeping-fields.component';
import { ShareLinkModalComponent } from '../share-link-modal/share-link-modal.component';
import { SyncEntriesModalComponent } from '../sync-entries-modal/sync-entries-modal.component';
import { SyncModalComponent } from '../sync-modal/sync-modal.component';
import { WebhookModalComponent } from '../webhook-modal/webhook-modal.component';

const NON_NEGATIVE_INT_VALIDATORS = [
  Validators.required,
  Validators.min(0),
  Validators.pattern(HOUSEKEEPING_INTEGER_PATTERN),
];

type SettingsFormGroup = FormGroup<{
  name: FormControl<string>;
  n_max_queued: FormControl<number>;
  config: DatabaseConfigFormGroup;
  housekeeping: FormGroup<{
    interval_value: FormControl<number>;
    interval_unit: FormControl<string>;
    disk_space_value: FormControl<number>;
    disk_space_unit: FormControl<string>;
    max_age_value: FormControl<number>;
    max_age_unit: FormControl<string>;
  }>;
}>;

@Component({
  selector: 'app-database-settings',
  templateUrl: './database-settings.component.html',
  styleUrls: ['./database-settings.component.css'],
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [
    DecimalPipe,
    ReactiveFormsModule,
    RouterLink,
    FormatBytesPipe,
    PageHeaderComponent,
    CollapsibleSectionComponent,
    DatabaseMediaConfigComponent,
    HousekeepingFieldsComponent,
    DatabaseCustomFieldsEditorComponent,
    DatabaseSharesSectionComponent,
    DatabaseWebhooksSectionComponent,
    DatabaseSyncsSectionComponent,
    ShareLinkModalComponent,
    WebhookModalComponent,
    SyncModalComponent,
    SyncEntriesModalComponent,
  ],
})
export class DatabaseSettingsComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  private readonly databaseService = inject(DatabaseService);
  private readonly authService = inject(AuthService);
  private readonly modalService = inject(ModalService);
  private readonly notificationService = inject(NotificationService);
  private readonly fb = inject(NonNullableFormBuilder);
  private readonly appInfoService = inject(AppInfoService, { optional: true });
  private readonly destroyRef = inject(DestroyRef);

  public readonly maxDbNameLength = DATABASE_NAME_MAX_LENGTH;
  public settingsForm: SettingsFormGroup = this.fb.group({
    name: [
      '',
      [
        trimmedRequiredValidator,
        Validators.maxLength(DATABASE_NAME_MAX_LENGTH),
        databaseNameValidator,
      ],
    ],
    n_max_queued: [0, NON_NEGATIVE_INT_VALIDATORS],
    config: buildDatabaseConfigFormGroup(),
    housekeeping: this.fb.group({
      interval_value: [0, NON_NEGATIVE_INT_VALIDATORS],
      interval_unit: ['h'],
      disk_space_value: [0, NON_NEGATIVE_INT_VALIDATORS],
      disk_space_unit: ['G'],
      max_age_value: [0, NON_NEGATIVE_INT_VALIDATORS],
      max_age_unit: ['d'],
    }),
  });

  private readonly _isLoading = signal(false);
  get isLoading(): boolean {
    return this._isLoading();
  }
  set isLoading(val: boolean) {
    this._isLoading.set(val);
  }

  private readonly _isSavingSettings = signal(false);
  get isSavingSettings(): boolean {
    return this._isSavingSettings();
  }
  set isSavingSettings(val: boolean) {
    this._isSavingSettings.set(val);
  }

  private readonly _isRunningHousekeeping = signal(false);
  get isRunningHousekeeping(): boolean {
    return this._isRunningHousekeeping();
  }
  set isRunningHousekeeping(val: boolean) {
    this._isRunningHousekeeping.set(val);
  }

  private readonly _isDeletingDatabase = signal(false);
  get isDeletingDatabase(): boolean {
    return this._isDeletingDatabase();
  }
  set isDeletingDatabase(val: boolean) {
    this._isDeletingDatabase.set(val);
  }

  private readonly _currentDb = signal<Database | null>(null);
  get currentDb(): Database | null {
    return this._currentDb();
  }
  set currentDb(val: Database | null) {
    this._currentDb.set(val);
  }

  private readonly _canAdmin = signal(false);
  get canAdmin(): boolean {
    return this._canAdmin();
  }

  private readonly _canCreate = signal(false);
  get canCreate(): boolean {
    return this._canCreate();
  }

  private readonly _canDelete = signal(false);
  get canDelete(): boolean {
    return this._canDelete();
  }

  private readonly _isGlobalAdmin = signal(false);
  get isGlobalAdmin(): boolean {
    return this._isGlobalAdmin();
  }

  private readonly _isFormDirty = signal(false);
  private readonly _isFormInvalid = signal(false);

  readonly isSaveDisabledSig = computed(
    () =>
      this._isFormInvalid() ||
      !this._isFormDirty() ||
      this._isSavingSettings() ||
      this._hasUnparseableHousekeeping(),
  );

  get isSaveDisabled(): boolean {
    return this.isSaveDisabledSig();
  }

  public isGeneralExpanded = true;
  public isCustomFieldsExpanded = false;
  public isWebhooksExpanded = false;
  public isSyncsExpanded = false;
  public isSharesExpanded = false;
  public isDataMgmtExpanded = false;
  public isDangerExpanded = false;

  private readonly _appInfoLoaded = signal(false);
  get appInfoLoaded(): boolean {
    return this._appInfoLoaded();
  }

  private readonly _webhooksEnabled = signal(false);
  get webhooksEnabled(): boolean {
    return this._webhooksEnabled();
  }

  private readonly _syncEnabled = signal(false);
  get syncEnabled(): boolean {
    return this._syncEnabled();
  }

  private readonly _webhooksSummary = signal<WebhooksSummary>({
    total: 0,
    active: 0,
    hasErrors: false,
  });
  get webhooksSummary(): WebhooksSummary {
    return this._webhooksSummary();
  }

  private readonly _syncsSummary = signal<SyncsSummary>({
    total: 0,
    active: 0,
    pending: 0,
    failed: 0,
  });
  get syncsSummary(): SyncsSummary {
    return this._syncsSummary();
  }

  private readonly _sharesSummary = signal<ShareLinksSummary>({
    total: 0,
    active: 0,
    expired: 0,
  });

  readonly customFieldsBadgeTextSig = computed(() => {
    const count = this._currentDb()?.custom_fields?.length ?? 0;
    return count === 1 ? '1 field' : `${count} fields`;
  });

  readonly webhooksBadgeSig = computed<{ text: string; variant: CollapsibleBadgeVariant }>(() => {
    if (!this._appInfoLoaded()) {
      return { text: '', variant: 'neutral' };
    }
    if (!this._webhooksEnabled()) {
      return { text: 'Globally Disabled', variant: 'neutral' };
    }
    const summary = this._webhooksSummary();
    if (summary.total === 0) {
      return { text: 'None', variant: 'neutral' };
    }
    const base = `${summary.active}/${summary.total} active`;
    return {
      text: summary.hasErrors ? `${base} (errors)` : base,
      variant: summary.hasErrors ? 'danger' : summary.active > 0 ? 'success' : 'neutral',
    };
  });

  readonly syncsBadgeSig = computed<{ text: string; variant: CollapsibleBadgeVariant }>(() => {
    if (!this._appInfoLoaded()) {
      return { text: '', variant: 'neutral' };
    }
    if (!this._syncEnabled()) {
      return { text: 'Globally Disabled', variant: 'neutral' };
    }
    const summary = this._syncsSummary();
    if (summary.total === 0) {
      return { text: 'None', variant: 'neutral' };
    }
    const parts = [`${summary.active}/${summary.total} active`];
    if (summary.pending > 0) {
      parts.push(`${summary.pending} pending`);
    }
    if (summary.failed > 0) {
      parts.push(`${summary.failed} failed`);
    }
    return {
      text: parts.join(' • '),
      variant:
        summary.failed > 0
          ? 'danger'
          : summary.pending > 0
            ? 'warning'
            : summary.active > 0
              ? 'success'
              : 'neutral',
    };
  });

  readonly sharesBadgeSig = computed<{ text: string; variant: CollapsibleBadgeVariant }>(() => {
    const summary = this._sharesSummary();
    if (summary.total === 0) {
      return { text: 'None', variant: 'neutral' };
    }
    const base = `${summary.active}/${summary.total} active`;
    return {
      text: summary.expired > 0 ? `${base} (${summary.expired} expired)` : base,
      variant: summary.expired > 0 ? 'warning' : summary.active > 0 ? 'success' : 'neutral',
    };
  });

  // FE-002: raw server strings for housekeeping values that could not be parsed.
  // While one is pending, saving is blocked: the backend silently zeroes any string
  // it cannot parse (internal/httpserver/databasehandler/utils.go
  // HousekeepingPayload.toModel), so writing the row back would reset it to "0".
  // The entry is cleared as soon as the admin re-enters the row (real user edit).
  private housekeepingRaw: { interval?: string; disk_space?: string; max_age?: string } = {};

  // FE-002: true while server state is written into the form. Programmatic updates
  // (patchValue, and enable()/disable() re-emitting valueChanges on every child)
  // must not be mistaken for user edits, which clear the raw state above.
  private isApplyingServerValue = false;

  private pendingLoadDbId: string | null = null;
  private expectedDbId: string | null = null;
  private loadedFormDbId: string | null = null;
  private saveRequestSeq = 0;
  private housekeepingSeq = 0;
  private deleteDbSeq = 0;

  private readonly _housekeepingParseWarning = signal<string | null>(null);
  get housekeepingParseWarning(): string | null {
    return this._housekeepingParseWarning();
  }

  private readonly _hasUnparseableHousekeeping = signal(false);
  get hasUnparseableHousekeeping(): boolean {
    return this._hasUnparseableHousekeeping();
  }

  ngOnInit(): void {
    this.settingsForm.events.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => {
      this.syncFormState();
    });

    if (this.appInfoService) {
      this._appInfoLoaded.set(false);
      this.appInfoService
        .loadInfo()
        .pipe(
          catchError(() => of(null)),
          takeUntilDestroyed(this.destroyRef),
        )
        .subscribe((info) => {
          this._webhooksEnabled.set(Boolean(info?.features?.webhooks));
          this._syncEnabled.set(Boolean(info?.features?.sync));
          this._appInfoLoaded.set(true);
        });
    } else {
      this._appInfoLoaded.set(true);
    }

    // FE-002: as soon as the admin edits a housekeeping row, its raw pass-through
    // value is replaced by the value the admin entered.
    const housekeepingGroup = this.settingsForm.controls.housekeeping;
    (['interval', 'disk_space', 'max_age'] as const).forEach((name) => {
      ([`${name}_value`, `${name}_unit`] as const).forEach((controlName) => {
        housekeepingGroup
          .get(controlName)
          ?.valueChanges.pipe(takeUntilDestroyed(this.destroyRef))
          .subscribe(() => {
            // FE-002: only a real user edit replaces the unreadable server value —
            // programmatic emissions while loading must not clear it.
            if (this.isApplyingServerValue) {
              return;
            }
            if (this.housekeepingRaw[name] !== undefined) {
              delete this.housekeepingRaw[name];
              this.updateHousekeepingParseState();
            }
          });
      });
    });

    this.route.paramMap
      .pipe(
        switchMap((params) => {
          const id = params.get('id');
          this.saveRequestSeq++;
          this.housekeepingSeq++;
          this.deleteDbSeq++;
          this._isSavingSettings.set(false);
          this._isRunningHousekeeping.set(false);
          this._isDeletingDatabase.set(false);
          this.isGeneralExpanded = true;
          this.isCustomFieldsExpanded = false;
          this.isWebhooksExpanded = false;
          this.isSyncsExpanded = false;
          this.isSharesExpanded = false;
          this.isDataMgmtExpanded = false;
          this.isDangerExpanded = false;
          this._webhooksSummary.set({ total: 0, active: 0, hasErrors: false });
          this._syncsSummary.set({ total: 0, active: 0, pending: 0, failed: 0 });
          this._sharesSummary.set({ total: 0, active: 0, expired: 0 });
          this.clearLoadedDatabase();
          this.expectedDbId = id;
          this.pendingLoadDbId = id;
          this._isLoading.set(!!id);
          return id
            ? this.databaseService.selectDatabase(id).pipe(
                catchError(() => {
                  if (this.pendingLoadDbId === id) {
                    this.pendingLoadDbId = null;
                    this._isLoading.set(false);
                  }
                  return EMPTY;
                }),
              )
            : of(null);
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: () => {
          if (this.pendingLoadDbId !== null) {
            this.pendingLoadDbId = null;
            this._isLoading.set(false);
          }
        },
        error: () => {
          this.pendingLoadDbId = null;
          this._isLoading.set(false);
        },
      });

    this.databaseService.selectedDatabase$
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((db) => {
        if (db && this.expectedDbId && db.id !== this.expectedDbId) {
          if (this.pendingLoadDbId === null) {
            this.clearLoadedDatabase();
            this._isLoading.set(false);
            this.updatePermissions();
          }
          return;
        }

        if (db) {
          if (this.pendingLoadDbId === db.id) {
            this.pendingLoadDbId = null;
            this._isLoading.set(false);
          }
          this._currentDb.set(db);

          // Preserve unsaved settingsForm edits when custom field CRUD / housekeeping
          // re-emits selectedDatabase$ for the already-loaded database.
          if (this.loadedFormDbId !== db.id || this.settingsForm.pristine) {
            this.applyDatabaseToForm(db);
          }
        } else {
          this.clearLoadedDatabase();
          if (this.pendingLoadDbId === null) {
            this._isLoading.set(false);
          }
        }
        this.updatePermissions();
      });

    this.authService.currentUser$.pipe(takeUntilDestroyed(this.destroyRef)).subscribe(() => {
      this.updatePermissions();
    });
  }

  private markInvalidControlsTouched(): void {
    const hk = this.settingsForm.controls.housekeeping;
    for (const ctrl of [
      this.settingsForm.controls.name,
      this.settingsForm.controls.n_max_queued,
      hk.controls.interval_value,
      hk.controls.disk_space_value,
      hk.controls.max_age_value,
    ]) {
      if (ctrl.invalid) {
        ctrl.markAsTouched({ emitEvent: false });
      }
    }
  }

  private syncFormState(): void {
    this._isFormDirty.set(this.settingsForm.dirty);
    this._isFormInvalid.set(this.settingsForm.invalid);
  }

  private clearLoadedDatabase(): void {
    this._currentDb.set(null);
    this.loadedFormDbId = null;
    this.housekeepingRaw = {};
    this.updateHousekeepingParseState();
    this.settingsForm.reset(undefined, { emitEvent: false });
    this.syncFormState();
  }

  private applyDatabaseToForm(db: Database): void {
    this.loadedFormDbId = db.id;

    // Extract numerical values and string units from the DB payload.
    // FE-002: the backend re-emits these strings through
    // internal/shared/strgen.go ("25h" comes back as "1d 1h", "1536M" as
    // "1.5G", "90m" as "1h 30min"), so parsing must be lenient and must
    // never silently coerce a non-empty value to 0.
    const interval = parseHousekeepingString(db.housekeeping.interval, 'duration', 'h');
    const diskSpace = parseHousekeepingString(db.housekeeping.disk_space, 'size', 'G');
    const maxAge = parseHousekeepingString(db.housekeeping.max_age, 'duration', 'd');

    // FE-002: patchValue emits valueChanges per control — guard the
    // edit-detection subscriptions above while applying server state.
    this.isApplyingServerValue = true;
    try {
      this.settingsForm.patchValue({
        name: db.name,
        n_max_queued: db.n_max_queued,
        config: normalizeDatabaseConfig(db.config),
        housekeeping: {
          interval_value: interval ? interval.value : 0,
          interval_unit: interval ? interval.unit : 'h',
          disk_space_value: diskSpace ? diskSpace.value : 0,
          disk_space_unit: diskSpace ? diskSpace.unit : 'G',
          max_age_value: maxAge ? maxAge.value : 0,
          max_age_unit: maxAge ? maxAge.unit : 'd',
        },
      });

      // Keep unparseable server values verbatim so the warning names them and
      // the save stays blocked until the admin re-enters the row (the backend
      // would silently zero them — see the housekeepingRaw declaration).
      this.housekeepingRaw = {};
      if (!interval) {
        this.housekeepingRaw.interval = String(db.housekeeping.interval ?? '');
      }
      if (!diskSpace) {
        this.housekeepingRaw.disk_space = String(db.housekeeping.disk_space ?? '');
      }
      if (!maxAge) {
        this.housekeepingRaw.max_age = String(db.housekeeping.max_age ?? '');
      }
      this.updateHousekeepingParseState();
      this.settingsForm.markAsPristine();
      this.markInvalidControlsTouched();
      this.syncFormState();
    } finally {
      this.isApplyingServerValue = false;
    }
  }

  get configGroup(): DatabaseConfigFormGroup {
    return this.settingsForm.controls.config;
  }

  get housekeepingGroup(): FormGroup {
    return this.settingsForm.controls.housekeeping;
  }

  get generalBadgeText(): string {
    return this._isFormDirty() || this.settingsForm.dirty ? 'Unsaved changes' : '';
  }

  get generalBadgeVariant(): CollapsibleBadgeVariant {
    return this._isFormDirty() || this.settingsForm.dirty ? 'warning' : 'neutral';
  }

  get customFieldsBadgeText(): string {
    return this.customFieldsBadgeTextSig();
  }

  get webhooksBadgeText(): string {
    return this.webhooksBadgeSig().text;
  }

  get webhooksBadgeVariant(): CollapsibleBadgeVariant {
    return this.webhooksBadgeSig().variant;
  }

  get syncsBadgeText(): string {
    return this.syncsBadgeSig().text;
  }

  get syncsBadgeVariant(): CollapsibleBadgeVariant {
    return this.syncsBadgeSig().variant;
  }

  onWebhooksSummaryChange(summary: WebhooksSummary): void {
    this._webhooksSummary.set(summary);
  }

  onSyncsSummaryChange(summary: SyncsSummary): void {
    this._syncsSummary.set(summary);
  }

  onSharesSummaryChange(summary: ShareLinksSummary): void {
    this._sharesSummary.set(summary);
  }

  get sharesBadgeText(): string {
    return this.sharesBadgeSig().text;
  }

  get sharesBadgeVariant(): CollapsibleBadgeVariant {
    return this.sharesBadgeSig().variant;
  }

  private updateHousekeepingParseState(): void {
    const parts: string[] = [];
    if (this.housekeepingRaw.interval !== undefined) {
      parts.push(`run interval "${this.housekeepingRaw.interval}"`);
    }
    if (this.housekeepingRaw.disk_space !== undefined) {
      parts.push(`max disk space "${this.housekeepingRaw.disk_space}"`);
    }
    if (this.housekeepingRaw.max_age !== undefined) {
      parts.push(`max entry age "${this.housekeepingRaw.max_age}"`);
    }
    this._hasUnparseableHousekeeping.set(parts.length > 0);
    this._housekeepingParseWarning.set(
      parts.length > 0
        ? `Could not read the saved housekeeping setting(s): ${parts.join(', ')}. Enter a new value for the affected row(s) before saving — saving is blocked because the backend would silently reset them to 0.`
        : null,
    );
  }

  private updatePermissions(): void {
    const resolved = resolveDatabasePermissions(
      this.authService.getCurrentUser(),
      this.currentDb?.id,
    );

    this._canAdmin.set(resolved.canAdmin);
    this._canCreate.set(resolved.canCreate);
    this._canDelete.set(resolved.canDelete);
    this._isGlobalAdmin.set(Boolean(this.currentDb) && resolved.isGlobalAdmin);

    if (resolved.canAdmin) {
      // FE-002: never emit valueChanges here — enable()/disable() re-emit on every
      // child control and the edit-detection subscriptions would read that as user
      // edits, wiping the unparseable-value safety net right after loading.
      this.settingsForm.enable({ emitEvent: false });
      if (this.loadedFormDbId !== null) {
        this.markInvalidControlsTouched();
      }
    } else {
      this.settingsForm.disable({ emitEvent: false });
    }
    this.syncFormState();
  }

  onSaveSettings(): void {
    const db = this.currentDb;
    if (this.isSavingSettings || this.settingsForm.invalid || !db || !this.canAdmin) {
      return;
    }
    // FE-002: block the save while a housekeeping row holds a server value the parser
    // could not read. PUT replaces the whole housekeeping block and the backend
    // silently zeroes any string it cannot parse
    // (internal/httpserver/databasehandler/utils.go HousekeepingPayload.toModel), so
    // there is no way to save the other rows without resetting that one to "0".
    if (this.hasUnparseableHousekeeping) {
      this.notificationService.showError(
        'Enter a new value for the housekeeping setting(s) that could not be read before saving.',
      );
      return;
    }
    this._isSavingSettings.set(true);

    const formValue = this.settingsForm.getRawValue();

    // Reconstruct the strings (e.g. {value: 100, unit: "G"} => "100G").
    // If the value is 0, we send "0" to disable it as per concept spec.
    // FE-002: unreadable server values never reach this point (saving is blocked
    // above until the admin re-enters the row), so nothing is silently zeroed.
    const hkForm = formValue.housekeeping;
    const interval = formatHousekeeping(hkForm.interval_value, hkForm.interval_unit, 'duration');
    const diskSpace = formatHousekeeping(hkForm.disk_space_value, hkForm.disk_space_unit, 'size');
    const maxAge = formatHousekeeping(hkForm.max_age_value, hkForm.max_age_unit, 'duration');

    if (interval === null || diskSpace === null || maxAge === null) {
      this._isSavingSettings.set(false);
      this.notificationService.showError(
        'Housekeeping values must be at least one second (or one byte for disk space).',
      );
      return;
    }

    const payload: DatabaseUpdatePayload = {
      name: formValue.name,
      n_max_queued: formValue.n_max_queued,
      config: formValue.config,
      housekeeping: {
        interval,
        disk_space: diskSpace,
        max_age: maxAge,
      },
    };

    const targetDbId = db.id;
    const seq = ++this.saveRequestSeq;

    this.databaseService
      .updateDatabase(targetDbId, payload)
      // FE-043: the request must not outlive the component.
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.saveRequestSeq) {
            this._isSavingSettings.set(false);
          }
        }),
      )
      .subscribe({
        next: (updatedDb) => {
          if (seq !== this.saveRequestSeq || this.currentDb?.id !== targetDbId) {
            return;
          }
          if (updatedDb) {
            this._currentDb.set(updatedDb);
            this.applyDatabaseToForm(updatedDb);
            this.updatePermissions();
          } else {
            this.settingsForm.markAsPristine();
            this.syncFormState();
          }
        },
        error: () => {},
      });
  }

  onTriggerHousekeeping(): void {
    const db = this.currentDb;
    if (this.isRunningHousekeeping || !db || !this.canDelete) return;
    const seq = ++this.housekeepingSeq;
    this._isRunningHousekeeping.set(true);
    this.databaseService
      .triggerHousekeeping(db.id)
      // FE-043: the request must not outlive the component.
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.housekeepingSeq) {
            this._isRunningHousekeeping.set(false);
          }
        }),
      )
      .subscribe({
        error: () => {},
      });
  }

  onDeleteDatabase(): void {
    const db = this.currentDb;
    if (this.isDeletingDatabase || !db || !this.isGlobalAdmin) return;

    const dbId = db.id;
    const dbName = db.name;

    const modalData: ConfirmationModalData = {
      title: 'Confirm Database Deletion',
      message: `This action will permanently delete the '${dbName}' database and all entries within it. This action cannot be undone.`,
    };

    let seq = 0;
    this.modalService
      .confirm(modalData)
      .pipe(
        filter((confirmed): confirmed is true => Boolean(confirmed) && this.currentDb?.id === dbId),
        switchMap(() => {
          seq = ++this.deleteDbSeq;
          this._isDeletingDatabase.set(true);
          return this.databaseService.deleteDatabase(dbId).pipe(
            finalize(() => {
              if (seq === this.deleteDbSeq) {
                this._isDeletingDatabase.set(false);
              }
            }),
          );
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        error: () => {},
      });
  }
}
