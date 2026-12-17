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
  Database,
  DatabaseWebhook,
  SearchFilter,
  WEBHOOK_EVENT_OPTIONS,
  WebhookCreatePayload,
  WebhookEventType,
  WebhookModalData,
  WebhookPatchPayload,
} from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { WebhookService } from '../../../core/services/webhook.service';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { ToggleSwitchComponent } from '../../../shared/components/toggle-switch/toggle-switch.component';
import { FilterGroupEditorComponent } from '../../../shared/components/filter-group-editor/filter-group-editor.component';
import {
  isValidHttpUrl,
  validateWebhookHeaderEntry,
} from '../../../shared/components/filter-group-editor/filter-group.utils';
import { extractHttpErrorMessage } from '../../../shared/utils/http-error';

const EVENT_CONTROL_KEY: Record<WebhookEventType, string> = {
  'entry.ready': 'entry_ready',
  'entry.updated': 'entry_updated',
  'entry.failed': 'entry_failed',
};

function trimmedRequiredValidator(control: AbstractControl): ValidationErrors | null {
  return typeof control.value === 'string' && control.value.trim().length > 0
    ? null
    : { required: true };
}

function httpUrlValidator(control: AbstractControl): ValidationErrors | null {
  const val = typeof control.value === 'string' ? control.value : '';
  if (!val.trim()) {
    return null; // handled by required validator
  }
  return isValidHttpUrl(val) ? null : { invalidUrl: true };
}

