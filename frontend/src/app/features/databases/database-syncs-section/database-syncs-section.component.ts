import { DatePipe } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
} from '@angular/core';
import { takeUntilDestroyed, toObservable } from '@angular/core/rxjs-interop';
import { EMPTY, Subject } from 'rxjs';
import {
  catchError,
  distinctUntilChanged,
  filter,
  finalize,
  map,
  startWith,
  switchMap,
  tap,
} from 'rxjs/operators';
import {
  ConfirmationModalData,
  Database,
  DatabaseSync,
  SyncTestResult,
} from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { SyncService } from '../../../core/services/sync.service';
import { summarizeFilter } from '../../../shared/components/filter-group-editor/filter-group.utils';
import { isOutboundErrorActive } from '../../../shared/utils/validation';
import { SyncEntriesModalComponent } from '../sync-entries-modal/sync-entries-modal.component';
import { SyncModalComponent } from '../sync-modal/sync-modal.component';

export interface SyncsSummary {
  total: number;
  active: number;
  pending: number;
  failed: number;
}

export interface SyncRowView {
  rule: DatabaseSync;
  filterText: string;
  staticKeysLabel: string;
  errorActive: boolean;
  testResult: SyncTestResult | null;
}

@Component({
  selector: 'app-database-syncs-section',
  standalone: true,
  imports: [DatePipe],
  templateUrl: './database-syncs-section.component.html',
  styleUrls: ['../shared/outbound-section.css', './database-syncs-section.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DatabaseSyncsSectionComponent {
  readonly database = input<Database | null>(null);
  readonly syncEnabled = input(false);
  readonly appInfoLoaded = input(true);
  readonly summaryChange = output<SyncsSummary>();

  private readonly syncService = inject(SyncService);
  private readonly modalService = inject(ModalService);
  private readonly notificationService = inject(NotificationService);
  private readonly destroyRef = inject(DestroyRef);

  readonly syncRules = signal<DatabaseSync[]>([]);
  readonly isLoading = signal(false);
  readonly loadError = signal<string | null>(null);
  readonly mutatingId = signal<string | null>(null);
  readonly testingId = signal<string | null>(null);
  readonly testResults = signal<Record<string, SyncTestResult>>({});

  readonly rows = computed<SyncRowView[]>(() => {
    const results = this.testResults();
    return this.syncRules().map((rule) => ({
      rule,
      filterText: summarizeFilter(rule.filter, 'All ready entries'),
      staticKeysLabel: Object.keys(rule.static_fields || {}).join(', '),
      errorActive: isOutboundErrorActive(rule.last_error, rule.last_error_at, rule.last_synced_at),
      testResult: results[rule.id] ?? null,
    }));
  });

  readonly summary = computed<SyncsSummary>(() => {
    const rules = this.syncRules();
    return {
      total: rules.length,
      active: rules.filter((s) => s.enabled).length,
      pending: rules.reduce(
        (sum, s) => sum + (s.pending_count || 0) + (s.in_progress_count || 0),
        0,
      ),
      failed: rules.reduce((sum, s) => sum + (s.failed_count || 0), 0),
    };
  });

  private readonly refresh$ = new Subject<void>();
  private mutationSeq = 0;
  private testSeq = 0;

  constructor() {
    effect(() => {
      this.summaryChange.emit(this.summary());
    });

    toObservable(this.database)
      .pipe(
        map((db) => db?.id ?? null),
        distinctUntilChanged(),
        tap(() => {
          this.mutationSeq++;
          this.testSeq++;
          this.loadError.set(null);
          this.mutatingId.set(null);
          this.testingId.set(null);
          this.testResults.set({});
          this.syncRules.set([]);
        }),
        switchMap((dbId) => {
          if (!dbId) {
            this.isLoading.set(false);
            return EMPTY;
          }
          return this.refresh$.pipe(
            startWith(undefined),
            switchMap(() => {
              this.isLoading.set(true);
              this.loadError.set(null);
              return this.syncService.listSyncs(dbId).pipe(
                tap((rules) => this.syncRules.set(rules || [])),
                catchError(() => {
                  this.loadError.set('Failed to load sync targets.');
                  return EMPTY;
                }),
                finalize(() => this.isLoading.set(false)),
              );
            }),
          );
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe();
  }

  public loadSyncs(): void {
    if (!this.database()) return;
    this.refresh$.next();
  }

  public openCreateModal(): void {
    const db = this.database();
    if (!db || !this.syncEnabled()) return;
    this.modalService
      .open(SyncModalComponent.MODAL_ID, { database: db })
      .pipe(
        filter((result) => Boolean(result) && this.database()?.id === db.id),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(() => {
        this.loadSyncs();
      });
  }

  public openEditModal(rule: DatabaseSync): void {
    const db = this.database();
    if (!db || !this.syncEnabled()) return;
    this.modalService
      .open(SyncModalComponent.MODAL_ID, { database: db, syncRule: rule })
      .pipe(
        filter((result) => Boolean(result) && this.database()?.id === db.id),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(() => {
        this.dismissTestResult(rule.id);
        this.loadSyncs();
      });
  }

  public openQueueModal(rule: DatabaseSync): void {
    const db = this.database();
    if (!db) return;
    this.modalService
      .open(SyncEntriesModalComponent.MODAL_ID, {
        database: db,
        syncRule: rule,
        syncEnabled: this.syncEnabled(),
      })
      .pipe(
        filter((result) => result === true && this.database()?.id === db.id),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(() => {
        this.loadSyncs();
      });
  }

  public onToggleEnabled(rule: DatabaseSync): void {
    const db = this.database();
    if (!db || !this.syncEnabled() || this.mutatingId()) return;
    const dbId = db.id;
    const seq = ++this.mutationSeq;
    this.mutatingId.set(rule.id);

    this.syncService
      .updateSync(dbId, rule.id, { enabled: !rule.enabled })
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.mutationSeq && this.mutatingId() === rule.id) {
            this.mutatingId.set(null);
          }
        }),
      )
      .subscribe({
        next: (updated) => {
          if (seq !== this.mutationSeq || this.database()?.id !== dbId) return;
          this.syncRules.update((items) =>
            items.map((item) => (item.id === updated.id ? updated : item)),
          );
        },
        error: () => {},
      });
  }

  public onTestConnection(rule: DatabaseSync): void {
    const db = this.database();
    if (!db || !this.syncEnabled() || this.testingId()) return;
    const dbId = db.id;
    const seq = ++this.testSeq;
    this.testingId.set(rule.id);

    this.syncService
      .testSync(dbId, rule.id)
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.testSeq && this.testingId() === rule.id) {
            this.testingId.set(null);
          }
        }),
      )
      .subscribe({
        next: (res) => {
          if (seq !== this.testSeq || this.database()?.id !== dbId) return;
          this.testResults.update((prev) => ({ ...prev, [rule.id]: res }));
          if (res.success) {
            this.notificationService.showSuccess(
              `Sync target '${rule.name}' connected to '${res.remote_database_name}' (${res.latency_ms} ms).`,
            );
          } else {
            this.notificationService.showError(
              `Sync test failed for '${rule.name}': ${res.error || 'Connection check failed'}`,
            );
          }
        },
        error: () => {},
      });
  }

  public dismissTestResult(syncId: string): void {
    if (!(syncId in this.testResults())) return;
    this.testResults.update((prev) => {
      const copy = { ...prev };
      delete copy[syncId];
      return copy;
    });
  }

  public onDeleteSync(rule: DatabaseSync): void {
    const db = this.database();
    if (!db || this.mutatingId()) return;
    const dbId = db.id;
    const seq = ++this.mutationSeq;

    const modalData: ConfirmationModalData = {
      title: 'Delete Sync Target',
      message: `Delete sync target '${rule.name}'? This clears its local outbound queue state only and never deletes entries on the Central server.`,
      confirmText: 'Delete Sync Target',
    };

    this.modalService
      .confirm(modalData)
      .pipe(
        filter(
          (confirmed) =>
            Boolean(confirmed) && seq === this.mutationSeq && this.database()?.id === dbId,
        ),
        switchMap(() => {
          this.mutatingId.set(rule.id);
          return this.syncService.deleteSync(dbId, rule.id).pipe(
            finalize(() => {
              if (seq === this.mutationSeq && this.mutatingId() === rule.id) {
                this.mutatingId.set(null);
              }
            }),
          );
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: () => {
          if (seq !== this.mutationSeq || this.database()?.id !== dbId) return;
          this.dismissTestResult(rule.id);
          this.syncRules.update((items) => items.filter((item) => item.id !== rule.id));
        },
        error: () => {},
      });
  }
}
