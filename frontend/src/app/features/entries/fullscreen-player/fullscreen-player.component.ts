import { CommonModule } from '@angular/common';
import {
  Component,
  OnInit,
  OnDestroy,
  Input,
  Output,
  EventEmitter,
  ElementRef,
  ViewChild,
  HostListener,
  ChangeDetectorRef,
  DestroyRef,
  inject,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { Subscription, of, timer } from 'rxjs';
import { switchMap, catchError, filter } from 'rxjs/operators';
import { CustomField, Entry, FullscreenOverlayVisibility } from '../../../core/models';
import { MediaType } from '../../../core/models/enums';
import { EntryService } from '../../../core/services/entry.service';
import { AuthService } from '../../../core/services/auth.service';
import { NotificationService } from '../../../core/services/notification.service';
import { FullscreenSettings } from '../fullscreen-settings-modal/fullscreen-settings-modal.component';
import { SecureImageDirective } from '../../../shared/directives/secure-image.directive';
import { ImageZoomSwipeDirective } from '../../../shared/directives/image-zoom-swipe.directive';
import { isMimeTypeStreamable } from '../../../shared/utils/mime-types';
import { resolveEntryMediaType } from '../../../shared/utils/entry-domain';
import { MediaPlaybackController } from '../../../shared/utils/media-playback.controller';
import { ImageZoomController } from '../../../shared/utils/image-zoom.controller';
import { HudAutoHideController } from '../../../shared/utils/hud-auto-hide.controller';
import {
  OverlayFieldEntry,
  buildOverlayEntries,
  hasEntryPreview,
  isEditableEventTarget,
} from '../../../shared/utils/entry-viewer.utils';
import {
  buildFullscreenSearchRequest,
  isPlayableReadyEntry,
  mergeFetchedPlaylistEntries,
  pruneFullscreenPlaylist,
  shuffleInPlace,
} from './fullscreen-playlist.utils';

@Component({
  selector: 'app-fullscreen-player',
  templateUrl: './fullscreen-player.component.html',
  styleUrls: ['./fullscreen-player.component.css'],
  standalone: true,
  imports: [CommonModule, SecureImageDirective, ImageZoomSwipeDirective],
})
export class FullscreenPlayerComponent implements OnInit, OnDestroy {
  private static readonly HUD_IDLE_TIMEOUT_MS = 2500;

  @Input() settings!: FullscreenSettings;
  @Input() dbId!: string;
  @Input() customFields: readonly CustomField[] = [];

  @Output() exit = new EventEmitter<void>();

  @ViewChild('playerContainer', { static: true }) playerContainer!: ElementRef<HTMLDivElement>;
  @ViewChild('mediaContainer') mediaContainer?: ElementRef<HTMLDivElement>;
  @ViewChild('mediaElement') mediaElement?: ElementRef<HTMLMediaElement>;

  public currentEntry: Entry | null = null;
  public displayedEntry: Entry | null = null;
  public mediaUrl: string | null = null;
  public displayedPreviewUrl: string | null = null;
  public audioPreviewFailed = false;
  public isLoading = true;
  public isTransitioning = false;
  public mediaError = false;

  public isPaused = false;
  public overlayVisibility: FullscreenOverlayVisibility = 'always';
  public overlayRows: OverlayFieldEntry[] = [];
  private lastVisibleOverlayMode: 'always' | 'hud' = 'always';

  public readonly zoom = new ImageZoomController();
  public readonly hud: HudAutoHideController;

  // Kept on the component so existing spec casts continue to inspect/drive playback cleanly.
  private playlist: Entry[] = [];
  private currentIndex = -1;
  private knownEntryIds = new Set<number>();

  private delayTimerSub?: Subscription;
  private isClosing = false;
  private readonly destroyRef = inject(DestroyRef);
  private mediaController: MediaPlaybackController;

  constructor(
    private entryService: EntryService,
    private authService: AuthService,
    private notificationService: NotificationService,
    private cdr: ChangeDetectorRef,
  ) {
    this.mediaController = new MediaPlaybackController(
      this.entryService,
      this.authService,
      this.notificationService,
    );
    this.hud = new HudAutoHideController(FullscreenPlayerComponent.HUD_IDLE_TIMEOUT_MS, () =>
      this.cdr.markForCheck(),
    );
  }

  public get isHudVisible(): boolean {
    return this.hud.isVisible;
  }

  public set isHudVisible(val: boolean) {
    this.hud.isVisible = val;
  }

  public get isManualMode(): boolean {
    return this.settings.mode === 'manual';
  }

  public get currentMediaType(): MediaType | null {
    return this.displayedEntry ? resolveEntryMediaType(this.displayedEntry) : null;
  }

  public get showOverlay(): boolean {
    if (this.overlayRows.length === 0) return false;
    if (this.overlayVisibility === 'always') return true;
    return this.overlayVisibility === 'hud' && this.hud.isVisible;
  }

  public get hasAudioPreview(): boolean {
    return hasEntryPreview(this.displayedEntry, this.displayedPreviewUrl, this.audioPreviewFailed);
  }

  public get positionLabel(): string {
    return this.playlist.length === 0 || this.currentIndex < 0
      ? ''
      : `${this.currentIndex + 1} / ${this.playlist.length}`;
  }

  public get canNavigate(): boolean {
    return this.playlist.length > 1;
  }

  ngOnInit(): void {
    this.overlayVisibility = this.settings.overlayVisibility ?? 'always';
    if (this.overlayVisibility !== 'off') {
      this.lastVisibleOverlayMode = this.overlayVisibility;
    }
    this.requestNativeFullscreen();
    this.hud.resetIdleTimer();

    if (this.settings.source === 'filtered') {
      this.initFilteredSource();
    } else {
      this.startPolling();
    }
  }

  @HostListener('document:fullscreenchange')
  onFullscreenChange(): void {
    if (!document.fullscreenElement) {
      this.closePlayer();
    }
  }

  @HostListener('document:keydown', ['$event'])
  onKeydown(event: KeyboardEvent): void {
    if (event.ctrlKey || event.metaKey || event.altKey || isEditableEventTarget(event.target)) {
      return;
    }

    switch (event.key) {
      case 'Escape':
      case 'f':
      case 'F':
        event.preventDefault();
        this.closePlayer();
        break;
      case 'ArrowLeft':
        if (event.target instanceof HTMLElement && event.target.closest('video, audio')) return;
        event.preventDefault();
        this.hud.revealTemporarily();
        this.stepPrev();
        break;
      case 'ArrowRight':
        if (event.target instanceof HTMLElement && event.target.closest('video, audio')) return;
        event.preventDefault();
        this.hud.revealTemporarily();
        this.stepNext();
        break;
      case ' ':
        if (
          event.target instanceof HTMLElement &&
          event.target.closest('button, a[href], video, audio, [role="button"]')
        ) {
          return;
        }
        event.preventDefault();
        this.hud.revealTemporarily();
        this.togglePause();
        break;
      case 'i':
      case 'I':
        event.preventDefault();
        this.toggleOverlayVisibility();
        break;
      case '0':
        if (this.zoom.isZoomed) {
          event.preventDefault();
          this.zoom.reset();
          this.cdr.markForCheck();
        }
        break;
    }
  }

  public onPointerMove(event: PointerEvent): void {
    if (event.pointerType === 'mouse') {
      this.hud.revealTemporarily();
    }
  }

  public onHudPointerEnter(event: PointerEvent): void {
    if (event.pointerType === 'mouse') {
      this.hud.onHudMouseEnter();
    }
  }

  public onHudPointerLeave(event: PointerEvent): void {
    if (event.pointerType === 'mouse') {
      this.hud.onHudMouseLeave();
    }
  }

  private pointerDownPos: { x: number; y: number } | null = null;

  public onBackgroundPointerDown(event: PointerEvent): void {
    if (event.isPrimary === false) {
      return;
    }
    this.pointerDownPos = { x: event.clientX, y: event.clientY };
  }

  public onBackgroundTap(event: MouseEvent): void {
    if (this.pointerDownPos) {
      const moved = Math.hypot(
        event.clientX - this.pointerDownPos.x,
        event.clientY - this.pointerDownPos.y,
      );
      this.pointerDownPos = null;
      if (moved > 12) {
        return;
      }
    }
    if (event.target instanceof Element) {
      if (
        event.target.closest(
          '.hud-top-right, .hud-bottom-bar, .hud-nav-btn, .metadata-overlay, button, input, select, a',
        )
      ) {
        return;
      }
      if (event.target.closest('video, audio')) {
        this.hud.revealTemporarily();
        return;
      }
    }
    this.hud.toggle();
  }

  public togglePause(): void {
    this.hud.revealTemporarily();
    if (this.isManualMode) {
      this.mediaController.togglePlayPause(this.mediaElement?.nativeElement);
      return;
    }

    this.isPaused = !this.isPaused;
    if (this.isPaused) {
      this.clearDelayTimer();
      this.mediaElement?.nativeElement?.pause();
    } else {
      const el = this.mediaElement?.nativeElement;
      if (el && el.paused && !el.ended) {
        el.play()?.catch(() => {});
      } else {
        this.startDelayTimer();
      }
    }
    this.cdr.markForCheck();
  }

  public toggleOverlayVisibility(): void {
    if (this.showOverlay) {
      if (this.overlayVisibility !== 'off') {
        this.lastVisibleOverlayMode = this.overlayVisibility;
      }
      this.overlayVisibility = 'off';
    } else {
      this.overlayVisibility = this.lastVisibleOverlayMode;
    }
    this.hud.revealTemporarily();
    this.cdr.markForCheck();
  }

  public stepPrev(): void {
    this.hud.revealTemporarily();
    if (this.isClosing || this.playlist.length === 0) return;
    if (this.currentIndex <= 0 && !this.settings.repeat) return;
    this.clearDelayTimer();
    this.currentIndex--;
    if (this.currentIndex < 0) {
      this.currentIndex = this.settings.repeat ? this.playlist.length - 1 : 0;
    }
    this.showCurrentIndex();
  }

  public stepNext(): void {
    this.hud.revealTemporarily();
    this.playNext(true);
  }

  public onAudioPreviewError(): void {
    this.audioPreviewFailed = true;
    this.cdr.markForCheck();
  }

  public onZoomChange(): void {
    this.cdr.markForCheck();
  }

  private requestNativeFullscreen(): void {
    const el = this.playerContainer.nativeElement;
    if (el.requestFullscreen) {
      el.requestFullscreen().catch((err: unknown) => {
        if (this.isClosing) return;
        console.error('Error attempting to enable fullscreen:', err);
        this.notificationService.showError(
          'Fullscreen API is blocked or not supported by your browser.',
        );
      });
    }
  }

  private initFilteredSource(): void {
    if (this.settings.initialEntries && this.settings.initialEntries.length > 0) {
      this.applyInitialPlaylist(this.settings.initialEntries.filter(isPlayableReadyEntry));
      return;
    }

    this.entryService
      .searchEntries(
        this.dbId,
        buildFullscreenSearchRequest(this.settings, this.settings.activeFilter),
        { silent: true },
      )
      .pipe(
        catchError(() => of([] as Entry[])),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe((entries) => {
        if (this.isClosing) return;
        this.applyInitialPlaylist(entries.filter(isPlayableReadyEntry));
      });
  }

  private applyInitialPlaylist(readyEntries: Entry[]): void {
    if (readyEntries.length === 0) {
      this.isLoading = false;
      this.cdr.markForCheck();
      return;
    }
    this.playlist = [...readyEntries];
    if (this.settings.shuffle && !this.settings.startEntryId) {
      shuffleInPlace(this.playlist);
    }
    this.knownEntryIds = new Set(this.playlist.map((e) => e.id));
    this.isLoading = false;

    const startIdx = this.settings.startEntryId
      ? this.playlist.findIndex((e) => e.id === this.settings.startEntryId)
      : -1;
    this.currentIndex = startIdx !== -1 ? startIdx : 0;
    this.showCurrentIndex();
  }

  private startPolling(): void {
    timer(0, 5000)
      .pipe(
        switchMap(() =>
          this.entryService
            .searchEntries(this.dbId, buildFullscreenSearchRequest(this.settings), { silent: true })
            .pipe(catchError(() => of(null))),
        ),
        filter((entries): entries is Entry[] => entries !== null),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: (entries) => this.handleFetchedEntries(entries),
      });
  }

  private handleFetchedEntries(entries: Entry[]): void {
    if (this.isClosing) return;
    this.prunePlaylist(entries);
    const readyEntries = entries.filter(isPlayableReadyEntry);

    if (readyEntries.length === 0) {
      this.isLoading = false;
      this.cdr.markForCheck();
      return;
    }

    if (this.playlist.length === 0) {
      this.applyInitialPlaylist(readyEntries);
      return;
    }

    const merged = mergeFetchedPlaylistEntries(
      this.playlist,
      readyEntries,
      this.knownEntryIds,
      this.currentEntry?.id ?? null,
      this.currentIndex,
      this.settings,
    );
    if (!merged.addedAny) {
      this.isLoading = false;
      return;
    }

    this.playlist = merged.playlist;
    this.knownEntryIds = merged.knownEntryIds;
    this.currentIndex = merged.currentIndex;
    this.isLoading = false;

    if (merged.replacedForLimitOne || this.currentEntry === null) {
      this.showCurrentIndex();
    }
  }

  private prunePlaylist(entries: Entry[]): void {
    const res = pruneFullscreenPlaylist(
      this.playlist,
      entries,
      this.currentEntry?.id ?? null,
      this.currentIndex,
      this.settings.activeSort,
    );
    if (!res.changed) return;

    this.playlist = res.playlist;
    this.knownEntryIds = res.knownEntryIds;
    this.currentIndex = res.currentIndex;

    if (this.playlist.length === 0) {
      this.releaseMedia();
      this.currentEntry = null;
      this.isLoading = false;
      this.cdr.markForCheck();
      return;
    }

    if (res.currentRemoved) {
      if (!this.settings.repeat && this.currentIndex >= this.playlist.length) {
        this.currentIndex = this.playlist.length - 1;
        this.showCurrentIndex();
      } else {
        this.currentIndex = Math.min(this.currentIndex, this.playlist.length) - 1;
        this.playNext(false);
      }
    }
  }

  private playNext(isManualStep = false): void {
    this.clearDelayTimer();
    if (this.isClosing || this.playlist.length === 0) return;

    this.currentIndex++;
    if (this.currentIndex >= this.playlist.length) {
      if (this.settings.repeat) {
        this.currentIndex = 0;
        if (this.settings.shuffle && !isManualStep) {
          shuffleInPlace(this.playlist);
        }
      } else if (this.settings.entryLimit === 1 && !isManualStep) {
        this.currentIndex = 0;
        return;
      } else if (!isManualStep && !this.isManualMode) {
        this.notificationService.showInfo('Presentation finished.');
        this.closePlayer();
        return;
      } else {
        this.currentIndex = this.playlist.length - 1;
        return;
      }
    }

    this.showCurrentIndex();
  }

  private showCurrentIndex(): void {
    const entry = this.playlist[this.currentIndex];
    if (!entry) return;
    this.currentEntry = entry;
    this.loadMedia(entry);
  }

  private loadMedia(entry: Entry): void {
    const entryMediaType = resolveEntryMediaType(entry);

    if (
      this.playlist.length === 1 &&
      this.settings.repeat &&
      entryMediaType === MediaType.Image &&
      this.mediaUrl &&
      !this.mediaError &&
      this.displayedEntry?.id === entry.id
    ) {
      this.startDelayTimer();
      return;
    }

    const hasPrevious = !!this.displayedEntry && !!this.mediaUrl && !this.mediaError;
    if (hasPrevious) {
      this.mediaController.beginTransition(this.mediaElement?.nativeElement);
    } else {
      this.mediaController.resetForNewEntry();
    }
    this.isTransitioning = true;
    this.mediaError = false;
    this.cdr.markForCheck();

    if (entryMediaType === MediaType.Image) {
      const entryId = entry.id;
      const sub = this.mediaController
        .loadImageBlob(this.dbId, entryId)
        .pipe(takeUntilDestroyed(this.destroyRef))
        .subscribe({
          next: (objectUrl) => {
            if (!this.currentEntry || this.currentEntry.id !== entryId || this.isClosing) return;
            this.swapDisplayedEntry(entry, objectUrl, false);
            this.isTransitioning = false;
            this.mediaError = false;
            this.cdr.detectChanges();
            this.startDelayTimer();
          },
          error: () => {
            if (!this.currentEntry || this.currentEntry.id !== entryId || this.isClosing) return;
            this.clearDisplayedForError(entry);
            this.startDelayTimer();
          },
        });
      this.mediaController.trackBlobSubscription(sub);
      return;
    }

    if (isMimeTypeStreamable(entry.mime_type || 'file')) {
      const nextUrl = this.mediaController.createStreamUrl(this.dbId, entry.id);
      const el = this.mediaElement?.nativeElement;
      if (
        this.settings.repeat &&
        this.playlist.length === 1 &&
        el &&
        !el.error &&
        this.mediaUrl === nextUrl
      ) {
        this.isTransitioning = false;
        el.currentTime = 0;
        el.play()?.catch(() => this.startDelayTimer());
        return;
      }
      this.swapDisplayedEntry(entry, nextUrl, true);
      this.isTransitioning = false;
      this.mediaError = false;
      this.cdr.detectChanges();
      return;
    }

    this.clearDisplayedForError(entry);
    this.startDelayTimer();
  }

  private swapDisplayedEntry(entry: Entry, url: string, isNonBlobIncoming: boolean): void {
    const outgoingType = this.displayedEntry ? resolveEntryMediaType(this.displayedEntry) : null;
    const incomingType = resolveEntryMediaType(entry);
    const shouldDetach =
      (outgoingType === MediaType.Video || outgoingType === MediaType.Audio) &&
      (incomingType === MediaType.Image || this.displayedEntry?.id !== entry.id);

    this.zoom.reset();
    this.displayedEntry = entry;
    this.mediaUrl = url;
    this.audioPreviewFailed = false;
    this.displayedPreviewUrl =
      incomingType === MediaType.Audio && (entry.preview_filesize ?? 0) > 0
        ? this.entryService.getEntryPreviewUrl(this.dbId, entry.id)
        : null;
    this.overlayRows = buildOverlayEntries(entry, this.settings.overlayFields, this.customFields);
    this.mediaController.commitMediaSwap(shouldDetach, isNonBlobIncoming, this.mediaElement?.nativeElement);
  }

  private clearDisplayedForError(entry: Entry): void {
    this.mediaController.detachMediaElements(this.mediaElement?.nativeElement);
    this.mediaController.resetForNewEntry();
    this.zoom.reset();
    this.displayedEntry = entry;
    this.mediaUrl = null;
    this.displayedPreviewUrl = null;
    this.isTransitioning = false;
    this.mediaError = true;
    this.overlayRows = buildOverlayEntries(entry, this.settings.overlayFields, this.customFields);
    this.cdr.detectChanges();
  }

  public onMediaEnded(): void {
    this.startDelayTimer();
  }

  public onMediaLoadedMetadata(): void {
    this.mediaController.restorePlaybackPosition(this.mediaElement?.nativeElement);
  }

  public onMediaError(): void {
    if (!this.displayedEntry || !this.mediaUrl) return;
    const entryId = this.displayedEntry.id;

    this.mediaController.handleMediaError({
      dbId: this.dbId,
      entryId,
      currentUrl: this.mediaUrl,
      mediaElement: this.mediaElement?.nativeElement,
      isStillActive: () =>
        !!this.displayedEntry && this.displayedEntry.id === entryId && !!this.mediaUrl,
      onRetryUrl: (freshUrl) => {
        this.mediaUrl = freshUrl;
        this.cdr.detectChanges();
      },
      onFatalError: () => {
        this.mediaError = true;
        this.startDelayTimer();
      },
    });
  }

  private startDelayTimer(): void {
    this.clearDelayTimer();
    if (this.isManualMode || this.isPaused) return;
    const delayMs = Math.min(Math.max(1000, this.settings.delaySeconds * 1000), 2_147_483_647);
    this.delayTimerSub = timer(delayMs).subscribe(() => this.playNext(false));
  }

  private clearDelayTimer(): void {
    if (this.delayTimerSub) {
      this.delayTimerSub.unsubscribe();
      this.delayTimerSub = undefined;
    }
  }

  private releaseMedia(): void {
    this.clearDelayTimer();
    this.hud.clearTimer();
    this.mediaController.teardown(this.mediaElement?.nativeElement);
    this.mediaUrl = null;
    this.displayedEntry = null;
    this.displayedPreviewUrl = null;
    this.overlayRows = [];
    this.zoom.reset();
  }

  private exitNativeFullscreenIfOwned(): void {
    if (
      document.fullscreenElement &&
      (!this.playerContainer || document.fullscreenElement === this.playerContainer.nativeElement)
    ) {
      document.exitFullscreen().catch(() => {});
    }
  }

  public closePlayer(): void {
    if (this.isClosing) return;
    this.isClosing = true;
    this.releaseMedia();
    this.exitNativeFullscreenIfOwned();
    this.exit.emit();
  }

  ngOnDestroy(): void {
    this.hud.destroy();
    this.releaseMedia();
    this.mediaController.destroy();
    this.exitNativeFullscreenIfOwned();
  }
}
