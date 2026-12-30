import { Observable, Subject, Subscription } from 'rxjs';
import { finalize, map, take, takeUntil } from 'rxjs/operators';
import { EntryService } from '../../core/services/entry.service';
import { AuthService } from '../../core/services/auth.service';
import { NotificationService } from '../../core/services/notification.service';

export interface MediaErrorOptions {
  dbId: string;
  entryId: number;
  currentUrl: string | null;
  mediaElement?: HTMLMediaElement | null;
  isStillActive: () => boolean;
  onRetryUrl: (freshUrl: string) => void;
  onFatalError?: () => void;
}

/**
 * Coordinates media streaming/blob lifecycles, object URL revocation, media element
 * detachment, and 401 token-refresh retries with playback position restoration.
 */
export class MediaPlaybackController {
  public static readonly MEDIA_URL_MAX_RETRIES = 2;

  private currentObjectUrl: string | null = null;
  private previousObjectUrl: string | null = null;
  private mediaUrlRetries = 0;
  private pendingResumeTime: number | null = null;
  private blobLoadSub?: Subscription;
  private errorRetrySub?: Subscription;
  private destroy$ = new Subject<void>();

  constructor(
    private entryService: EntryService,
    private authService: AuthService,
    private notificationService: NotificationService,
  ) {}

  private resetPlaybackState(): void {
    this.mediaUrlRetries = 0;
    this.pendingResumeTime = null;
    this.cancelBlobLoad();
    this.cancelErrorRetry();
  }

  private forEachMediaElement(
    elements: Iterable<HTMLMediaElement> | HTMLMediaElement | null | undefined,
    fn: (el: HTMLMediaElement) => void,
  ): void {
    if (!elements) {
      return;
    }
    const list: Iterable<HTMLMediaElement> =
      Symbol.iterator in Object(elements)
        ? (elements as Iterable<HTMLMediaElement>)
        : [elements as HTMLMediaElement];
    for (const el of list) {
      fn(el);
    }
  }

  public togglePlayPause(el: HTMLMediaElement | null | undefined): void {
    if (!el) {
      return;
    }
    if (el.paused) {
      el.play()?.catch(() => {});
    } else {
      el.pause();
    }
  }

  /**
   * Cancels pending requests for an entry transition and pauses outgoing media
   * without clearing or revoking the currently displayed frame so callers can keep
   * the previous entry visible behind a loading spinner until the next one resolves.
   */
  public beginTransition(
    elements?: Iterable<HTMLMediaElement> | HTMLMediaElement | null,
  ): void {
    this.resetPlaybackState();
    this.pauseMediaElements(elements);
  }

  public resetForNewEntry(): void {
    this.resetPlaybackState();
    this.revokeObjectUrl();
  }

  public createStreamUrl(dbId: string, entryId: number): string {
    return this.entryService.getEntryFileUrl(dbId, entryId);
  }

  /**
   * Loads an image blob and swaps the active object URL atomically: the previous
   * URL is kept alive until the new blob resolves, and only revoked afterwards
   * (or via `commitObjectUrl()` / `teardown()`).
   */
  public loadImageBlob(dbId: string, entryId: number): Observable<string> {
    return this.entryService.getEntryFileBlob(dbId, entryId).pipe(
      takeUntil(this.destroy$),
      map((blob) => {
        const nextUrl = URL.createObjectURL(blob);
        this.revokePreviousObjectUrl();
        this.previousObjectUrl = this.currentObjectUrl;
        this.currentObjectUrl = nextUrl;
        return nextUrl;
      }),
    );
  }

  /**
   * Releases the superseded object URL after the view has swapped to the new URL.
   */
  public commitObjectUrl(): void {
    this.revokePreviousObjectUrl();
  }

  /**
   * Releases both the superseded and currently tracked object URLs when switching
   * away from an image blob to a non-blob entry (video, audio, generic, not-ready).
   */
  public retireImageObjectUrls(): void {
    this.revokeObjectUrl();
  }

