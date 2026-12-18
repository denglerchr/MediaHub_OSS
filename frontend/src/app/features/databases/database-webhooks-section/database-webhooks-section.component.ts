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
import { ConfirmationModalData, Database, DatabaseWebhook } from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { WebhookService } from '../../../core/services/webhook.service';
import { summarizeFilter } from '../../../shared/components/filter-group-editor/filter-group.utils';
import { isOutboundErrorActive } from '../../../shared/utils/validation';
import { WebhookModalComponent } from '../webhook-modal/webhook-modal.component';

export interface WebhooksSummary {
  total: number;
  active: number;
  hasErrors: boolean;
}

export interface WebhookRowView {
  wh: DatabaseWebhook;
  filterText: string;
  headerCount: number;
  errorActive: boolean;
}

@Component({
  selector: 'app-database-webhooks-section',
  standalone: true,
  imports: [DatePipe],
  templateUrl: './database-webhooks-section.component.html',
  styleUrls: ['../shared/outbound-section.css', './database-webhooks-section.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DatabaseWebhooksSectionComponent {
  readonly database = input<Database | null>(null);
  readonly webhooksEnabled = input(false);
  readonly appInfoLoaded = input(true);
  readonly summaryChange = output<WebhooksSummary>();

  private readonly webhookService = inject(WebhookService);
  private readonly modalService = inject(ModalService);
  private readonly notificationService = inject(NotificationService);
  private readonly destroyRef = inject(DestroyRef);

  readonly webhooks = signal<DatabaseWebhook[]>([]);
  readonly isLoading = signal(false);
  readonly loadError = signal<string | null>(null);
  readonly mutatingId = signal<string | null>(null);
  readonly testingId = signal<string | null>(null);

  readonly rows = computed<WebhookRowView[]>(() =>
    this.webhooks().map((wh) => ({
      wh,
      filterText: summarizeFilter(wh.filter, 'All matching events'),
      headerCount: Object.keys(wh.headers || {}).length,
      errorActive: isOutboundErrorActive(wh.last_error, wh.last_error_at, wh.last_triggered_at),
    })),
  );

  readonly summary = computed<WebhooksSummary>(() => {
    const items = this.webhooks();
    return {
      total: items.length,
      active: items.filter((w) => w.enabled).length,
      hasErrors: items.some((w) =>
        isOutboundErrorActive(w.last_error, w.last_error_at, w.last_triggered_at),
      ),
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
          this.webhooks.set([]);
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
              return this.webhookService.listWebhooks(dbId).pipe(
                tap((items) => this.webhooks.set(items || [])),
                catchError(() => {
                  this.loadError.set('Failed to load webhooks.');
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

  public loadWebhooks(): void {
    if (!this.database()) return;
    this.refresh$.next();
  }

  public openCreateModal(): void {
    const db = this.database();
    if (!db || !this.webhooksEnabled()) return;
    this.modalService
      .open(WebhookModalComponent.MODAL_ID, { database: db })
      .pipe(
        filter((result) => Boolean(result) && this.database()?.id === db.id),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(() => {
        this.loadWebhooks();
      });
  }

  public openEditModal(wh: DatabaseWebhook): void {
    const db = this.database();
    if (!db || !this.webhooksEnabled()) return;
    this.modalService
      .open(WebhookModalComponent.MODAL_ID, { database: db, webhook: wh })
      .pipe(
        filter((result) => Boolean(result) && this.database()?.id === db.id),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(() => {
        this.loadWebhooks();
      });
  }

  public onToggleEnabled(wh: DatabaseWebhook): void {
    const db = this.database();
    if (!db || !this.webhooksEnabled() || this.mutatingId()) return;
    const dbId = db.id;
    const seq = ++this.mutationSeq;
    this.mutatingId.set(wh.id);

    this.webhookService
      .updateWebhook(dbId, wh.id, { enabled: !wh.enabled })
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.mutationSeq && this.mutatingId() === wh.id) {
            this.mutatingId.set(null);
          }
        }),
      )
      .subscribe({
        next: (updated) => {
          if (seq !== this.mutationSeq || this.database()?.id !== dbId) return;
          this.webhooks.update((items) =>
            items.map((item) => (item.id === updated.id ? updated : item)),
          );
        },
        error: () => {},
      });
  }

  public onTestWebhook(wh: DatabaseWebhook): void {
    const db = this.database();
    if (!db || !this.webhooksEnabled() || this.testingId()) return;
    const dbId = db.id;
    const seq = ++this.testSeq;
    this.testingId.set(wh.id);

    this.webhookService
      .testWebhook(dbId, wh.id)
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => {
          if (seq === this.testSeq && this.testingId() === wh.id) {
            this.testingId.set(null);
          }
        }),
      )
      .subscribe({
        next: (res) => {
          if (seq !== this.testSeq || this.database()?.id !== dbId) return;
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
    const db = this.database();
    if (!db || this.mutatingId()) return;
    const dbId = db.id;
    const seq = ++this.mutationSeq;

    const modalData: ConfirmationModalData = {
      title: 'Delete Webhook',
      message: `Delete webhook '${wh.name}'? This removes it immediately and stops future event deliveries.`,
      confirmText: 'Delete Webhook',
    };

    this.modalService
      .confirm(modalData)
      .pipe(
        filter(
          (confirmed) =>
            Boolean(confirmed) && seq === this.mutationSeq && this.database()?.id === dbId,
        ),
        switchMap(() => {
          this.mutatingId.set(wh.id);
          return this.webhookService.deleteWebhook(dbId, wh.id).pipe(
            finalize(() => {
              if (seq === this.mutationSeq && this.mutatingId() === wh.id) {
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
          this.webhooks.update((items) => items.filter((item) => item.id !== wh.id));
        },
        error: () => {},
      });
  }
}
