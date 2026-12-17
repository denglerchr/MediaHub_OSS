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
import { Database, DatabaseWebhook, ConfirmationModalData } from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { WebhookService } from '../../../core/services/webhook.service';
import { summarizeFilter } from '../../../shared/components/filter-group-editor/filter-group.utils';
import { WebhookModalComponent } from '../webhook-modal/webhook-modal.component';

export interface WebhooksSummary {
  total: number;
  active: number;
  hasErrors: boolean;
}

@Component({
  selector: 'app-database-webhooks-section',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './database-webhooks-section.component.html',
  styleUrls: ['./database-webhooks-section.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DatabaseWebhooksSectionComponent implements OnChanges {
  @Input() database: Database | null = null;
  @Input() webhooksEnabled = false;

  @Output() summaryChange = new EventEmitter<WebhooksSummary>();

  public webhooks: DatabaseWebhook[] = [];
  public isLoading = false;
  public loadError: string | null = null;
  public mutatingId: string | null = null;
  public testingId: string | null = null;

  private loadedDbId: string | null = null;
  private loadSeq = 0;
  private readonly destroyRef = inject(DestroyRef);

  constructor(
    private webhookService: WebhookService,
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
        this.webhooks = [];
        this.loadError = null;
        this.mutatingId = null;
        this.testingId = null;
        if (nextId) {
          this.loadWebhooks();
        } else {
          this.isLoading = false;
          this.emitSummary();
        }
      }
    }
  }

  public loadWebhooks(): void {
    if (!this.database) return;
    const dbId = this.database.id;
    const seq = ++this.loadSeq;
    this.isLoading = true;
    this.loadError = null;
    this.cdr.markForCheck();

    this.webhookService
      .listWebhooks(dbId)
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
        next: (items) => {
          if (seq !== this.loadSeq || this.database?.id !== dbId) return;
          this.webhooks = items || [];
          this.emitSummary();
          this.cdr.markForCheck();
        },
        error: () => {
          if (seq !== this.loadSeq || this.database?.id !== dbId) return;
          this.loadError = 'Failed to load webhooks.';
          this.cdr.markForCheck();
        },
      });
  }

  public openCreateModal(): void {
    if (!this.database || !this.webhooksEnabled) return;
    this.modalService
      .open(WebhookModalComponent.MODAL_ID, { database: this.database })
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe(() => {
        this.loadWebhooks();
      });
  }

  public openEditModal(wh: DatabaseWebhook): void {
    if (!this.database || !this.webhooksEnabled) return;
    this.modalService
      .open(WebhookModalComponent.MODAL_ID, { database: this.database, webhook: wh })
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe(() => {
        this.loadWebhooks();
      });
  }

  public onToggleEnabled(wh: DatabaseWebhook): void {
    if (!this.database || !this.webhooksEnabled || this.mutatingId) return;
    const dbId = this.database.id;
    this.mutatingId = wh.id;
    this.cdr.markForCheck();

    this.webhookService
      .updateWebhook(dbId, wh.id, { enabled: !wh.enabled })
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (this.database?.id === dbId && this.mutatingId === wh.id) {
            this.mutatingId = null;
            this.cdr.markForCheck();
          }
        }),
      )
      .subscribe({
        next: (updated) => {
          if (this.database?.id !== dbId) return;
          this.webhooks = this.webhooks.map((item) => (item.id === updated.id ? updated : item));
          this.emitSummary();
        },
        error: () => {},
      });
  }

  public onTestWebhook(wh: DatabaseWebhook): void {
    if (!this.database || !this.webhooksEnabled || this.testingId) return;
    const dbId = this.database.id;
    this.testingId = wh.id;
    this.cdr.markForCheck();

    this.webhookService
      .testWebhook(dbId, wh.id)
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (this.database?.id === dbId && this.testingId === wh.id) {
            this.testingId = null;
            this.cdr.markForCheck();
          }
        }),
      )
      .subscribe({
        next: (res) => {
          if (this.database?.id !== dbId) return;
          if (res.success) {
            this.notificationService.showSuccess(
              `Webhook '${wh.name}' test succeeded (HTTP ${res.status_code}, ${res.latency_ms} ms).`,
            );
          } else {
            this.notificationService.showError(
              `Webhook '${wh.name}' test failed: ${res.error || 'HTTP ' + res.status_code}`,
            );
          }
          this.loadWebhooks();
        },
        error: () => {},
      });
  }

  public onDeleteWebhook(wh: DatabaseWebhook): void {
    if (!this.database || this.mutatingId) return;
    const dbId = this.database.id;

    const modalData: ConfirmationModalData = {
      title: 'Delete Webhook',
      message: `Delete webhook '${wh.name}'? This removes it immediately and stops future event deliveries.`,
      confirmText: 'Delete Webhook',
    };

    this.modalService
      .confirm(modalData)
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe(() => {
        this.mutatingId = wh.id;
        this.cdr.markForCheck();

        this.webhookService
          .deleteWebhook(dbId, wh.id)
          .pipe(
            takeUntilDestroyed(this.destroyRef),
            finalize(() => {
              if (this.database?.id === dbId && this.mutatingId === wh.id) {
                this.mutatingId = null;
                this.cdr.markForCheck();
              }
            }),
          )
          .subscribe({
            next: () => {
              if (this.database?.id !== dbId) return;
              this.webhooks = this.webhooks.filter((item) => item.id !== wh.id);
              this.emitSummary();
            },
            error: () => {},
          });
      });
  }

  public formatFilter(wh: DatabaseWebhook): string {
    return summarizeFilter(wh.filter);
  }

  public headerCount(wh: DatabaseWebhook): number {
    return Object.keys(wh.headers || {}).length;
  }

  public isErrorActive(wh: DatabaseWebhook): boolean {
    if (!wh.last_error) return false;
    if (wh.last_error_at === null) return true;
    return wh.last_error_at >= wh.last_triggered_at;
  }

  private emitSummary(): void {
    const total = this.webhooks.length;
    const active = this.webhooks.filter((w) => w.enabled).length;
    const hasErrors = this.webhooks.some((w) => this.isErrorActive(w));
    this.summaryChange.emit({ total, active, hasErrors });
  }

  trackById(_index: number, item: DatabaseWebhook): string {
    return item.id;
  }
}
