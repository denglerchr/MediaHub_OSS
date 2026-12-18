import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  DestroyRef,
  OnDestroy,
  OnInit,
  inject,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { Subscription } from 'rxjs';
import { finalize } from 'rxjs/operators';
import { DatabaseService } from '../../../core/services/database.service';
import { EntryService } from '../../../core/services/entry.service';
import { AuthService } from '../../../core/services/auth.service';
import { ModalService } from '../../../core/services/modal.service';
import { CreateDatabaseModalComponent } from '../../databases/create-database-modal/create-database-modal.component';
import { Database, User } from '../../../core/models';
import { MediaType } from '../../../core/models/enums';
import { Router } from '@angular/router';
import { SecureImageDirective } from '../../../shared/directives/secure-image.directive';
import { FormatBytesPipe } from '../../../shared/pipes/format-bytes.pipe';
import { getAllowedMediaTypes } from '../../../shared/utils/mime-types';
import { formatMediaTypeLabel } from '../../../shared/utils/entry-domain';

export type OverviewSortMode = 'name' | 'latest';
export const OVERVIEW_SORT_STORAGE_KEY = 'mediahub_overview_sort';

@Component({
  selector: 'app-overview-page',
  templateUrl: './overview-page.component.html',
  styleUrls: ['./overview-page.component.css'],
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [CommonModule, SecureImageDirective, FormatBytesPipe],
})
export class OverviewPageComponent implements OnInit, OnDestroy {
  public sortMode: OverviewSortMode = this.loadSortMode();
  public databases: Database[] = [];
  public currentUser: User | null = null;
  public dbPreviews: Record<string, string> = {};
  public failedPreviews = new Set<string>();
  public adminAccessByDbId: Record<string, boolean> = {};
  public dbIconsById: Record<string, string> = {};
  public dbBadgeById: Record<string, string> = {};
  public dbPlaceholderClassById: Record<string, string> = {};

  private rawDatabases: Database[] = [];
  private latestCreatedAtByDbId: Record<string, number> = {};
  private isLaunchingPreviews = false;
  private needsSortAfterPreviews = false;

  // FE-034: the entry_count each preview was derived from — databases$ emits on
  // unrelated updates and used to re-issue one searchEntries call per database on
  // every emission. (Accepted tradeoff per the review: two changes that keep the
  // count identical — delete one + upload one — refresh on the next count change.)
  private previewSearchCounts = new Map<string, number>();
  private previewSubs = new Map<string, Subscription>();

  private destroyRef = inject(DestroyRef);

  constructor(
    private databaseService: DatabaseService,
    private entryService: EntryService,
    private authService: AuthService,
    private modalService: ModalService,
    private router: Router,
    private cdr: ChangeDetectorRef,
  ) {}

  ngOnInit(): void {
    this.authService.currentUser$.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((user) => {
      this.currentUser = user;
      this.syncLatestTimestampsFromCache();
      this.applySort();
      this.updateDbMetadata();
      this.loadPreviews();
      this.cdr.markForCheck();
    });

    this.databaseService.databases$
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((databases) => {
        this.rawDatabases = databases || [];
        this.pruneRemovedDatabases();
        this.syncLatestTimestampsFromCache();
        this.applySort();
        this.updateDbMetadata();
        this.loadPreviews();
        this.cdr.markForCheck();
      });

    this.databaseService
      .loadDatabases()
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({ error: () => {} });
  }

  ngOnDestroy(): void {
    for (const sub of this.previewSubs.values()) {
      sub.unsubscribe();
    }
    this.previewSubs.clear();
  }

  public onSortModeChange(event: Event): void {
    const value = (event.target as HTMLSelectElement).value;
    if (value === 'name' || value === 'latest') {
      this.setSortMode(value);
    }
  }

  public setSortMode(mode: OverviewSortMode): void {
    if (this.sortMode === mode) {
      return;
    }
    this.sortMode = mode;
    this.saveSortMode(mode);
    this.applySort();
    this.cdr.markForCheck();
  }

  private loadSortMode(): OverviewSortMode {
    try {
      const saved = localStorage.getItem(OVERVIEW_SORT_STORAGE_KEY);
      if (saved === 'name' || saved === 'latest') {
        return saved;
      }
    } catch {
      // Ignore storage access errors (e.g., restricted environments)
    }
    return 'name';
  }

  private saveSortMode(mode: OverviewSortMode): void {
    try {
      localStorage.setItem(OVERVIEW_SORT_STORAGE_KEY, mode);
    } catch {
      // Ignore storage access errors
    }
  }

  private syncLatestTimestampsFromCache(): void {
    for (const db of this.rawDatabases) {
      const canView = this.authService.hasDatabasePermission(db.id, 'can_view');
      const entryCount = db.stats?.entry_count ?? 0;

      if (!canView || entryCount <= 0) {
        delete this.latestCreatedAtByDbId[db.id];
        if (entryCount <= 0) {
          this.databaseService.clearLatestEntryCreatedAt(db.id);
        }
        continue;
      }

      if (this.latestCreatedAtByDbId[db.id] === undefined) {
        const cached = this.databaseService.getLatestEntryCreatedAt(db.id);
        if (cached !== undefined && Number.isFinite(cached)) {
          this.latestCreatedAtByDbId[db.id] = cached;
        }
      }
    }
  }

