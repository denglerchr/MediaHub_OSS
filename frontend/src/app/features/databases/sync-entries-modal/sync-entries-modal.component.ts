import { DatePipe } from '@angular/common';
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
import { FormControl, NonNullableFormBuilder, ReactiveFormsModule } from '@angular/forms';
import { Subject } from 'rxjs';
import { finalize, takeUntil } from 'rxjs/operators';
import {
  Database,
  DatabaseSync,
  SyncBackfillOptions,
  SyncBackfillResponse,
  SyncEntriesModalData,
  SyncOutEntry,
  SyncOutStatus,
} from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { SyncService } from '../../../core/services/sync.service';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { catchInlineHttpError } from '../../../shared/utils/http-error';
import { optionalNonNegativeSafeIntValidator } from '../../../shared/utils/validation';

const STATUS_BADGE_CLASSES: Record<string, string> = {
  synced: 'badge-success',
  pending: 'badge-primary',
  in_progress: 'badge-warning',
  failed: 'badge-danger',
};

@Component({
  selector: 'app-sync-entries-modal',
  standalone: true,
  imports: [DatePipe, ReactiveFormsModule, ModalComponent],
  templateUrl: './sync-entries-modal.component.html',
  styleUrls: ['./sync-entries-modal.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SyncEntriesModalComponent implements OnInit {
  public static readonly MODAL_ID = 'syncEntriesModal';
  public readonly modalId = SyncEntriesModalComponent.MODAL_ID;
  public readonly pageSize = 50;

  private readonly fb = inject(NonNullableFormBuilder);
  private readonly modalService = inject(ModalService);
  private readonly syncService = inject(SyncService);
  private readonly destroyRef = inject(DestroyRef);
  private readonly cancelLoads$ = new Subject<void>();

  readonly database = signal<Database | null>(null);
  readonly syncRule = signal<DatabaseSync | null>(null);
  readonly syncEnabled = signal(false);
  readonly modalTitle = computed(() => {
    const rule = this.syncRule();
    return rule ? `Sync Queue & Backfill: ${rule.name}` : 'Sync Queue & Backfill';
  });

  readonly entries = signal<SyncOutEntry[]>([]);
  readonly statusFilter = signal<SyncOutStatus | ''>('');
  readonly offset = signal(0);
  readonly hasNextPage = signal(false);

  readonly isLoadingEntries = signal(false);
  readonly entriesError = signal<string | null>(null);

  public backfillForm = this.fb.group({
    idstart: new FormControl<string | number | null>('', {
      validators: [optionalNonNegativeSafeIntValidator],
    }),
    retry_failed: [false],
  });
  readonly isBackfilling = signal(false);
  readonly backfillError = signal<string | null>(null);
  readonly backfillResult = signal<SyncBackfillResponse | null>(null);
  readonly hasChanges = signal(false);

  private loadSeq = 0;
  private backfillSeq = 0;

  ngOnInit(): void {
    this.modalService.registerCloseGuard(
      SyncEntriesModalComponent.MODAL_ID,
      () => !this.isBackfilling(),
    );
    this.destroyRef.onDestroy(() => {
      this.modalService.unregisterCloseGuard(SyncEntriesModalComponent.MODAL_ID);
      this.cancelLoads$.next();
      this.cancelLoads$.complete();
    });

    this.modalService
      .getModalEvents(SyncEntriesModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' && event.data) {
          this.openFromData(event.data as SyncEntriesModalData);
        } else if (event.action === 'close') {
          this.resetState();
        }
      });
  }

  private openFromData(data: SyncEntriesModalData): void {
    this.resetState();
    this.database.set(data.database);
    this.syncRule.set(data.syncRule);
    this.syncEnabled.set(data.syncEnabled);
    this.loadEntries();
  }

  private resetState(): void {
    this.loadSeq++;
    this.backfillSeq++;
    this.cancelLoads$.next();
    this.database.set(null);
    this.syncRule.set(null);
    this.syncEnabled.set(false);
    this.entries.set([]);
    this.statusFilter.set('');
    this.offset.set(0);
    this.hasNextPage.set(false);
    this.isLoadingEntries.set(false);
    this.entriesError.set(null);
    this.backfillError.set(null);
    this.backfillResult.set(null);
    this.isBackfilling.set(false);
    this.hasChanges.set(false);
    this.backfillForm.reset({
      idstart: '',
      retry_failed: false,
    });
  }

  loadEntries(): void {
    const db = this.database();
    const rule = this.syncRule();
    if (!db || !rule) return;

    this.cancelLoads$.next();
    const seq = ++this.loadSeq;
    this.isLoadingEntries.set(true);
    this.entriesError.set(null);

    this.syncService
      .listSyncEntries(
        db.id,
        rule.id,
        {
          status: this.statusFilter(),
          limit: this.pageSize + 1,
          offset: this.offset(),
        },
        { silent: true },
      )
      .pipe(
        takeUntil(this.cancelLoads$),
        catchInlineHttpError('Failed to load sync entries.', (msg) => {
          if (seq === this.loadSeq) {
            this.entries.set([]);
            this.hasNextPage.set(false);
            this.entriesError.set(msg);
          }
        }),
        finalize(() => {
          if (seq === this.loadSeq) {
            this.isLoadingEntries.set(false);
          }
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe((rows) => {
        if (seq !== this.loadSeq) return;
        const list = rows || [];
        this.hasNextPage.set(list.length > this.pageSize);
        this.entries.set(list.slice(0, this.pageSize));
      });
  }

  onStatusFilterChange(nextStatus: SyncOutStatus | ''): void {
    this.statusFilter.set(nextStatus);
    this.offset.set(0);
    this.loadEntries();
  }

  prevPage(): void {
    if (this.offset() <= 0) return;
    this.offset.update((v) => Math.max(0, v - this.pageSize));
    this.loadEntries();
  }

  nextPage(): void {
    if (!this.hasNextPage()) return;
    this.offset.update((v) => v + this.pageSize);
    this.loadEntries();
  }

  entryTimestamp(item: SyncOutEntry): number | null {
    return item.status === 'synced' ? item.remote_created_at : item.next_retry_at;
  }

  statusBadgeClass(status: string): string {
    return STATUS_BADGE_CLASSES[status] ?? 'badge-neutral';
  }

  onRunBackfill(): void {
    this.backfillError.set(null);
    this.backfillResult.set(null);
    this.backfillForm.markAllAsTouched();

    const db = this.database();
    const rule = this.syncRule();
    if (!db || !rule || !this.syncEnabled() || this.isBackfilling() || this.backfillForm.invalid) {
      return;
    }

    const raw = this.backfillForm.getRawValue();
    const opts: SyncBackfillOptions = {
      retry_failed: Boolean(raw.retry_failed),
    };

    if (raw.idstart !== null && raw.idstart !== undefined && String(raw.idstart).trim() !== '') {
      opts.idstart = Number(String(raw.idstart).trim());
    }

    const seq = ++this.backfillSeq;
    this.isBackfilling.set(true);

    this.syncService
      .backfillSync(db.id, rule.id, opts, { silent: true })
      .pipe(
        catchInlineHttpError('Backfill failed.', (msg) => {
          if (seq === this.backfillSeq) {
            this.backfillError.set(msg);
          }
        }),
        finalize(() => {
          if (seq === this.backfillSeq) {
            this.isBackfilling.set(false);
          }
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe((res) => {
        if (seq !== this.backfillSeq) return;
        this.backfillResult.set(res);
        this.syncRule.update((cur) => (cur ? { ...cur, sync_cursor_id: res.sync_cursor_id } : cur));
        this.hasChanges.set(true);
        this.modalService.emitResult(SyncEntriesModalComponent.MODAL_ID, true);
        this.offset.set(0);
        this.loadEntries();
      });
  }

  onClose(): void {
    this.modalService.close(SyncEntriesModalComponent.MODAL_ID, this.hasChanges());
  }
}