@Component({
  selector: 'app-webhook-modal',
  standalone: true,
  imports: [
    CommonModule,
    ReactiveFormsModule,
    ModalComponent,
    ToggleSwitchComponent,
    FilterGroupEditorComponent,
  ],
  templateUrl: './webhook-modal.component.html',
  styleUrls: ['./webhook-modal.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class WebhookModalComponent implements OnInit {
  public static readonly MODAL_ID = 'webhookModal';
  public readonly modalId = WebhookModalComponent.MODAL_ID;
  public readonly eventOptions = WEBHOOK_EVENT_OPTIONS;

  @ViewChild(FilterGroupEditorComponent) filterEditor?: FilterGroupEditorComponent;

  public webhookForm: FormGroup;
  public database: Database | null = null;
  public editingWebhook: DatabaseWebhook | null = null;
  public isEditMode = false;
  public isSubmitting = false;
  public serverError: string | null = null;
  public initialFilter: SearchFilter | null = null;

  private sessionSeq = 0;
  private readonly destroyRef = inject(DestroyRef);

  constructor(
    private fb: FormBuilder,
    private modalService: ModalService,
    private webhookService: WebhookService,
    private cdr: ChangeDetectorRef,
  ) {
    this.webhookForm = this.fb.group({
      name: ['', [trimmedRequiredValidator, Validators.maxLength(64)]],
      url: ['', [trimmedRequiredValidator, httpUrlValidator]],
      enabled: [true],
      events: this.fb.group({
        entry_ready: [true],
        entry_updated: [false],
        entry_failed: [false],
      }),
      headers: this.fb.array([]),
    });
  }

  get headersArray(): FormArray {
    return this.webhookForm.get('headers') as FormArray;
  }

  eventControlKey(eventType: WebhookEventType): string {
    return EVENT_CONTROL_KEY[eventType];
  }

  get selectedEvents(): WebhookEventType[] {
    const group = this.webhookForm.get('events')?.value as Record<string, boolean>;
    return this.eventOptions
      .map((o) => o.value)
      .filter((ev) => Boolean(group?.[EVENT_CONTROL_KEY[ev]]));
  }

  ngOnInit(): void {
    this.modalService
      .getModalEvents(WebhookModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' && event.data) {
          this.openFromData(event.data as WebhookModalData);
        } else if (event.action === 'close') {
          this.resetState();
        }
        this.cdr.markForCheck();
      });
  }

  private openFromData(data: WebhookModalData): void {
    this.sessionSeq++;
    this.serverError = null;
    this.isSubmitting = false;
    this.database = data.database;
    this.editingWebhook = data.webhook ?? null;
    this.isEditMode = Boolean(this.editingWebhook);

    this.headersArray.clear();
    if (this.editingWebhook) {
      const wh = this.editingWebhook;
      this.webhookForm.patchValue({
        name: wh.name,
        url: wh.url,
        enabled: wh.enabled,
        events: {
          entry_ready: wh.events.includes('entry.ready'),
          entry_updated: wh.events.includes('entry.updated'),
          entry_failed: wh.events.includes('entry.failed'),
        },
      });
      Object.entries(wh.headers || {}).forEach(([k, v]) => this.addHeaderRow(k, v));
      this.initialFilter = wh.filter ?? null;
    } else {
      this.webhookForm.patchValue({
        name: '',
        url: '',
        enabled: true,
        events: {
          entry_ready: true,
          entry_updated: false,
          entry_failed: false,
        },
      });
      this.initialFilter = null;
    }

    this.webhookForm.markAsPristine();
    this.webhookForm.markAsUntouched();
    if (this.filterEditor) {
      this.filterEditor.reset(this.initialFilter);
    }
  }

  private resetState(): void {
    this.sessionSeq++;
    this.database = null;
    this.editingWebhook = null;
    this.isEditMode = false;
    this.isSubmitting = false;
    this.serverError = null;
    this.initialFilter = null;
    this.headersArray.clear();
    this.webhookForm.reset({
      name: '',
      url: '',
      enabled: true,
      events: {
        entry_ready: true,
        entry_updated: false,
        entry_failed: false,
      },
    });
  }

  addHeaderRow(key = '', value = ''): void {
    this.headersArray.push(
      this.fb.group({
        key: [key],
        value: [value],
      }),
    );
    this.cdr.markForCheck();
  }

  removeHeaderRow(index: number): void {
    this.headersArray.removeAt(index);
    this.cdr.markForCheck();
  }

  getHeaderRowError(index: number): string | null {
    const row = this.headersArray.at(index);
    if (!row) return null;
    const key = String(row.get('key')?.value ?? '');
    const value = String(row.get('value')?.value ?? '');

    const baseErr = validateWebhookHeaderEntry(key, value);
    if (baseErr) {
      return baseErr;
    }

    const lowerKey = key.trim().toLowerCase();
    for (let i = 0; i < this.headersArray.length; i++) {
      if (i === index) continue;
      const otherKey = String(this.headersArray.at(i).get('key')?.value ?? '')
        .trim()
        .toLowerCase();
      if (otherKey && otherKey === lowerKey) {
        return `Duplicate header name '${key.trim()}'.`;
      }
    }
    return null;
  }

  hasHeaderErrors(): boolean {
    for (let i = 0; i < this.headersArray.length; i++) {
      if (this.getHeaderRowError(i) !== null) {
        return true;
      }
    }
    return false;
  }

  onSubmit(): void {
    this.serverError = null;
    this.webhookForm.markAllAsTouched();
    this.filterEditor?.markAllAsTouched();

    if (
      !this.database ||
      this.isSubmitting ||
      this.webhookForm.invalid ||
      this.selectedEvents.length === 0 ||
      this.hasHeaderErrors() ||
      (this.filterEditor && !this.filterEditor.isValid())
    ) {
      this.cdr.markForCheck();
      return;
    }

    const raw = this.webhookForm.getRawValue() as {
      name: string;
      url: string;
      enabled: boolean;
    };

    const headers: Record<string, string> = {};
    for (let i = 0; i < this.headersArray.length; i++) {
      const row = this.headersArray.at(i).value as { key: string; value: string };
      const k = row.key.trim();
      if (k) {
        headers[k] = row.value ?? '';
      }
    }

    const filter = this.filterEditor ? this.filterEditor.getFilter() : this.initialFilter;
    const seq = ++this.sessionSeq;
    this.isSubmitting = true;
    this.cdr.markForCheck();

    const request$ =
      this.isEditMode && this.editingWebhook
        ? this.webhookService.updateWebhook(
            this.database.id,
            this.editingWebhook.id,
            {
              name: raw.name.trim(),
              url: raw.url.trim(),
              events: this.selectedEvents,
              headers,
              filter,
              enabled: raw.enabled,
            } as WebhookPatchPayload,
            { silent: true },
          )
        : this.webhookService.createWebhook(
            this.database.id,
            {
              name: raw.name.trim(),
              url: raw.url.trim(),
              events: this.selectedEvents,
              headers,
              filter,
              enabled: raw.enabled,
            } as WebhookCreatePayload,
            { silent: true },
          );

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
          this.modalService.close(WebhookModalComponent.MODAL_ID, true);
        },
        error: (err) => {
          if (seq !== this.sessionSeq) return;
          extractHttpErrorMessage(err, { fallback: 'Failed to save webhook.' })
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
    this.modalService.close(WebhookModalComponent.MODAL_ID, false);
  }

  trackByIndex(index: number): number {
    return index;
  }
}