  private compareByName(a: Database, b: Database): number {
    const baseCmp = a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
    if (baseCmp !== 0) {
      return baseCmp;
    }
    const exactCmp = a.name.localeCompare(b.name);
    if (exactCmp !== 0) {
      return exactCmp;
    }
    return a.id.localeCompare(b.id);
  }

  private compareByLatest(a: Database, b: Database): number {
    const tsA = this.latestCreatedAtByDbId[a.id];
    const tsB = this.latestCreatedAtByDbId[b.id];
    const hasA = typeof tsA === 'number' && Number.isFinite(tsA);
    const hasB = typeof tsB === 'number' && Number.isFinite(tsB);

    if (hasA && hasB) {
      if (tsB !== tsA) {
        return tsB - tsA;
      }
      return this.compareByName(a, b);
    }
    if (hasA !== hasB) {
      return hasA ? -1 : 1;
    }
    return this.compareByName(a, b);
  }

  private applySort(): void {
    const sorted = [...this.rawDatabases];
    sorted.sort((a, b) => {
      switch (this.sortMode) {
        case 'latest':
          return this.compareByLatest(a, b);
        case 'name':
        default:
          return this.compareByName(a, b);
      }
    });
    this.databases = sorted;
  }

  private flushPendingSort(): void {
    if (this.isLaunchingPreviews || this.previewSubs.size > 0 || !this.needsSortAfterPreviews) {
      return;
    }
    this.needsSortAfterPreviews = false;
    if (this.sortMode === 'latest') {
      this.applySort();
      this.cdr.markForCheck();
    }
  }

  private updateDbMetadata(): void {
    const adminAccess: Record<string, boolean> = {};
    const icons: Record<string, string> = {};
    const badges: Record<string, string> = {};
    const placeholderClasses: Record<string, string> = {};
    for (const db of this.databases) {
      adminAccess[db.id] = this.hasAdminAccess(db.id);
      icons[db.id] = this.getIconForDb(db);
      badges[db.id] = this.getBadgeLabelForDb(db);
      placeholderClasses[db.id] = this.getPlaceholderClassForDb(db);
    }
    this.adminAccessByDbId = adminAccess;
    this.dbIconsById = icons;
    this.dbBadgeById = badges;
    this.dbPlaceholderClassById = placeholderClasses;
  }

  private pruneRemovedDatabases(): void {
    const activeIds = new Set(this.rawDatabases.map((db) => db.id));

    for (const dbId of Object.keys(this.dbPreviews)) {
      if (!activeIds.has(dbId)) {
        delete this.dbPreviews[dbId];
      }
    }

    for (const dbId of Object.keys(this.latestCreatedAtByDbId)) {
      if (!activeIds.has(dbId)) {
        delete this.latestCreatedAtByDbId[dbId];
      }
    }

    for (const dbId of Array.from(this.previewSearchCounts.keys())) {
      if (!activeIds.has(dbId)) {
        this.previewSearchCounts.delete(dbId);
      }
    }

    for (const dbId of Array.from(this.failedPreviews)) {
      if (!activeIds.has(dbId)) {
        this.failedPreviews.delete(dbId);
      }
    }

    for (const [dbId, sub] of Array.from(this.previewSubs.entries())) {
      if (!activeIds.has(dbId)) {
        sub.unsubscribe();
        this.previewSubs.delete(dbId);
      }
    }
  }

  private cancelPreviewSub(dbId: string): void {
    const existingSub = this.previewSubs.get(dbId);
    if (existingSub) {
      existingSub.unsubscribe();
      this.previewSubs.delete(dbId);
    }
  }

  private clearPreviewState(dbId: string, clearServiceCache: boolean): void {
    this.cancelPreviewSub(dbId);
    delete this.dbPreviews[dbId];
    delete this.latestCreatedAtByDbId[dbId];
    if (clearServiceCache) {
      this.databaseService.clearLatestEntryCreatedAt(dbId);
    }
    this.previewSearchCounts.delete(dbId);
    this.failedPreviews.delete(dbId);
  }

