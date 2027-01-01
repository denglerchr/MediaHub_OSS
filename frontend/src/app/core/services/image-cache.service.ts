// frontend/src/app/services/image-cache.service.ts
import { Injectable, OnDestroy, Optional } from '@angular/core';
import { HttpClient, HttpHeaders } from '@angular/common/http';
import { Observable, Observer, Subscription } from 'rxjs';
import { map } from 'rxjs/operators';
import { AuthService } from './auth.service';

@Injectable({
  providedIn: 'root',
})
export class ImageCacheService implements OnDestroy {
  private readonly MAX_CACHE_SIZE = 1024;
  private cache = new Map<string, Observable<string>>();
  private resolvedBlobUrls = new Map<string, string>();

  // FE-025: reference counts per source URL. Consumers (secure-image directive)
  // retain() a URL while an element displays (or is loading) its blob and release()
  // it when they stop using it.
  private refCounts = new Map<string, number>();

  // FE-025: source URLs whose cache entry was evicted while still referenced. Their
  // blob URL is revoked only once the last reference goes away — never while a
  // rendered <img> still points at it.
  private evictedWhileInUse = new Set<string>();

  // N5: blob URLs superseded by a re-fetch of the same source URL while the old one
  // was still referenced (evict-while-referenced → re-fetch). They are revoked
  // together with the current blob once the last reference goes away — exactly once
  // each, never while an <img> may still show them.
  private supersededBlobUrls = new Map<string, string[]>();

  private authSubscription?: Subscription;
  private shareSubscription?: Subscription;

  constructor(
    private http: HttpClient,
    @Optional() private authService?: AuthService,
  ) {
    this.authSubscription = this.authService?.sessionCleared$?.subscribe(() => {
      this.clearAll();
    });
    this.shareSubscription = this.authService?.shareTokenChanged$?.subscribe(() => {
      this.clearAll();
    });
  }

  ngOnDestroy(): void {
    this.authSubscription?.unsubscribe();
    this.shareSubscription?.unsubscribe();
  }

  /**
   * Fetches an image blob from the given URL securely and returns a cached Object URL.
   * Multiple calls for the same URL share the exact same Observable and Blob URL.
   * Implements LRU eviction when cache reaches MAX_CACHE_SIZE (1024 entries).
   */
  public getBlobUrl(url: string): Observable<string> {
    if (this.cache.has(url)) {
      // Re-insert to refresh access order for LRU eviction
      const existing$ = this.cache.get(url)!;
      this.cache.delete(url);
      this.cache.set(url, existing$);
      return existing$;
    }

    this.evictOldestIfNecessary();

    let resolved = false;
    let resolvedUrl = '';
    let activeSubs = 0;
    let httpSub: Subscription | null = null;
    const observers = new Set<Observer<string>>();

    const stream$: Observable<string> = new Observable<string>((observer) => {
      if (resolved) {
        observer.next(resolvedUrl);
        observer.complete();
        return;
      }

      activeSubs++;
      observers.add(observer);

      if (!httpSub) {
        httpSub = this.http
          .get(url, {
            responseType: 'blob',
            headers: new HttpHeaders({ Accept: '*/*' }),
          })
          .pipe(map((blob) => URL.createObjectURL(blob)))
          .subscribe({
            next: (blobUrl) => {
              httpSub = null;
              const current = this.cache.get(url);
              if (current !== stream$ && current !== undefined) {
                // A newer request already owns this cache slot; discard stale blob and forward waiters.
                this.revokeBlobUrl(blobUrl);
                const snapshot = Array.from(observers);
                observers.clear();
                snapshot.forEach((o) => current.subscribe(o));
                return;
              }
              if (current !== stream$) {
                if ((this.refCounts.get(url) ?? 0) === 0) {
                  this.evictedWhileInUse.delete(url);
                  this.revokeBlobUrl(blobUrl);
                  const snapshot = Array.from(observers);
                  observers.clear();
                  snapshot.forEach((o) => o.complete());
                  return;
                }
                this.evictedWhileInUse.add(url);
              }

              const previousBlobUrl = this.resolvedBlobUrls.get(url);
              if (previousBlobUrl && previousBlobUrl !== blobUrl) {
                // N5: keep superseded blob until final release so on-screen <img> survives.
                const superseded = this.supersededBlobUrls.get(url);
                if (superseded) {
                  superseded.push(previousBlobUrl);
                } else {
                  this.supersededBlobUrls.set(url, [previousBlobUrl]);
                }
              }
              this.resolvedBlobUrls.set(url, blobUrl);
              resolved = true;
              resolvedUrl = blobUrl;

              // FE-025: if evicted while in flight and unreferenced, revoke immediately.
              if (this.evictedWhileInUse.has(url) && (this.refCounts.get(url) ?? 0) === 0) {
                this.evictedWhileInUse.delete(url);
                this.revokeNow(url);
              }

              const snapshot = Array.from(observers);
              observers.clear();
              snapshot.forEach((o) => {
                o.next(blobUrl);
                o.complete();
              });
            },
            error: (err) => {
              httpSub = null;
              // N5: only drop this cache entry if it has not been replaced by a newer fetch.
              if (this.cache.get(url) === stream$) {
                this.cache.delete(url);
              }
              const snapshot = Array.from(observers);
              observers.clear();
              snapshot.forEach((o) => o.error(err));
            },
          });
      }

      return () => {
        observers.delete(observer);
        activeSubs--;
        if (activeSubs === 0 && httpSub) {
          httpSub.unsubscribe();
          httpSub = null;
          if (this.cache.get(url) === stream$) {
            this.cache.delete(url);
          }
        }
      };
    });

    this.cache.set(url, stream$);
    return stream$;
  }

