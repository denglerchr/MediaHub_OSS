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
  MAX_SHARE_LINK_LIFETIME_MS,
  ShareLinkModalData,
  ShareLinkModalMode,
  ShareLinkPatchPayload,
} from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { ShareLinkService } from '../../../core/services/share-link.service';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { copyTextToClipboard } from '../../../shared/utils/clipboard';
import { parseDatetimeLocalToMs, toDatetimeLocal } from '../../../shared/utils/datetime';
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

const EXPIRY_PRESETS: readonly ExpiryPreset[] = [
  { label: '24h', offsetMs: 24 * 60 * 60 * 1000 },
  { label: '7d', offsetMs: 7 * 24 * 60 * 60 * 1000 },
  { label: '30d', offsetMs: 30 * 24 * 60 * 60 * 1000 },
  { label: '90d', offsetMs: 90 * 24 * 60 * 60 * 1000 },
  // Subtract 1 minute so clicking "1 year" and submitting never races past the 365-day server cap.
  { label: '1 year', offsetMs: MAX_SHARE_LINK_LIFETIME_MS - 60 * 1000 },
];

const DEFAULT_PRESET_MS = 30 * 24 * 60 * 60 * 1000;

@Component({
  selector: 'app-share-link-modal',
  standalone: true,
  imports: [ReactiveFormsModule, ModalComponent],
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
  readonly maxDatetimeLocal = signal('');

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
    if (!unchangedInEdit) {
      const now = Date.now();
      if (parsedMs <= now) {
        return { pastDate: true };
      }
      if (parsedMs > now + MAX_SHARE_LINK_LIFETIME_MS) {
        return { exceedsMaxLifetime: true };
      }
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
      case 'view':
        return 'Share Link';
      case 'edit':
        return 'Edit Share Link';
      default:
        return 'Create Share Link';
    }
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
      this.mode.set('view');
      this.revealTab.set('qr');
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
    this.maxDatetimeLocal.set(toDatetimeLocal(now + MAX_SHARE_LINK_LIFETIME_MS));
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
    if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
      event.preventDefault();
      this.setRevealTab(this.revealTab() === 'link' ? 'qr' : 'link');
    }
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
