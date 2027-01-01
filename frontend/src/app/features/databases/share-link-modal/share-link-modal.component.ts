import { DatePipe } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  OnInit,
  computed,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import {
  AbstractControl,
  NonNullableFormBuilder,
  ReactiveFormsModule,
  ValidationErrors,
  Validators,
} from '@angular/forms';
import { finalize } from 'rxjs/operators';
import {
  Database,
  DatabaseShareLink,
  ShareLinkModalData,
  ShareLinkModalMode,
  ShareLinkPatchPayload,
  getShareLinkStatus,
} from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { ShareLinkService } from '../../../core/services/share-link.service';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { copyTextToClipboard } from '../../../shared/utils/clipboard';
import { parseDatetimeLocalToMs, toDatetimeLocal } from '../../../shared/utils/datetime';
import { downloadBlob } from '../../../shared/utils/download';
import { catchInlineHttpError } from '../../../shared/utils/http-error';
import { QrSvgData, generateQrSvgData } from '../../../shared/utils/qr-code';
import {
  DATABASE_NAME_MAX_LENGTH,
  databaseNameValidator,
  trimmedRequiredValidator,
} from '../../../shared/utils/validation';

interface ExpiryPreset {
  label: string;
  offsetMs: number;
}

const DAY_MS = 24 * 60 * 60 * 1000;

const EXPIRY_PRESETS: readonly ExpiryPreset[] = [
  { label: '24h', offsetMs: DAY_MS },
  { label: '7d', offsetMs: 7 * DAY_MS },
  { label: '30d', offsetMs: 30 * DAY_MS },
  { label: '90d', offsetMs: 90 * DAY_MS },
  { label: '1 year', offsetMs: 365 * DAY_MS },
  { label: '5 years', offsetMs: 5 * 365 * DAY_MS },
];

const DEFAULT_PRESET_MS = 30 * DAY_MS;

