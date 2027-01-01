import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  OnDestroy,
  OnInit,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute } from '@angular/router';
import { combineLatest } from 'rxjs';
import { distinctUntilChanged, map } from 'rxjs/operators';
import { SHARE_LINK_TOKEN_PATTERN } from '../../../core/models';
import { AuthService } from '../../../core/services/auth.service';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { EntryDetailModalComponent } from '../../entries/entry-detail-modal/entry-detail-modal.component';
import { EntryListComponent } from '../../entries/entry-list/entry-list.component';
import { EntryMapModalComponent } from '../../entries/entry-map-modal/entry-map-modal.component';
import { FullscreenSettingsModalComponent } from '../../entries/fullscreen-settings-modal/fullscreen-settings-modal.component';

const DEFAULT_UNAVAILABLE_REASON = 'This share link is invalid, expired, or has been revoked.';

type ShareViewState =
  | { status: 'loading' }
  | { status: 'ready'; sessionKey: number }
  | { status: 'unavailable'; reason: string };

function extractShareToken(fragment: string | null): string | null {
  if (!fragment) return null;
  const params = new URLSearchParams(fragment);
  const raw = params.get('token')?.trim() ?? '';
  return SHARE_LINK_TOKEN_PATTERN.test(raw) ? raw : null;
}

@Component({
  selector: 'app-share-view',
  standalone: true,
  imports: [
    EntryListComponent,
    EntryDetailModalComponent,
    EntryMapModalComponent,
    FullscreenSettingsModalComponent,
  ],
  templateUrl: './share-view.component.html',
  styleUrls: ['./share-view.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ShareViewComponent implements OnInit, OnDestroy {
  private readonly route = inject(ActivatedRoute);
  private readonly authService = inject(AuthService);
  private readonly modalService = inject(ModalService);
  private readonly notificationService = inject(NotificationService);
  private readonly destroyRef = inject(DestroyRef);

  readonly viewState = signal<ShareViewState>({ status: 'loading' });
  private sessionSeq = 0;

  ngOnInit(): void {
    this.authService.shareAuthError$
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((status) => {
        this.handleUnavailable(
          status === 403
            ? 'This share link does not grant access to this database.'
            : DEFAULT_UNAVAILABLE_REASON,
        );
      });

    combineLatest([this.route.paramMap, this.route.fragment])
      .pipe(
        map(([params, fragment]) => ({
          dbId: params.get('id'),
          token: extractShareToken(fragment),
        })),
        distinctUntilChanged((a, b) => a.dbId === b.dbId && a.token === b.token),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(({ dbId, token }) => {
        if (!dbId || !token) {
          this.handleUnavailable('This share link is missing a valid token.');
          return;
        }
        this.notificationService.clearGlobalError();
        this.closeShareModals();
        this.authService.setShareToken(token);
        this.viewState.set({ status: 'ready', sessionKey: ++this.sessionSeq });
      });
  }

  ngOnDestroy(): void {
    this.closeShareModals();
    this.authService.setShareToken(null);
    this.notificationService.clearGlobalError();
  }

  private handleUnavailable(reason: string): void {
    this.viewState.set({ status: 'unavailable', reason });
    this.authService.setShareToken(null);
    this.closeShareModals();
    this.notificationService.clearGlobalError();
  }

  private closeShareModals(): void {
    this.modalService.close(EntryDetailModalComponent.MODAL_ID);
    this.modalService.close(EntryMapModalComponent.MODAL_ID);
    this.modalService.close(FullscreenSettingsModalComponent.MODAL_ID);
  }
}