  /**
   * Detaches outgoing media elements when switching entries/types and schedules
   * object URL cleanup after Angular swaps the DOM binding.
   */
  public commitMediaSwap(
    shouldDetach: boolean,
    hasIncomingNonBlob: boolean,
    elements?: Iterable<HTMLMediaElement> | HTMLMediaElement | null,
  ): void {
    if (shouldDetach) {
      this.detachMediaElements(elements);
    }
    // Capture and clear URLs synchronously so a rapid subsequent load cannot be revoked.
    const urlsToRevoke: string[] = [];
    if (hasIncomingNonBlob) {
      if (this.previousObjectUrl) {
        urlsToRevoke.push(this.previousObjectUrl);
      }
      if (this.currentObjectUrl && this.currentObjectUrl !== this.previousObjectUrl) {
        urlsToRevoke.push(this.currentObjectUrl);
      }
      this.previousObjectUrl = null;
      this.currentObjectUrl = null;
    } else if (this.previousObjectUrl) {
      urlsToRevoke.push(this.previousObjectUrl);
      this.previousObjectUrl = null;
    }
    if (urlsToRevoke.length > 0) {
      queueMicrotask(() => {
        for (const url of urlsToRevoke) {
          URL.revokeObjectURL(url);
        }
      });
    }
  }

  public trackBlobSubscription(sub: Subscription): void {
    this.cancelBlobLoad();
    this.blobLoadSub = sub;
  }

  public cancelBlobLoad(): void {
    if (this.blobLoadSub) {
      this.blobLoadSub.unsubscribe();
      this.blobLoadSub = undefined;
    }
  }

  private cancelErrorRetry(): void {
    if (this.errorRetrySub) {
      this.errorRetrySub.unsubscribe();
      this.errorRetrySub = undefined;
    }
  }

  public isCurrentObjectUrl(url: string | null): boolean {
    return !!this.currentObjectUrl && url === this.currentObjectUrl;
  }

  public revokePreviousObjectUrl(): void {
    if (this.previousObjectUrl) {
      URL.revokeObjectURL(this.previousObjectUrl);
      this.previousObjectUrl = null;
    }
  }

  public revokeObjectUrl(): void {
    this.revokePreviousObjectUrl();
    if (this.currentObjectUrl) {
      URL.revokeObjectURL(this.currentObjectUrl);
      this.currentObjectUrl = null;
    }
  }

  public pauseMediaElements(
    elements: Iterable<HTMLMediaElement> | HTMLMediaElement | null | undefined,
  ): void {
    this.forEachMediaElement(elements, (el) => el.pause());
  }

  public detachMediaElements(
    elements: Iterable<HTMLMediaElement> | HTMLMediaElement | null | undefined,
  ): void {
    this.forEachMediaElement(elements, (el) => {
      el.pause();
      el.removeAttribute('src');
      el.load();
    });
  }

  public teardown(elements?: Iterable<HTMLMediaElement> | HTMLMediaElement | null): void {
    this.resetPlaybackState();
    this.detachMediaElements(elements);
    this.revokeObjectUrl();
  }

  public destroy(elements?: Iterable<HTMLMediaElement> | HTMLMediaElement | null): void {
    this.destroy$.next();
    this.destroy$.complete();
    this.teardown(elements);
  }

  private failPlayback(onFatalError?: () => void): void {
    this.notificationService.showError('Media playback failed — the file could not be loaded.');
    onFatalError?.();
  }

  public handleMediaError(options: MediaErrorOptions): void {
    if (!options.currentUrl) {
      return;
    }

    if (this.isCurrentObjectUrl(options.currentUrl)) {
      this.failPlayback(options.onFatalError);
      return;
    }

    if (this.errorRetrySub && !this.errorRetrySub.closed) {
      return;
    }

    if (this.mediaUrlRetries >= MediaPlaybackController.MEDIA_URL_MAX_RETRIES) {
      this.failPlayback(options.onFatalError);
      return;
    }

    const el = options.mediaElement;
    const resumeTime =
      el && typeof el.currentTime === 'number' && el.currentTime > 0 ? el.currentTime : null;

    const sub = this.authService
      .forceAccessTokenRefresh()
      .pipe(
        take(1),
        takeUntil(this.destroy$),
        finalize(() => {
          this.errorRetrySub = undefined;
        }),
      )
      .subscribe(() => {
        if (!options.isStillActive()) {
          return;
        }
        const freshUrl = this.createStreamUrl(options.dbId, options.entryId);
        if (freshUrl === options.currentUrl) {
          this.failPlayback(options.onFatalError);
          return;
        }
        this.pendingResumeTime = resumeTime;
        this.mediaUrlRetries++;
        options.onRetryUrl(freshUrl);
      });
    if (!sub.closed) {
      this.errorRetrySub = sub;
    }
  }

  public restorePlaybackPosition(el: HTMLMediaElement | null | undefined): void {
    if (el && this.pendingResumeTime !== null && this.pendingResumeTime > 0) {
      try {
        el.currentTime = this.pendingResumeTime;
      } catch {
        // Some engines refuse the seek — fall back to playing from the start.
      }
    }
    this.pendingResumeTime = null;
  }
}
