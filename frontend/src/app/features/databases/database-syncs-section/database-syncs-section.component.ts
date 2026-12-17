import { CommonModule } from '@angular/common';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  DestroyRef,
  EventEmitter,
  Input,
  OnChanges,
  Output,
  SimpleChanges,
  inject,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { filter, finalize } from 'rxjs/operators';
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
import { SyncEntriesModalComponent } from '../sync-entries-modal/sync-entries-modal.component';
import { SyncModalComponent } from '../sync-modal/sync-modal.component';

export interface SyncsSummary {
  total: number;
  active: number;
  pending: number;
  failed: number;
}

@Component({
  selector: 'app-database-syncs-section',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './database-syncs-section.component.html',
  styleUrls: ['./database-syncs-section.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DatabaseSyncsSectionComponent implements OnChanges {
  @Input() database: Database | null = null;
  @Input() syncEnabled = false;

  @Output() summaryChange = new EventEmitter<SyncsSummary>();

  public syncRules: DatabaseSync[] = [];
  public isLoading = false;
  public loadError: string | null = null;
  public mutatingId: string | null = null;
  public testingId: string | null = null;
  public testResults: Record<string, SyncTestResult> = {};

  private loadedDbId: string | null = null;
  private loadSeq = 0;
  private readonly destroyRef = inject(DestroyRef);

  constructor(
    private syncService: SyncService,
    private modalService: ModalService,
    private notificationService: NotificationService,
    private cdr: ChangeDetectorRef,
  ) {}

  ngOnChanges(changes: SimpleChanges): void {
    if (changes['database']) {
      const nextId = this.database?.id ?? null;
      if (nextId !== this.loadedDbId) {
        this.loadedDbId = nextId;
        this.loadSeq++;
        this.syncRules = [];
        this.loadError = null;
        this.mutatingId = null;
        this.testingId = null;
        this.testResults = {};
        if (nextId) {
          this.loadSyncs();
        } else {
          this.isLoading = false;
          this.emitSummary();
        }
      }
    }
  }

  public loadSyncs(): void {
    if (!this.database) return;
    const dbId = this.database.id;
    const seq = ++this.loadSeq;
    this.isLoading = true;
    this.loadError = null;
    this.cdr.markForCheck();

    this.syncService
      .listSyncs(dbId)
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.loadSeq) {
            this.isLoading = false;
            this.cdr.markForCheck();
          }
        }),
      )
      .subscribe({
        next: (rules) => {
          if (seq !== this.loadSeq || this.database?.id !== dbId) return;
          this.syncRules = rules || [];
          this.emitSummary();
          this.cdr.markForCheck();
        },
        error: () => {
          if (seq !== this.loadSeq || this.database?.id !== dbId) return;
          this.loadError = 'Failed to load sync targets.';
          this.cdr.markForCheck();
        },
      });
  }

  public openCreateModal(): void {
    if (!this.database || !this.syncEnabled) return;
    this.modalService
      .open(SyncModalComponent.MODAL_ID, { database: this.database })
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe(() => {
        this.loadSyncs();
      });
  }

  public openEditModal(rule: DatabaseSync): void {
    if (!this.database || !this.syncEnabled) return;
    this.modalService
      .open(SyncModalComponent.MODAL_ID, { database: this.database, syncRule: rule })
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe(() => {
        delete this.testResults[rule.id];
        this.loadSyncs();
      });
  }

  public openQueueModal(rule: DatabaseSync): void {
    if (!this.database) return;
    this.modalService
      .open(SyncEntriesModalComponent.MODAL_ID, {
        database: this.database,
        syncRule: rule,
        syncEnabled: this.syncEnabled,
      })
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((result) => {
        if (result !== false) {
          this.loadSyncs();
        }
      });
  }

  public onToggleEnabled(rule: DatabaseSync): void {
    if (!this.database || !this.syncEnabled || this.mutatingId) return;
    const dbId = this.database.id;
    this.mutatingId = rule.id;
    this.cdr.markForCheck();

    this.syncService
      .updateSync(dbId, rule.id, { enabled: !rule.enabled })
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (this.database?.id === dbId && this.mutatingId === rule.id) {
            this.mutatingId = null;
            this.cdr.markForCheck();
          }
        }),
      )
      .subscribe({
        next: (updated) => {
          if (this.database?.id !== dbId) return;
          this.syncRules = this.syncRules.map((item) => (item.id === updated.id ? updated : item));
          this.emitSummary();
        },
        error: () => {},
      });
  }

  public onTestConnection(rule: DatabaseSync): void {
    if (!this.database || !this.syncEnabled || this.testingId) return;
    const dbId = this.database.id;
    this.testingId = rule.id;
    this.cdr.markForCheck();

    this.syncService
      .testSync(dbId, rule.id)
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (this.database?.id === dbId && this.testingId === rule.id) {
            this.testingId = null;
            this.cdr.markForCheck();
          }
        }),
      )
      .subscribe({
        next: (res) => {
          if (this.database?.id !== dbId) return;
          this.testResults = { ...this.testResults, [rule.id]: res };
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
    const copy = { ...this.testResults };
    delete copy[syncId];
    this.testResults = copy;
  }

  public onDeleteSync(rule: DatabaseSync): void {
    if (!this.database || this.mutatingId) return;
    const dbId = this.database.id;

    const modalData: ConfirmationModalData = {
      title: 'Delete Sync Target',
      message: `Delete sync target '${rule.name}'? This clears its local outbound queue state only and never deletes entries on the Central server.`,
      confirmText: 'Delete Sync Target',
    };

    this.modalService
      .confirm(modalData)
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe(() => {
        this.mutatingId = rule.id;
        this.cdr.markForCheck();

        this.syncService
          .deleteSync(dbId, rule.id)
          .pipe(
            takeUntilDestroyed(this.destroyRef),
            finalize(() => {
              if (this.database?.id === dbId && this.mutatingId === rule.id) {
                this.mutatingId = null;
                this.cdr.markForCheck();
              }
            }),
          )
          .subscribe({
            next: () => {
              if (this.database?.id !== dbId) return;
              this.dismissTestResult(rule.id);
              this.syncRules = this.syncRules.filter((item) => item.id !== rule.id);
              this.emitSummary();
            },
            error: () => {},
          });
      });
  }

  public formatFilter(rule: DatabaseSync): string {
    return summarizeFilter(rule.filter);
  }

  public staticFieldKeys(rule: DatabaseSync): string[] {
    return Object.keys(rule.static_fields || {});
  }

  public isErrorActive(rule: DatabaseSync): boolean {
    if (!rule.last_error) return false;
    if (rule.last_error_at === null) return true;
    if (rule.last_synced_at === null) return true;
    return rule.last_error_at >= rule.last_synced_at;
  }

  private emitSummary(): void {
    const total = this.syncRules.length;
    const active = this.syncRules.filter((s) => s.enabled).length;
    const pending = this.syncRules.reduce(
      (sum, s) => sum + (s.pending_count || 0) + (s.in_progress_count || 0),
      0,
    );
    const failed = this.syncRules.reduce((sum, s) => sum + (s.failed_count || 0), 0);
    this.summaryChange.emit({ total, active, pending, failed });
  }

  trackById(_index: number, item: DatabaseSync): string {
    return item.id;
  }
}