  private evictOldestIfNecessary(): void {
    if (this.cache.size >= this.MAX_CACHE_SIZE) {
      const oldestKey = this.cache.keys().next().value;
      if (oldestKey) {
        this.invalidate(oldestKey);
      }
    }
  }

  /**
   * FE-025: marks the blob URL for `url` as in use (an element is displaying it or
   * about to). Eviction will defer revocation while the reference is held.
   */
  public retain(url: string): void {
    this.refCounts.set(url, (this.refCounts.get(url) ?? 0) + 1);
  }

  /**
   * FE-025: drops one usage of the blob URL for `url`. If the entry was evicted while
   * referenced, its blob URL is revoked now that nobody uses it any more.
   */
  public release(url: string): void {
    const remaining = (this.refCounts.get(url) ?? 0) - 1;
    if (remaining > 0) {
      this.refCounts.set(url, remaining);
      return;
    }
    this.refCounts.delete(url);
    if (this.evictedWhileInUse.has(url)) {
      this.evictedWhileInUse.delete(url);
      this.revokeNow(url);
    }
  }

  /**
   * Invalidates and revokes a single cached image URL without triggering un-subscribed HTTP requests.
   * Revocation is deferred while the URL is still referenced (FE-025).
   */
  public invalidate(url: string): void {
    this.cache.delete(url);
    if ((this.refCounts.get(url) ?? 0) > 0) {
      this.evictedWhileInUse.add(url);
      return;
    }
    this.revokeNow(url);
  }

  /**
   * Clears and revokes all materialized Blob URLs in memory without triggering un-subscribed HTTP requests.
   * URLs still referenced keep their blob until released (FE-025).
   */
  public clearAll(): void {
    const urls = new Set<string>([...this.cache.keys(), ...this.resolvedBlobUrls.keys()]);
    urls.forEach((url) => {
      this.cache.delete(url);
      if ((this.refCounts.get(url) ?? 0) > 0) {
        this.evictedWhileInUse.add(url);
      } else {
        this.revokeNow(url);
      }
    });
    this.cache.clear();
  }

  private revokeNow(url: string): void {
    // N5: whatever references this source URL is gone — drop the cache entry too,
    // so a later getBlobUrl() re-fetches instead of replaying a revoked blob URL.
    this.cache.delete(url);

    const blobUrl = this.resolvedBlobUrls.get(url);
    if (blobUrl) {
      this.resolvedBlobUrls.delete(url);
      this.revokeBlobUrl(blobUrl);
    }

    // N5: revoke blobs superseded by a re-fetch of this source URL as well.
    const superseded = this.supersededBlobUrls.get(url);
    if (superseded) {
      this.supersededBlobUrls.delete(url);
      superseded.forEach((oldBlobUrl) => this.revokeBlobUrl(oldBlobUrl));
    }
  }

  private revokeBlobUrl(blobUrl: string): void {
    try {
      URL.revokeObjectURL(blobUrl);
    } catch (_) {
      // Revoking an already-released blob URL is harmless — never let it break
      // the eviction flow.
    }
  }
}
