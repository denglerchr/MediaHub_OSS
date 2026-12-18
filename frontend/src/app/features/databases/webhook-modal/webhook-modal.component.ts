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
import { finalize } from 'rxjs/operators';
import {
  Database,
  DatabaseWebhook,
  SearchFilter,
  WEBHOOK_EVENT_OPTIONS,
  WebhookCreatePayload,
  WebhookEventType,
  WebhookModalData,
} from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { WebhookService } from '../../../core/services/webhook.service';
import { FilterGroupEditorComponent } from '../../../shared/components/filter-group-editor/filter-group-editor.component';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { ToggleSwitchComponent } from '../../../shared/components/toggle-switch/toggle-switch.component';
import { catchInlineHttpError } from '../../../shared/utils/http-error';
import {
  CUSTOM_FIELD_NAME_MAX_LENGTH,
  atLeastOneTrueValidator,
  httpUrlValidator,
  trimmedRequiredValidator,
  validateWebhookHeaderEntry,
} from '../../../shared/utils/validation';

const EVENT_CONTROL_KEY: Record<
  WebhookEventType,
  'entry_ready' | 'entry_updated' | 'entry_failed'
> = {
  'entry.ready': 'entry_ready',
  'entry.updated': 'entry_updated',
  'entry.failed': 'entry_failed',
};

type HeaderRowForm = FormGroup<{
  key: FormControl<string>;
  value: FormControl<string>;
}>;

function buildEventsFormValue(events: readonly WebhookEventType[]) {
  return {
    entry_ready: events.includes('entry.ready'),
    entry_updated: events.includes('entry.updated'),
    entry_failed: events.includes('entry.failed'),
  };
}

const DEFAULT_WEBHOOK_FORM = {
  name: '',
  url: '',
  enabled: true,
  events: buildEventsFormValue(['entry.ready']),
};

function headersArrayValidator(control: AbstractControl): ValidationErrors | null {
  const arr = control as FormArray<HeaderRowForm>;
  if (!arr.controls || arr.controls.length === 0) {
    return null;
  }

  const raws = arr.controls.map((row) => row.getRawValue());
  const counts = new Map<string, number>();
  for (const raw of raws) {
    const lower = raw.key.trim().toLowerCase();
    if (lower) {
      counts.set(lower, (counts.get(lower) ?? 0) + 1);
    }
  }

  const rowErrors = raws.map((raw) => {
    const baseErr = validateWebhookHeaderEntry(raw.key, raw.value);
    if (baseErr) {
      return baseErr;
    }
    const lower = raw.key.trim().toLowerCase();
    return (counts.get(lower) ?? 0) > 1 ? `Duplicate header name '${raw.key.trim()}'.` : null;
  });

  return rowErrors.some((err) => err !== null) ? { rowErrors } : null;
}