  private loadPreviews(): void {
    this.isLaunchingPreviews = true;
    try {
      for (const db of this.rawDatabases) {
        if (!this.authService.hasDatabasePermission(db.id, 'can_view')) {
          this.clearPreviewState(db.id, false);
          continue;
        }

        const entryCount = db.stats?.entry_count ?? 0;
        if (entryCount <= 0) {
          this.clearPreviewState(db.id, true);
          continue;
        }

        // FE-034: only re-query the latest entry when the count actually changed.
        if (this.previewSearchCounts.get(db.id) === entryCount) {
          continue;
        }
        this.previewSearchCounts.set(db.id, entryCount);

        this.cancelPreviewSub(db.id);

        let sub: Subscription | null = null;
        const subscribedDbId = db.id;
        const isStale = (): boolean =>
          (sub !== null && this.previewSubs.get(subscribedDbId) !== sub) ||
          !this.rawDatabases.some((d) => d.id === subscribedDbId);

        // Query the latest entry by creation time to use as preview and sort timestamp
        sub = this.entryService
          .searchEntries(
            db.id,
            {
              pagination: { limit: 1 },
              sort: { field: 'created_at', direction: 'desc' },
            },
            { silent: true },
          )
          .pipe(
            takeUntilDestroyed(this.destroyRef),
            finalize(() => {
              if (sub && this.previewSubs.get(subscribedDbId) === sub) {
                this.previewSubs.delete(subscribedDbId);
              }
              this.flushPendingSort();
            }),
          )
          .subscribe({
            next: (entries) => {
              if (isStale()) {
                return;
              }
              if (entries && entries.length > 0) {
                const latestEntry = entries[0];
                if ((latestEntry.preview_filesize ?? 0) > 0) {
                  this.dbPreviews[db.id] = this.entryService.getEntryPreviewUrl(
                    db.id,
                    latestEntry.id,
                  );
                } else {
                  delete this.dbPreviews[db.id];
                }
                this.failedPreviews.delete(db.id);

                if (
                  typeof latestEntry.created_at === 'number' &&
                  Number.isFinite(latestEntry.created_at)
                ) {
                  if (this.latestCreatedAtByDbId[db.id] !== latestEntry.created_at) {
                    this.needsSortAfterPreviews = true;
                  }
                  this.latestCreatedAtByDbId[db.id] = latestEntry.created_at;
                  this.databaseService.setLatestEntryCreatedAt(db.id, latestEntry.created_at);
                }
              } else {
                delete this.dbPreviews[db.id];
                if (this.latestCreatedAtByDbId[db.id] !== undefined) {
                  this.needsSortAfterPreviews = true;
                }
                delete this.latestCreatedAtByDbId[db.id];
                this.databaseService.clearLatestEntryCreatedAt(db.id);
              }
              this.cdr.markForCheck();
            },
            error: (err) => {
              if (isStale()) {
                return;
              }
              this.previewSearchCounts.delete(db.id);
              console.error(`Failed to load latest entry for database ${db.name}`, err);
              this.cdr.markForCheck();
            },
          });

        if (!sub.closed) {
          this.previewSubs.set(db.id, sub);
        }
      }
    } finally {
      this.isLaunchingPreviews = false;
      this.flushPendingSort();
    }
  }

  public getIconForDb(db: Database): string {
    const allowed = getAllowedMediaTypes(db.config);
    if (allowed.length === 1) {
      switch (allowed[0]) {
        case MediaType.Image:
          return 'assets/icons/image-icon.svg';
        case MediaType.Audio:
          return 'assets/icons/audio-icon.svg';
        case MediaType.Video:
          return 'assets/icons/video-icon.svg';
        case MediaType.Generic:
          return 'assets/icons/file-icon.svg';
      }
    }
    return 'assets/icons/db-icon.svg';
  }

  public getPlaceholderClassForDb(db: Database): string {
    const allowed = getAllowedMediaTypes(db.config);
    if (allowed.length === 1) {
      switch (allowed[0]) {
        case MediaType.Image:
          return 'image-placeholder';
        case MediaType.Audio:
          return 'audio-placeholder';
        case MediaType.Video:
          return 'video-placeholder';
        case MediaType.Generic:
          return 'file-placeholder';
      }
    }
    return allowed.length === 0 ? 'readonly-placeholder' : 'unified-placeholder';
  }

  public getBadgeLabelForDb(db: Database): string {
    const allowed = getAllowedMediaTypes(db.config);
    if (allowed.length === 0) {
      return 'Read-only';
    }
    if (allowed.length === 4) {
      return 'All Media';
    }
    return allowed.map(formatMediaTypeLabel).join(' · ');
  }

  /** FE-028: stable trackBy key for the database cards. */
  public trackByDbId(index: number, db: Database): string {
    return db.id;
  }

  public handleImageError(dbId: string): void {
    this.failedPreviews.add(dbId);
    this.cdr.markForCheck();
  }

  public openCreateDatabaseModal(): void {
    this.modalService.open(CreateDatabaseModalComponent.MODAL_ID);
  }

  public goToDatabase(dbId: string): void {
    this.router.navigate(['/dashboard/db', dbId]);
  }

  public goToSettings(event: MouseEvent, dbId: string): void {
    event.preventDefault();
    event.stopPropagation();
    this.router.navigate(['/dashboard/settings', dbId]);
  }

  public hasAdminAccess(dbId: string): boolean {
    return this.authService.hasDatabasePermission(dbId, 'can_admin');
  }
}
