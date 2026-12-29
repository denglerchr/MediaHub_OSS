import { DestroyRef } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { Subject } from 'rxjs';
import { finalize, takeUntil } from 'rxjs/operators';
import { Entry, EntryNavigationContext } from '../../core/models';
import { isEntryProcessing, isEntryQueued } from './entry-domain';

export interface EntryNavigationStepHooks {
  onPageFetchStart: () => void;
  onSelectEntry: (target: Entry, page: number) => void;
  onPageFetchEmpty: (dir: -1 | 1, targetPage: number) => void;
  onPageNoReadyEntries: (targetPage: number) => void;
  onPageFetchError: () => void;
}

/**
 * Pure controller encapsulating sibling entry navigation, busy-entry skipping,
 * cross-page auto-fetching, and stale-request cancellation for EntryDetailModalComponent.
 */
export class EntryNavigationController {
  public context: EntryNavigationContext | null = null;
  public entries: Entry[] = [];
  public page = 1;
  public hasNextPage = false;
  public isFetchingPage = false;

  private generation = 0;
  private cancel$ = new Subject<void>();

  public attach(ctx: EntryNavigationContext | null): void {
    this.generation++;
    this.cancel$.next();
    this.context = ctx;
    this.entries = ctx ? [...ctx.entries] : [];
    this.page = ctx?.currentPage ?? 1;
    this.hasNextPage = ctx?.hasNextPage ?? false;
    this.isFetchingPage = false;
  }

  public reset(): void {
    this.generation++;
    this.cancel$.next();
    this.isFetchingPage = false;
    this.context = null;
    this.entries = [];
  }

  public destroy(): void {
    this.cancel$.next();
    this.cancel$.complete();
  }

  public patchEntry(updated: Entry, loadedDbId: string | null): void {
    if (updated.database_id && loadedDbId && updated.database_id !== loadedDbId) {
      return;
    }
    const idx = this.entries.findIndex((e) => e.id === updated.id);
    if (idx !== -1) {
      this.entries[idx] = { ...this.entries[idx], ...updated };
      this.entries = [...this.entries];
    }
  }

  public getCurrentIndex(entryId: number | null | undefined): number {
    if (entryId === null || entryId === undefined || this.entries.length === 0) {
      return -1;
    }
    return this.entries.findIndex((e) => e.id === entryId);
  }

  public hasNavigation(entryId: number | null | undefined): boolean {
    return this.entries.length > 0 && this.getCurrentIndex(entryId) !== -1;
  }

  public positionLabel(entryId: number | null | undefined): string {
    const idx = this.getCurrentIndex(entryId);
    return idx === -1 ? '' : `${idx + 1} / ${this.entries.length}`;
  }

  public canStepPrev(entryId: number | null | undefined): boolean {
    if (!this.hasNavigation(entryId) || this.isFetchingPage) {
      return false;
    }
    return (
      this.findAdjacentNavigableIndex(this.getCurrentIndex(entryId), -1) !== -1 ||
      (this.page > 1 && !!this.context?.requestPage)
    );
  }

  public canStepNext(entryId: number | null | undefined): boolean {
    if (!this.hasNavigation(entryId) || this.isFetchingPage) {
      return false;
    }
    return (
      this.findAdjacentNavigableIndex(this.getCurrentIndex(entryId), 1) !== -1 ||
      (this.hasNextPage && !!this.context?.requestPage)
    );
  }

  public step(
    dir: -1 | 1,
    currentEntryId: number | null | undefined,
    destroyRef: DestroyRef,
    hooks: EntryNavigationStepHooks,
  ): void {
    const currentIndex = this.getCurrentIndex(currentEntryId);
    if (currentIndex === -1 || this.isFetchingPage) {
      return;
    }

    const targetIdx = this.findAdjacentNavigableIndex(currentIndex, dir);
    if (targetIdx !== -1) {
      const target = this.entries[targetIdx];
      hooks.onSelectEntry(target, this.page);
      this.context?.onEntryChanged?.(target, this.page);
      return;
    }

    const requestPage = this.context?.requestPage;
    if (!requestPage) {
      return;
    }
    const targetPage = dir === 1 ? this.page + 1 : this.page - 1;
    if ((dir === 1 && !this.hasNextPage) || (dir === -1 && targetPage < 1)) {
      return;
    }

    const gen = ++this.generation;
    this.isFetchingPage = true;
    hooks.onPageFetchStart();
    this.cancel$.next();

    requestPage(targetPage)
      .pipe(
        takeUntil(this.cancel$),
        takeUntilDestroyed(destroyRef),
        finalize(() => {
          if (gen === this.generation) {
            this.isFetchingPage = false;
          }
        }),
      )
      .subscribe({
        next: (entries) => {
          if (gen !== this.generation) {
            return;
          }
          this.isFetchingPage = false;
          if (!entries || entries.length === 0) {
            if (dir === 1) {
              this.hasNextPage = false;
            }
            hooks.onPageFetchEmpty(dir, targetPage);
            return;
          }

          const navigable = entries.filter((e) => !isEntryProcessing(e) && !isEntryQueued(e));
          if (navigable.length === 0) {
            hooks.onPageNoReadyEntries(targetPage);
            return;
          }

          this.entries = [...entries];
          this.page = targetPage;
          this.hasNextPage = this.context?.hasNextPage ?? false;

          const target = dir === 1 ? navigable[0] : navigable[navigable.length - 1];
          hooks.onSelectEntry(target, this.page);
          this.context?.onEntryChanged?.(target, this.page);
        },
        error: () => {
          if (gen !== this.generation) {
            return;
          }
          this.isFetchingPage = false;
          hooks.onPageFetchError();
        },
      });
  }

  private findAdjacentNavigableIndex(fromIndex: number, dir: -1 | 1): number {
    for (let i = fromIndex + dir; i >= 0 && i < this.entries.length; i += dir) {
      const candidate = this.entries[i];
      if (!isEntryProcessing(candidate) && !isEntryQueued(candidate)) {
        return i;
      }
    }
    return -1;
  }
}
