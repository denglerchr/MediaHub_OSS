import { CommonModule } from '@angular/common';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  DestroyRef,
  OnInit,
  inject,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import {
  FormBuilder,
  FormGroup,
  FormsModule,
  ReactiveFormsModule,
  Validators,
} from '@angular/forms';
import { finalize } from 'rxjs/operators';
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
import { extractHttpErrorMessage } from '../../../shared/utils/http-error';

@Component({
  selector: 'app-sync-entries-modal',
  standalone: true,
  imports: [CommonModule, FormsModule, ReactiveFormsModule, ModalComponent],
  templateUrl: './sync-entries-modal.component.html',
  styleUrls: ['./sync-entries-modal.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class SyncEntriesModalComponent implements OnInit {
  public static readonly MODAL_ID = 'syncEntriesModal';
  public readonly modalId = SyncEntriesModalComponent.MODAL_ID;
  public readonly pageSize = 50;

  public database: Database | null = null;
  public syncRule: DatabaseSync | null = null;
  public syncEnabled = false;

  public entries: SyncOutEntry[] = [];
  public statusFilter: SyncOutStatus | '' = '';
  public offset = 0;
  public hasNextPage = false;

  public isLoadingEntries = false;
  public entriesError: string | null = null;

  public backfillForm: FormGroup;
  public isBackfilling = false;
  public backfillError: string | null = null;
  public backfillResult: SyncBackfillResponse | null = null;
  public hasChanges = false;

  private loadSeq = 0;
  private backfillSeq = 0;
  private readonly destroyRef = inject(DestroyRef);

  constructor(
    private fb: FormBuilder,
    private modalService: ModalService,
    private syncService: SyncService,
    private cdr: ChangeDetectorRef,
  ) {
    this.backfillForm = this.fb.group({
      idstart: ['', [Validators.pattern(/^\d*$/)]],
      retry_failed: [false],
    });
  }

  ngOnInit(): void {
    this.modalService
      .getModalEvents(SyncEntriesModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' && event.data) {
          this.openFromData(event.data as SyncEntriesModalData);
        } else if (event.action === 'close') {
          this.resetState();
        }
        this.cdr.markForCheck();
      });
  }

  private openFromData(data: SyncEntriesModalData): void {
    this.loadSeq++;
    this.backfillSeq++;
    this.database = data.database;
    this.syncRule = data.syncRule;
    this.syncEnabled = data.syncEnabled;
    this.statusFilter = '';
    this.offset = 0;
    this.entries = [];
    this.hasNextPage = false;
    this.entriesError = null;
    this.backfillError = null;
    this.backfillResult = null;
    this.isBackfilling = false;
    this.hasChanges = false;
    this.backfillForm.reset({
      idstart: '',
      retry_failed: false,
    });
    this.loadEntries();
  }

  private resetState(): void {
    this.loadSeq++;
    this.backfillSeq++;
    this.database = null;
    this.syncRule = null;
    this.entries = [];
    this.entriesError = null;
    this.backfillError = null;
    this.backfillResult = null;
    this.isLoadingEntries = false;
    this.isBackfilling = false;
  }

  loadEntries(): void {
    if (!this.database || !this.syncRule) return;
    const seq = ++this.loadSeq;
    this.isLoadingEntries = true;
    this.entriesError = null;
    this.cdr.markForCheck();

    this.syncService
      .listSyncEntries(
        this.database.id,
        this.syncRule.id,
        {
          status: this.statusFilter,
          limit: this.pageSize,
          offset: this.offset,
        },
        { silent: true },
      )
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.loadSeq) {
            this.isLoadingEntries = false;
            this.cdr.markForCheck();
          }
        }),
      )
      .subscribe({
        next: (rows) => {
          if (seq !== this.loadSeq) return;
          this.entries = rows || [];
          this.hasNextPage = this.entries.length === this.pageSize;
          this.cdr.markForCheck();
        },
        error: (err) => {
          if (seq !== this.loadSeq) return;
          extractHttpErrorMessage(err, { fallback: 'Failed to load sync entries.' })
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe((msg) => {
              if (seq !== this.loadSeq) return;
              this.entriesError = msg;
              this.cdr.markForCheck();
            });
        },
      });
  }

  onStatusFilterChange(): void {
    this.offset = 0;
    this.loadEntries();
  }

  prevPage(): void {
    if (this.offset <= 0) return;
    this.offset = Math.max(0, this.offset - this.pageSize);
    this.loadEntries();
  }

  nextPage(): void {
    if (!this.hasNextPage) return;
    this.offset += this.pageSize;
    this.loadEntries();
  }

  onRunBackfill(): void {
    this.backfillError = null;
    this.backfillResult = null;
    this.backfillForm.markAllAsTouched();

    if (
      !this.database ||
      !this.syncRule ||
      !this.syncEnabled ||
      this.isBackfilling ||
      this.backfillForm.invalid
    ) {
      this.cdr.markForCheck();
      return;
    }

    const raw = this.backfillForm.value as {
      idstart: number | string | null;
      retry_failed: boolean;
    };

    const opts: SyncBackfillOptions = {
      retry_failed: Boolean(raw.retry_failed),
    };

    if (raw.idstart !== null && raw.idstart !== undefined && String(raw.idstart).trim() !== '') {
      const parsedStart = Number(String(raw.idstart).trim());
      if (!Number.isInteger(parsedStart) || parsedStart < 0) {
        this.backfillError = 'Min Entry ID must be a non-negative integer.';
        this.cdr.markForCheck();
        return;
      }
      opts.idstart = parsedStart;
    }

    const seq = ++this.backfillSeq;
    this.isBackfilling = true;
    this.cdr.markForCheck();

    this.syncService
      .backfillSync(this.database.id, this.syncRule.id, opts, { silent: true })
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.backfillSeq) {
            this.isBackfilling = false;
            this.cdr.markForCheck();
          }
        }),
      )
      .subscribe({
        next: (res) => {
          if (seq !== this.backfillSeq) return;
          this.backfillResult = res;
          if (this.syncRule) {
            this.syncRule = { ...this.syncRule, sync_cursor_id: res.sync_cursor_id };
          }
          this.hasChanges = true;
          this.offset = 0;
          this.loadEntries();
          this.cdr.markForCheck();
        },
        error: (err) => {
          if (seq !== this.backfillSeq) return;
          extractHttpErrorMessage(err, { fallback: 'Backfill failed.' })
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe((msg) => {
              if (seq !== this.backfillSeq) return;
              this.backfillError = msg;
              this.cdr.markForCheck();
            });
        },
      });
  }

  onClose(): void {
    this.modalService.close(SyncEntriesModalComponent.MODAL_ID, this.hasChanges);
  }

  trackByEntryId(_index: number, item: SyncOutEntry): number {
    return item.local_entry_id;
  }
}
