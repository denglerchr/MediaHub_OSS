import { CommonModule } from '@angular/common';
import {
  Component,
  OnDestroy,
  OnInit,
  ViewChildren,
  QueryList,
  ElementRef,
  DestroyRef,
  HostListener,
  ChangeDetectorRef,
  inject,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { of, combineLatest, BehaviorSubject, EMPTY } from 'rxjs';
import {
  switchMap,
  map,
  filter,
  withLatestFrom,
  catchError,
  finalize,
  distinctUntilChanged,
} from 'rxjs/operators';
import { Database, Entry, User } from '../../../core/models';
import { MediaType } from '../../../core/models/enums';
import { EntryService } from '../../../core/services/entry.service';
import { DatabaseService } from '../../../core/services/database.service';
import { ModalService } from '../../../core/services/modal.service';
import { DomSanitizer, SafeUrl } from '@angular/platform-browser';
import { AuthService } from '../../../core/services/auth.service';
import { NotificationService } from '../../../core/services/notification.service';
import { ConfirmationModalData } from '../../../shared/components/confirmation-modal/confirmation-modal.component';
import { EditEntryModalComponent } from '../edit-entry-modal/edit-entry-modal.component';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import { CoordinateLinkComponent } from '../../../shared/components/coordinate-link/coordinate-link.component';
import { SecureImageDirective } from '../../../shared/directives/secure-image.directive';
import { ImageZoomSwipeDirective } from '../../../shared/directives/image-zoom-swipe.directive';
import { FormatBytesPipe } from '../../../shared/pipes/format-bytes.pipe';
import { isMimeTypeStreamable } from '../../../shared/utils/mime-types';
import { downloadBlob } from '../../../shared/utils/download';
import { MediaPlaybackController } from '../../../shared/utils/media-playback.controller';
import { ImageZoomController } from '../../../shared/utils/image-zoom.controller';
import { EntryNavigationController } from '../../../shared/utils/entry-navigation.controller';
import {
  hasEntryPreview,
  isEditableEventTarget,
} from '../../../shared/utils/entry-viewer.utils';
import {
  canDeleteEntry,
  canEditEntry,
  formatEntryMediaType,
  getPositiveMediaField,
  isEntryBusy,
  isEntryError,
  isEntryProcessing,
  isEntryQueued,
  isEntryReady,
  isPlayableMediaType,
  resolveEntryMediaType,
} from '../../../shared/utils/entry-domain';
import { resolveDatabasePermissions } from '../../../shared/utils/permissions';

@Component({
  selector: 'app-entry-detail-modal',
  templateUrl: './entry-detail-modal.component.html',
  styleUrls: ['./entry-detail-modal.component.css'],
  standalone: true,
  imports: [
    CommonModule,
    ModalComponent,
    SecureImageDirective,
    ImageZoomSwipeDirective,
    FormatBytesPipe,
    CoordinateLinkComponent,
  ],
})
export class EntryDetailModalComponent implements OnInit, OnDestroy {
  public static readonly MODAL_ID = 'entryDetailModal';

  public readonly canEditEntry = canEditEntry;
  public readonly canDeleteEntry = canDeleteEntry;
  public readonly isEntryBusy = isEntryBusy;
  public readonly isEntryError = isEntryError;
  public readonly isEntryProcessing = isEntryProcessing;
  public readonly isEntryQueued = isEntryQueued;
  public readonly formatEntryMediaType = formatEntryMediaType;
  public readonly getPositiveMediaField = getPositiveMediaField;

  public entryForMetadata: Entry | null = null;
  public displayedEntry: Entry | null = null;
  public fileUrl: SafeUrl | null = null;
  public isLoadingFile = true;
  public loadError = false;

  public previewUrl: string | null = null;
  public previewFallbackFailed = false;
  public currentDatabase: Database | null = null;
  public canEdit = false;
  public canDelete = false;
  public isDownloading = false;

  public readonly zoom = new ImageZoomController();
  public readonly nav = new EntryNavigationController();

  @ViewChildren('detailMedia') mediaElements?: QueryList<ElementRef<HTMLMediaElement>>;

  private entryLoaded = false;
  private loadedDbId: string | null = null;
  private sessionGeneration = 0;
  private readonly destroyRef = inject(DestroyRef);
  private readonly cdr = inject(ChangeDetectorRef);
  private isOpen$ = new BehaviorSubject<boolean>(false);

  private currentStreamUrl: string | null = null;
  private mediaController: MediaPlaybackController;

  constructor(
    private modalService: ModalService,
    private entryService: EntryService,
    private databaseService: DatabaseService,
    private sanitizer: DomSanitizer,
    private authService: AuthService,
    private notificationService: NotificationService,
  ) {
    this.mediaController = new MediaPlaybackController(
      this.entryService,
      this.authService,
      this.notificationService,
    );
  }

  public get navEntries(): Entry[] {
    return this.nav.entries;
  }

  public get navPage(): number {
    return this.nav.page;
  }

  public get hasNavigation(): boolean {
    return this.nav.hasNavigation(this.entryForMetadata?.id);
  }

  public get positionLabel(): string {
    return this.nav.positionLabel(this.entryForMetadata?.id);
  }

  public get canStepPrev(): boolean {
    return this.nav.canStepPrev(this.entryForMetadata?.id);
  }

  public get canStepNext(): boolean {
    return this.nav.canStepNext(this.entryForMetadata?.id);
  }

  public get canLaunchFullscreen(): boolean {
    if (!this.entryForMetadata || !this.nav.context?.onLaunchFullscreen) {
      return false;
    }
    return (
      isEntryReady(this.entryForMetadata) &&
      isPlayableMediaType(resolveEntryMediaType(this.entryForMetadata))
    );
  }

  public get modalTitle(): string {
    const pos = this.positionLabel;
    return pos ? `Entry Details (${pos})` : 'Entry Details';
  }

  public get hasStoredPreview(): boolean {
    return hasEntryPreview(this.displayedEntry, this.previewUrl, this.previewFallbackFailed);
  }

  public get mediaKind(): 'image' | 'video' | 'audio' | 'preview' | 'fallback' {
    if (!this.displayedEntry) {
      return 'fallback';
    }
    if (this.fileUrl) {
      switch (resolveEntryMediaType(this.displayedEntry)) {
        case MediaType.Image:
          return 'image';
        case MediaType.Video:
          return 'video';
        case MediaType.Audio:
          return 'audio';
      }
    }
    return this.hasStoredPreview ? 'preview' : 'fallback';
  }

  ngOnInit(): void {
    combineLatest([this.databaseService.selectedDatabase$, this.authService.currentUser$])
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe(([db, user]) => {
        this.currentDatabase = db;
        this.updatePermissions(user, db);
        this.cdr.markForCheck();
      });

    this.entryService.entryUpdated$
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((updated) => {
        this.nav.patchEntry(updated, this.loadedDbId);
        this.cdr.markForCheck();
      });

    this.isOpen$
      .pipe(
        distinctUntilChanged(),
        switchMap((isOpen) =>
          isOpen
            ? this.entryService.selectedEntry$.pipe(
                withLatestFrom(this.databaseService.selectedDatabase$),
                switchMap(([entry, currentDb]) => this.loadSelectedEntry(entry, currentDb)),
              )
            : EMPTY,
        ),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: () => {
          this.cdr.markForCheck();
        },
        error: () => {
          this.displayedEntry = null;
          this.fileUrl = null;
          this.loadError = true;
          this.isLoadingFile = false;
          this.cdr.markForCheck();
        },
      });

    this.modalService
      .getModalEvents(EntryDetailModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open') {
          this.sessionGeneration++;
          this.nav.attach(event.data?.navigation ?? null);
          this.isOpen$.next(true);
        } else if (event.action === 'close') {
          this.isOpen$.next(false);
          this.teardown();
        }
        this.cdr.markForCheck();
      });
  }

  private loadSelectedEntry(entry: Entry | null, currentDb: Database | null) {
    if (
      entry &&
      currentDb &&
      this.entryForMetadata &&
      this.entryLoaded &&
      !this.loadError &&
      entry.id === this.entryForMetadata.id &&
      (entry.database_id ?? currentDb.id) === this.loadedDbId &&
      (isEntryReady(this.entryForMetadata) || !isEntryReady(entry))
    ) {
      this.entryForMetadata = { ...this.entryForMetadata, ...entry };
      if (this.displayedEntry?.id === entry.id) {
        this.displayedEntry = { ...this.displayedEntry, ...entry };
      }
      return of(null);
    }

    const hasPreviousMedia =
      !!this.displayedEntry && !this.loadError && (!!this.fileUrl || this.hasStoredPreview);
    const mediaEls = this.mediaElements?.map((ref) => ref.nativeElement);

    if (hasPreviousMedia && entry) {
      this.mediaController.beginTransition(mediaEls);
      this.isLoadingFile = true;
      this.loadError = false;
      this.entryLoaded = false;
      this.isDownloading = false;
    } else {
      this.mediaController.detachMediaElements(mediaEls);
      this.mediaController.resetForNewEntry();
      this.resetViewState();
    }

    this.entryForMetadata = entry;

    if (!entry || !currentDb) {
      this.isLoadingFile = false;
      return of(null);
    }
    if (entry.database_id && entry.database_id !== currentDb.id) {
      this.isLoadingFile = false;
      return of(null);
    }

    return this.entryService.getEntryMeta(currentDb.id, entry.id).pipe(
      switchMap((metaEntry) => {
        this.entryForMetadata = metaEntry;
        this.loadedDbId = metaEntry.database_id ?? currentDb.id;
        const nextPreviewUrl = this.entryService.getEntryPreviewUrl(currentDb.id, metaEntry.id);

        if (!isEntryReady(metaEntry)) {
          this.swapDisplayedMedia(metaEntry, null, null, nextPreviewUrl);
          this.isLoadingFile = false;
          this.entryLoaded = true;
          return of('not_ready');
        }

        const mime = metaEntry.mime_type || 'file';
        if (isMimeTypeStreamable(mime)) {
          const streamUrl = this.mediaController.createStreamUrl(currentDb.id, metaEntry.id);
          this.swapDisplayedMedia(
            metaEntry,
            this.sanitizer.bypassSecurityTrustUrl(streamUrl),
            streamUrl,
            nextPreviewUrl,
          );
          this.isLoadingFile = false;
          this.entryLoaded = true;
          return of('streaming_ready');
        }
        if (resolveEntryMediaType(metaEntry) === MediaType.Image) {
          return this.mediaController.loadImageBlob(currentDb.id, metaEntry.id).pipe(
            map((objectUrl) => {
              this.swapDisplayedMedia(
                metaEntry,
                this.sanitizer.bypassSecurityTrustUrl(objectUrl),
                null,
                nextPreviewUrl,
              );
              this.isLoadingFile = false;
              this.entryLoaded = true;
              return 'loaded';
            }),
          );
        }
        this.swapDisplayedMedia(metaEntry, null, null, nextPreviewUrl);
        this.isLoadingFile = false;
        this.entryLoaded = true;
        return of('unsupported_file');
      }),
      catchError(() => {
        this.mediaController.detachMediaElements(
          this.mediaElements?.map((ref) => ref.nativeElement),
        );
        this.mediaController.resetForNewEntry();
        this.displayedEntry = null;
        this.fileUrl = null;
        this.currentStreamUrl = null;
        this.previewUrl = null;
        this.zoom.reset();
        this.loadError = true;
        this.isLoadingFile = false;
        this.entryLoaded = false;
        return of(null);
      }),
    );
  }

  private swapDisplayedMedia(
    metaEntry: Entry,
    nextFileUrl: SafeUrl | null,
    nextStreamUrl: string | null,
    nextPreviewUrl: string | null,
  ): void {
    const outgoingType = this.displayedEntry ? resolveEntryMediaType(this.displayedEntry) : null;
    const shouldDetach =
      outgoingType === MediaType.Video ||
      outgoingType === MediaType.Audio ||
      (!!this.displayedEntry && this.displayedEntry.id !== metaEntry.id && !nextStreamUrl);

    this.zoom.reset();
    this.displayedEntry = metaEntry;
    this.fileUrl = nextFileUrl;
    this.currentStreamUrl = nextStreamUrl;
    this.previewUrl = nextPreviewUrl;
    this.previewFallbackFailed = false;
    this.mediaController.commitMediaSwap(
      shouldDetach,
      !nextFileUrl || !!nextStreamUrl,
      this.mediaElements?.map((ref) => ref.nativeElement),
    );
  }

  public stepPrev(): void {
    this.step(-1);
  }

  public stepNext(): void {
    this.step(1);
  }

  private step(dir: -1 | 1): void {
    this.nav.step(dir, this.entryForMetadata?.id, this.destroyRef, {
      onPageFetchStart: () => {
        this.isLoadingFile = true;
        this.cdr.markForCheck();
      },
      onSelectEntry: (target) => {
        this.entryService.selectEntry(target);
        this.cdr.markForCheck();
      },
      onPageFetchEmpty: () => {
        this.isLoadingFile = false;
        this.notificationService.showInfo('No more entries in that direction.');
        this.cdr.markForCheck();
      },
      onPageNoReadyEntries: (targetPage) => {
        this.isLoadingFile = false;
        this.notificationService.showInfo(`Page ${targetPage} has no ready entries to view yet.`);
        this.cdr.markForCheck();
      },
      onPageFetchError: () => {
        this.isLoadingFile = false;
        this.cdr.markForCheck();
      },
    });
  }

  public onLaunchFullscreen(): void {
    if (!this.canLaunchFullscreen || !this.entryForMetadata || !this.nav.context?.onLaunchFullscreen) {
      return;
    }
    const entry = this.entryForMetadata;
    const callback = this.nav.context.onLaunchFullscreen;
    this.closeModal();
    callback(entry);
  }

  @HostListener('document:keydown', ['$event'])
  onKeydown(event: KeyboardEvent): void {
    if (
      !this.modalService.isTopmostOpen(EntryDetailModalComponent.MODAL_ID) ||
      event.ctrlKey ||
      event.metaKey ||
      event.altKey ||
      isEditableEventTarget(event.target)
    ) {
      return;
    }

    switch (event.key) {
      case 'ArrowLeft':
        if (event.target instanceof HTMLElement && event.target.closest('video, audio')) return;
        event.preventDefault();
        this.stepPrev();
        break;
      case 'ArrowRight':
        if (event.target instanceof HTMLElement && event.target.closest('video, audio')) return;
        event.preventDefault();
        this.stepNext();
        break;
      case ' ': {
        if (
          event.target instanceof HTMLElement &&
          event.target.closest('button, a[href], video, audio, [role="button"]')
        ) {
          return;
        }
        const el = this.mediaElements?.first?.nativeElement;
        if (el) {
          event.preventDefault();
          this.mediaController.togglePlayPause(el);
        }
        break;
      }
      case 'f':
      case 'F':
        if (this.canLaunchFullscreen) {
          event.preventDefault();
          this.onLaunchFullscreen();
        }
        break;
      case 'e':
      case 'E':
        if (this.canEdit && this.entryForMetadata && canEditEntry(this.entryForMetadata)) {
          event.preventDefault();
          this.onEdit();
        }
        break;
      case 'Delete':
        if (
          this.canDelete &&
          this.entryForMetadata &&
          !this.isLoadingFile &&
          canDeleteEntry(this.entryForMetadata)
        ) {
          event.preventDefault();
          this.onDelete();
        }
        break;
      case '0':
        if (this.zoom.isZoomed) {
          event.preventDefault();
          this.zoom.reset();
        }
        break;
    }
  }

  public readonly onSelectEntryFromMap = (entry: Entry): void => {
    this.entryService.selectEntry(entry);
    this.nav.context?.onEntryChanged?.(entry, this.nav.page);
  };

  public retryLoad(): void {
    if (this.entryForMetadata) {
      this.loadError = false;
      this.entryLoaded = false;
      this.entryService.selectEntry(this.entryForMetadata);
    }
  }

  private teardown(): void {
    this.sessionGeneration++;
    this.nav.reset();
    this.mediaController.teardown(this.mediaElements?.map((ref) => ref.nativeElement));
    this.resetViewState();
    this.entryForMetadata = null;
    this.entryService.clearSelectedEntry();
  }

  private resetViewState(): void {
    this.currentStreamUrl = null;
    this.fileUrl = null;
    this.displayedEntry = null;
    this.previewUrl = null;
    this.previewFallbackFailed = false;
    this.isLoadingFile = true;
    this.loadError = false;
    this.entryLoaded = false;
    this.loadedDbId = null;
    this.isDownloading = false;
    this.zoom.reset();
  }

  private updatePermissions(user: User | null, db: Database | null): void {
    if (this.authService.isShareMode()) {
      this.canEdit = false;
      this.canDelete = false;
      return;
    }
    const perms = resolveDatabasePermissions(user, db?.id);
    this.canEdit = perms.canEdit;
    this.canDelete = perms.canDelete;
  }

  onEdit(): void {
    if (!this.entryForMetadata) return;
    if (!canEditEntry(this.entryForMetadata)) {
      this.notificationService.showError(
        isEntryProcessing(this.entryForMetadata)
          ? 'Cannot edit an entry that is still processing.'
          : `Cannot edit an entry that is ${this.entryForMetadata.status}.`,
      );
      return;
    }
    this.modalService.open(EditEntryModalComponent.MODAL_ID);
  }

  onDelete(): void {
    if (!this.currentDatabase || !this.entryForMetadata) return;
    if (!canDeleteEntry(this.entryForMetadata)) {
      this.notificationService.showError(
        `Cannot delete an entry that is still ${this.entryForMetadata.status}.`,
      );
      return;
    }
    const dbId = this.currentDatabase.id;
    const entryId = this.entryForMetadata.id;
    const gen = this.sessionGeneration;

    const modalData: ConfirmationModalData = {
      title: 'Delete Entry',
      message: `Are you sure you want to delete entry ${entryId}? This action cannot be undone.`,
    };

    this.modalService
      .confirm(modalData)
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: () => {
          if (gen !== this.sessionGeneration) return;
          this.isLoadingFile = true;
          this.entryService
            .deleteEntry(dbId, entryId)
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
              next: () => {
                if (gen === this.sessionGeneration) this.closeModal();
              },
              error: () => {
                if (gen === this.sessionGeneration) this.isLoadingFile = false;
              },
            });
        },
        error: () => {},
      });
  }

  public onMediaError(event: Event): void {
    if (!this.currentDatabase || !this.displayedEntry || !this.currentStreamUrl) return;
    const el = event.target as HTMLMediaElement | null;
    const dbId = this.currentDatabase.id;
    const entryId = this.displayedEntry.id;
    const failedUrl = this.currentStreamUrl;

    this.mediaController.handleMediaError({
      dbId,
      entryId,
      currentUrl: failedUrl,
      mediaElement: el,
      isStillActive: () =>
        !!this.currentDatabase &&
        this.currentDatabase.id === dbId &&
        !!this.displayedEntry &&
        this.displayedEntry.id === entryId &&
        this.currentStreamUrl === failedUrl,
      onRetryUrl: (freshUrl) => {
        this.currentStreamUrl = freshUrl;
        this.fileUrl = this.sanitizer.bypassSecurityTrustUrl(freshUrl);
      },
    });
  }

  public onMediaLoadedMetadata(event: Event): void {
    this.mediaController.restorePlaybackPosition(event.target as HTMLMediaElement | null);
  }

  public onPreviewFallbackError(): void {
    this.previewFallbackFailed = true;
  }

  public onDownload(): void {
    if (!this.currentDatabase || !this.entryForMetadata || this.isDownloading) return;
    const gen = this.sessionGeneration;
    this.isDownloading = true;
    const filename = this.entryForMetadata.filename || 'download';
    this.entryService
      .getEntryFileBlob(this.currentDatabase.id, this.entryForMetadata.id)
      .pipe(
        finalize(() => {
          if (gen === this.sessionGeneration) this.isDownloading = false;
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: (blob) => downloadBlob(blob, filename),
        error: () => {},
      });
  }

  closeModal(): void {
    this.modalService.close(EntryDetailModalComponent.MODAL_ID);
  }

  ngOnDestroy(): void {
    this.isOpen$.complete();
    this.nav.destroy();
    this.teardown();
    this.mediaController.destroy(this.mediaElements?.map((ref) => ref.nativeElement));
  }
}
