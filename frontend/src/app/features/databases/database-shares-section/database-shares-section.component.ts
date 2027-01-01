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
  take,
  tap,
} from 'rxjs/operators';
import {
  ConfirmationModalData,
  Database,
  DatabaseShareLink,
  ShareLinkModalData,
  ShareLinkStatus,
  getShareLinkStatus,
} from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { ShareLinkService } from '../../../core/services/share-link.service';
import { ShareLinkModalComponent } from '../share-link-modal/share-link-modal.component';

export interface ShareLinksSummary {
  total: number;
  active: number;
  expired: number;
}

export interface ShareLinkRowView {
  link: DatabaseShareLink;
  status: ShareLinkStatus;
  statusLabel: string;
}

@Component({
  selector: 'app-database-shares-section',
  standalone: true,
  imports: [DatePipe],
  templateUrl: './database-shares-section.component.html',
  styleUrls: ['../shared/outbound-section.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DatabaseSharesSectionComponent {
  readonly database = input<Database | null>(null);
  readonly summaryChange = output<ShareLinksSummary>();

  private readonly shareLinkService = inject(ShareLinkService);
  private readonly modalService = inject(ModalService);
  private readonly destroyRef = inject(DestroyRef);

  readonly shareLinks = signal<DatabaseShareLink[]>([]);
  readonly isLoading = signal(false);
  readonly loadError = signal<string | null>(null);
  readonly mutatingId = signal<string | null>(null);

  readonly rows = computed<ShareLinkRowView[]>(() => {
    const now = Date.now();
    return this.shareLinks().map((link) => {
      const { status, label } = getShareLinkStatus(link.expires_at, now);
      return {
        link,
        status,
        statusLabel: label,
      };
    });
  });

  readonly summary = computed<ShareLinksSummary>(() => {
    const items = this.rows();
    const expired = items.filter((r) => r.status === 'expired').length;
    return {
      total: items.length,
      active: items.length - expired,
      expired,
    };
  });

  private readonly refresh$ = new Subject<void>();
  private mutationSeq = 0;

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
          this.loadError.set(null);
          this.mutatingId.set(null);
          this.shareLinks.set([]);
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
              return this.shareLinkService.listShareLinks(dbId).pipe(
                tap((items) => this.shareLinks.set(items || [])),
                catchError(() => {
                  this.loadError.set('Failed to load share links.');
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

  public loadShareLinks(): void {
    if (!this.database()) return;
    this.refresh$.next();
  }

  public openCreateModal(): void {
    const db = this.database();
    if (!db) return;
    this.openFormModal({ database: db, mode: 'create' });
  }

  public openViewModal(link: DatabaseShareLink): void {
    const db = this.database();
    if (!db) return;
    this.modalService.open(ShareLinkModalComponent.MODAL_ID, {
      database: db,
      shareLink: link,
      mode: 'view',
    });
  }

  public openEditModal(link: DatabaseShareLink): void {
    const db = this.database();
    if (!db) return;
    this.openFormModal({ database: db, shareLink: link, mode: 'edit' });
  }

  private openFormModal(data: ShareLinkModalData): void {
    this.modalService
      .open(ShareLinkModalComponent.MODAL_ID, data)
      .pipe(
        filter((result) => Boolean(result) && this.database()?.id === data.database.id),
        take(1),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(() => {
        this.loadShareLinks();
      });
  }

  public onRevokeShareLink(link: DatabaseShareLink): void {
    const db = this.database();
    if (!db || this.mutatingId()) return;
    const dbId = db.id;
    const seq = ++this.mutationSeq;

    const modalData: ConfirmationModalData = {
      title: 'Revoke Share Link',
      message: `Revoke share link '${link.name}'? Anyone using this link will immediately lose access.`,
      confirmText: 'Revoke Link',
    };

    this.modalService
      .confirm(modalData)
      .pipe(
        filter(
          (confirmed) =>
            Boolean(confirmed) && seq === this.mutationSeq && this.database()?.id === dbId,
        ),
        switchMap(() => {
          this.mutatingId.set(link.id);
          return this.shareLinkService.deleteShareLink(dbId, link.id).pipe(
            finalize(() => {
              if (seq === this.mutationSeq && this.mutatingId() === link.id) {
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
          this.shareLinks.update((items) => items.filter((item) => item.id !== link.id));
        },
        error: () => {},
      });
  }
}