@Component({
  selector: 'app-webhook-modal',
  standalone: true,
  imports: [ReactiveFormsModule, ModalComponent, ToggleSwitchComponent, FilterGroupEditorComponent],
  templateUrl: './webhook-modal.component.html',
  styleUrls: ['../shared/outbound-modal.css', './webhook-modal.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class WebhookModalComponent implements OnInit {
  public static readonly MODAL_ID = 'webhookModal';
  public readonly modalId = WebhookModalComponent.MODAL_ID;
  public readonly eventOptions = WEBHOOK_EVENT_OPTIONS;
  public readonly maxNameLength = CUSTOM_FIELD_NAME_MAX_LENGTH;

  private readonly fb = inject(NonNullableFormBuilder);
  private readonly modalService = inject(ModalService);
  private readonly webhookService = inject(WebhookService);
  private readonly destroyRef = inject(DestroyRef);

  readonly filterEditor = viewChild(FilterGroupEditorComponent);

  public webhookForm = this.fb.group({
    name: ['', [trimmedRequiredValidator, Validators.maxLength(CUSTOM_FIELD_NAME_MAX_LENGTH)]],
    url: ['', [trimmedRequiredValidator, httpUrlValidator]],
    enabled: [true],
    events: this.fb.group(
      {
        entry_ready: [true],
        entry_updated: [false],
        entry_failed: [false],
      },
      { validators: [atLeastOneTrueValidator] },
    ),
    headers: this.fb.array<HeaderRowForm>([], { validators: [headersArrayValidator] }),
  });

  readonly database = signal<Database | null>(null);
  readonly editingWebhook = signal<DatabaseWebhook | null>(null);
  readonly isEditMode = computed(() => this.editingWebhook() !== null);
  readonly modalTitle = computed(() => (this.isEditMode() ? 'Edit Webhook' : 'Add Webhook'));
  readonly isSubmitting = signal(false);
  readonly serverError = signal<string | null>(null);
  readonly initialFilter = signal<SearchFilter | null>(null);

  private sessionSeq = 0;

  get headersArray(): FormArray<HeaderRowForm> {
    return this.webhookForm.controls.headers;
  }

  get eventsGroup() {
    return this.webhookForm.controls.events;
  }

  eventControlKey(eventType: WebhookEventType): string {
    return EVENT_CONTROL_KEY[eventType];
  }

  get selectedEvents(): WebhookEventType[] {
    const group = this.eventsGroup.getRawValue();
    return this.eventOptions
      .map((o) => o.value)
      .filter((ev) => Boolean(group[EVENT_CONTROL_KEY[ev]]));
  }

  ngOnInit(): void {
    this.modalService.registerCloseGuard(
      WebhookModalComponent.MODAL_ID,
      () => !this.isSubmitting(),
    );
    this.destroyRef.onDestroy(() =>
      this.modalService.unregisterCloseGuard(WebhookModalComponent.MODAL_ID),
    );

    this.modalService
      .getModalEvents(WebhookModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' && event.data) {
          this.openFromData(event.data as WebhookModalData);
        } else if (event.action === 'close') {
          this.resetState();
        }
      });
  }

  private openFromData(data: WebhookModalData): void {
    this.sessionSeq++;
    this.serverError.set(null);
    this.isSubmitting.set(false);
    this.database.set(data.database);
    const wh = data.webhook ?? null;
    this.editingWebhook.set(wh);

    this.headersArray.clear({ emitEvent: false });
    if (wh) {
      this.webhookForm.patchValue({
        name: wh.name,
        url: wh.url,
        enabled: wh.enabled,
        events: buildEventsFormValue(wh.events),
      });
      Object.entries(wh.headers || {}).forEach(([k, v]) => this.addHeaderRow(k, v));
      this.initialFilter.set(wh.filter ?? null);
    } else {
      this.webhookForm.patchValue(DEFAULT_WEBHOOK_FORM);
      this.initialFilter.set(null);
    }

    this.headersArray.updateValueAndValidity({ emitEvent: false });
    this.webhookForm.markAsPristine();
    this.webhookForm.markAsUntouched();
    this.filterEditor()?.reset(this.initialFilter());
  }

  private resetState(): void {
    this.sessionSeq++;
    this.database.set(null);
    this.editingWebhook.set(null);
    this.isSubmitting.set(false);
    this.serverError.set(null);
    this.initialFilter.set(null);
    this.headersArray.clear({ emitEvent: false });
    this.webhookForm.reset(DEFAULT_WEBHOOK_FORM);
  }

  addHeaderRow(key = '', value = ''): void {
    this.headersArray.push(
      this.fb.group({
        key: [key],
        value: [value],
      }),
    );
  }

  removeHeaderRow(index: number): void {
    this.headersArray.removeAt(index);
  }

  headerRowError(index: number): string | null {
    const errs = this.headersArray.errors?.['rowErrors'] as Array<string | null> | undefined;
    return errs?.[index] ?? null;
  }

  onSubmit(): void {
    this.serverError.set(null);
    this.webhookForm.markAllAsTouched();
    const editor = this.filterEditor();
    editor?.markAllAsTouched();

    const db = this.database();
    if (!db || this.isSubmitting() || this.webhookForm.invalid || (editor && !editor.isValid())) {
      return;
    }

    const raw = this.webhookForm.getRawValue();
    const headers: Record<string, string> = {};
    for (const row of raw.headers) {
      const k = row.key.trim();
      if (k) {
        headers[k] = row.value ?? '';
      }
    }

    const payload: WebhookCreatePayload = {
      name: raw.name.trim(),
      url: raw.url.trim(),
      events: this.selectedEvents,
      headers,
      filter: editor ? editor.getFilter() : this.initialFilter(),
      enabled: raw.enabled,
    };

    const seq = ++this.sessionSeq;
    this.isSubmitting.set(true);

    const editing = this.editingWebhook();
    const request$ = editing
      ? this.webhookService.updateWebhook(db.id, editing.id, payload, { silent: true })
      : this.webhookService.createWebhook(db.id, payload, { silent: true });

    request$
      .pipe(
        catchInlineHttpError('Failed to save webhook.', (msg) => {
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
        this.modalService.close(WebhookModalComponent.MODAL_ID, true);
      });
  }

  onCancel(): void {
    this.modalService.close(WebhookModalComponent.MODAL_ID, false);
  }
}