@Component({
  selector: 'app-share-link-modal',
  standalone: true,
  imports: [DatePipe, ReactiveFormsModule, ModalComponent],
  templateUrl: './share-link-modal.component.html',
  styleUrls: ['../shared/outbound-modal.css', './share-link-modal.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ShareLinkModalComponent implements OnInit {
  public static readonly MODAL_ID = 'shareLinkModal';
  public readonly modalId = ShareLinkModalComponent.MODAL_ID;
  public readonly maxNameLength = DATABASE_NAME_MAX_LENGTH;
  public readonly presets = EXPIRY_PRESETS;

  private readonly fb = inject(NonNullableFormBuilder);
  private readonly modalService = inject(ModalService);
  private readonly shareLinkService = inject(ShareLinkService);
  private readonly notificationService = inject(NotificationService);
  private readonly destroyRef = inject(DestroyRef);

  readonly database = signal<Database | null>(null);
  readonly activeShareLink = signal<DatabaseShareLink | null>(null);
  readonly mode = signal<ShareLinkModalMode>('create');
  readonly isEditMode = computed(() => this.mode() === 'edit');
  readonly isViewMode = computed(() => this.mode() === 'view');
  readonly revealTab = signal<'link' | 'qr'>('link');
  readonly isSubmitting = signal(false);
  readonly serverError = signal<string | null>(null);
  readonly copied = signal(false);
  readonly minDatetimeLocal = signal('');
  private readonly tabLinkBtn = viewChild<ElementRef<HTMLButtonElement>>('tabLinkBtn');
  private readonly tabQrBtn = viewChild<ElementRef<HTMLButtonElement>>('tabQrBtn');

  private initialExpiryString = '';
  private sessionSeq = 0;
  private copiedTimer?: ReturnType<typeof setTimeout>;

  private readonly expiresAtValidator = (control: AbstractControl): ValidationErrors | null => {
    const raw = control.value;
    if (typeof raw !== 'string' || raw.trim() === '') {
      return { required: true };
    }
    const parsedMs = parseDatetimeLocalToMs(raw.trim());
    if (parsedMs === null) {
      return { invalidDate: true };
    }
    const unchangedInEdit = this.isEditMode() && raw.trim() === this.initialExpiryString;
    if (!unchangedInEdit && parsedMs <= Date.now()) {
      return { pastDate: true };
    }
    return null;
  };

  public readonly shareForm = this.fb.group({
    name: [
      '',
      [
        trimmedRequiredValidator,
        Validators.maxLength(DATABASE_NAME_MAX_LENGTH),
        databaseNameValidator,
      ],
    ],
    expires_at: ['', [this.expiresAtValidator]],
  });

  readonly modalTitle = computed(() => {
    switch (this.mode()) {
      case 'view': {
        const link = this.activeShareLink();
        return link ? `Share Link — ${link.name}` : 'Share Link';
      }
      case 'edit':
        return 'Edit Share Link';
      default:
        return 'Create Share Link';
    }
  });

  readonly linkStatus = computed(() => {
    const link = this.activeShareLink();
    return link ? getShareLinkStatus(link.expires_at) : null;
  });

  readonly shareUrl = computed(() => {
    const link = this.activeShareLink();
    if (!link) return '';
    return this.shareLinkService.buildShareUrl(link.database_id, link.token);
  });

  readonly qrResult = computed<{ data: QrSvgData | null; error: string | null }>(() => {
    const url = this.shareUrl();
    if (!url) return { data: null, error: null };
    try {
      return { data: generateQrSvgData(url), error: null };
    } catch {
      return {
        data: null,
        error: 'Share link URL is too long to encode as a QR code.',
      };
    }
  });

  ngOnInit(): void {
    this.modalService.registerCloseGuard(
      ShareLinkModalComponent.MODAL_ID,
      () => !this.isSubmitting(),
    );
    this.destroyRef.onDestroy(() => {
      this.clearCopiedTimer();
      this.modalService.unregisterCloseGuard(ShareLinkModalComponent.MODAL_ID);
    });

    this.modalService
      .getModalEvents(ShareLinkModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' && event.data) {
          this.openFromData(event.data as ShareLinkModalData);
        } else if (event.action === 'close') {
          this.resetState();
        }
      });
  }

  private openFromData(data: ShareLinkModalData): void {
    this.sessionSeq++;
    this.clearCopiedTimer();
    this.copied.set(false);
    this.serverError.set(null);
    this.isSubmitting.set(false);
    this.database.set(data.database);

    const now = Date.now();
    this.refreshExpiryBounds(now);

    const mode = data.mode ?? (data.shareLink ? 'edit' : 'create');
    if (mode === 'view' && data.shareLink) {
      this.activeShareLink.set(data.shareLink);
      this.initialExpiryString = '';
      this.mode.set('view');
      this.revealTab.set('link');
      return;
    }

    this.revealTab.set('link');

    if (mode === 'edit' && data.shareLink) {
      const link = data.shareLink;
      this.activeShareLink.set(link);
      this.mode.set('edit');
      const expiryStr = toDatetimeLocal(link.expires_at);
      this.initialExpiryString = expiryStr;
      this.shareForm.reset({
        name: link.name,
        expires_at: expiryStr,
      });
    } else {
      this.activeShareLink.set(null);
      this.mode.set('create');
      this.initialExpiryString = '';
      this.shareForm.reset({
        name: '',
        expires_at: toDatetimeLocal(now + DEFAULT_PRESET_MS),
      });
    }
    this.shareForm.markAsPristine();
    this.shareForm.markAsUntouched();
  }

  private resetState(): void {
    this.sessionSeq++;
    this.clearCopiedTimer();
    this.copied.set(false);
    this.database.set(null);
    this.activeShareLink.set(null);
    this.mode.set('create');
    this.revealTab.set('link');
    this.isSubmitting.set(false);
    this.serverError.set(null);
    this.initialExpiryString = '';
    this.shareForm.reset({ name: '', expires_at: '' });
  }

  private clearCopiedTimer(): void {
    if (this.copiedTimer) {
      clearTimeout(this.copiedTimer);
      this.copiedTimer = undefined;
    }
  }

  private refreshExpiryBounds(now = Date.now()): void {
    this.minDatetimeLocal.set(toDatetimeLocal(now + 60 * 1000));
  }

  public applyPreset(preset: ExpiryPreset): void {
    const now = Date.now();
    this.refreshExpiryBounds(now);
    const value = toDatetimeLocal(now + preset.offsetMs);
    this.shareForm.controls.expires_at.setValue(value);
    this.shareForm.controls.expires_at.markAsDirty();
    this.shareForm.controls.expires_at.markAsTouched();
  }

  public setRevealTab(tab: 'link' | 'qr'): void {
    this.revealTab.set(tab);
  }

  public onTabKeydown(event: KeyboardEvent): void {
    let next: 'link' | 'qr' | null = null;
    if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
      next = this.revealTab() === 'link' ? 'qr' : 'link';
    } else if (event.key === 'Home') {
      next = 'link';
    } else if (event.key === 'End') {
      next = 'qr';
    }
    if (!next) return;

    event.preventDefault();
    this.setRevealTab(next);
    const target = next === 'link' ? this.tabLinkBtn() : this.tabQrBtn();
    target?.nativeElement.focus();
  }

  public copyShareUrl(): void {
    const url = this.shareUrl();
    if (!url) return;

    const seq = this.sessionSeq;
    void copyTextToClipboard(url).then((ok) => {
      if (seq !== this.sessionSeq) return;
      if (ok) {
        this.copied.set(true);
        this.clearCopiedTimer();
        this.copiedTimer = setTimeout(() => {
          this.copied.set(false);
          this.copiedTimer = undefined;
        }, 2000);
        this.notificationService.showSuccess('Share link copied to clipboard.');
      } else {
        this.notificationService.showError('Could not copy link. Please copy it manually.');
      }
    });
  }

  public downloadQrSvg(): void {
    const qr = this.qrResult().data;
    const link = this.activeShareLink();
    if (!qr || !link) return;

    const svgMarkup =
      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${qr.viewBox}" width="512" height="512" shape-rendering="crispEdges">` +
      `<rect width="100%" height="100%" fill="#ffffff"/>` +
      `<path d="${qr.pathD}" fill="#000000"/>` +
      `</svg>`;
    const safeName =
      link.name
        .trim()
        .replace(/[^a-zA-Z0-9_-]+/g, '_')
        .replace(/^_+|_+$/g, '') || 'share-link';

    downloadBlob(
      new Blob([svgMarkup], { type: 'image/svg+xml;charset=utf-8' }),
      `${safeName}-qr.svg`,
    );
  }

  public onSubmit(): void {
    this.serverError.set(null);
    this.shareForm.controls.expires_at.updateValueAndValidity({ emitEvent: false });
    this.shareForm.markAllAsTouched();

    const db = this.database();
    if (!db || this.isSubmitting() || this.shareForm.invalid) {
      return;
    }

    const raw = this.shareForm.getRawValue();
    const trimmedName = raw.name.trim();
    const expiresAtMs = parseDatetimeLocalToMs(raw.expires_at.trim());
    if (expiresAtMs === null) {
      return;
    }

    const existing = this.activeShareLink();
    const editing = this.isEditMode() && existing ? existing : null;

    let payload: ShareLinkPatchPayload | null = null;
    if (editing) {
      payload = {};
      if (trimmedName !== editing.name) {
        payload.name = trimmedName;
      }
      if (raw.expires_at.trim() !== this.initialExpiryString) {
        payload.expires_at = expiresAtMs;
      }
      if (payload.name === undefined && payload.expires_at === undefined) {
        this.closeModal();
        return;
      }
    }

    const seq = ++this.sessionSeq;
    this.isSubmitting.set(true);

    const request$ = editing
      ? this.shareLinkService.updateShareLink(db.id, editing.id, payload!, { silent: true })
      : this.shareLinkService.createShareLink(
          db.id,
          { name: trimmedName, expires_at: expiresAtMs },
          { silent: true },
        );

    const fallbackMsg = editing
      ? 'Failed to update share link.'
      : 'Failed to create share link.';

    request$
      .pipe(
        catchInlineHttpError(fallbackMsg, (msg) => {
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
      .subscribe((saved) => {
        if (seq !== this.sessionSeq) return;
        if (editing) {
          // Clear synchronously before close() evaluates the close guard.
          this.isSubmitting.set(false);
          this.modalService.close(ShareLinkModalComponent.MODAL_ID, true);
        } else {
          this.activeShareLink.set(saved);
          this.mode.set('view');
          this.revealTab.set('link');
          this.modalService.emitResult(ShareLinkModalComponent.MODAL_ID, true);
        }
      });
  }

  public closeModal(): void {
    this.modalService.close(ShareLinkModalComponent.MODAL_ID, false);
  }
}
