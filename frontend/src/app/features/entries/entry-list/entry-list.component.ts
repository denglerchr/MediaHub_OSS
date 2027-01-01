import { CommonModule } from '@angular/common';
import {
  Component,
  Input,
  OnInit,
  ChangeDetectorRef,
  DestroyRef,
  ViewChild,
  HostListener,
  inject,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, ParamMap, Router } from '@angular/router';
import { of, Subject, merge, Observable } from 'rxjs';
import {
  switchMap,
  finalize,
  filter,
  take,
  map,
  distinctUntilChanged,
  debounceTime,
  tap,
  catchError,
} from 'rxjs/operators';
import {
  Database,
  User,
  SearchRequest,
  SearchFilter,
  SearchCondition,
  SearchSort,
  Entry,
  CoordinateBoundingBox,
  ConfirmationModalData,
} from '../../../core/models';
import { DatabaseService } from '../../../core/services/database.service';
import { EntryService } from '../../../core/services/entry.service';
import { AuthService } from '../../../core/services/auth.service';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import {
  EntryViewMode,
  UserPreferencesService,
} from '../../../core/services/user-preferences.service';
import { UploadEntryModalComponent } from '../upload-entry-modal/upload-entry-modal.component';
import { EntryDetailModalComponent } from '../entry-detail-modal/entry-detail-modal.component';
import { EditEntryModalComponent } from '../edit-entry-modal/edit-entry-modal.component';
import {
  FullscreenSettings,
  FullscreenSettingsModalComponent,
} from '../fullscreen-settings-modal/fullscreen-settings-modal.component';
import { PageHeaderComponent } from '../../../shared/components/page-header/page-header.component';
import { EntryGridComponent } from '../entry-grid/entry-grid.component';
import { EntryListViewComponent } from '../entry-list-view/entry-list-view.component';
import { FullscreenPlayerComponent } from '../fullscreen-player/fullscreen-player.component';
import { EntryMapComponent } from '../../../shared/components/entry-map/entry-map.component';
import { FileDragDropDirective } from '../../../shared/directives/file-drag-drop.directive';
import {
  getAllowedMediaTypes,
  getFileAcceptStringForConfig,
  isFileAllowedForConfig,
} from '../../../shared/utils/mime-types';
import { isReservedCustomFieldName } from '../../../shared/utils/validation';
import { resolveDatabasePermissions } from '../../../shared/utils/permissions';
import {
  canDeleteEntry,
  canEditEntry,
  formatAllowedMediaTypes,
  isEntryProcessing,
  isEntryQueued,
  isPlayableMediaType,
  resolveEntryMediaType,
} from '../../../shared/utils/entry-domain';
import { downloadBlob } from '../../../shared/utils/download';
import { EntryMapMarkerItem, buildCoordinateMarkers } from '../../../shared/utils/coordinates';
import { EntrySelectionController } from '../../../shared/utils/entry-selection.controller';
import {
  getAllOverlayFieldKeys,
  isEditableEventTarget,
} from '../../../shared/utils/entry-viewer.utils';
import {
  MAX_SEARCH_FILTER_CONDITIONS,
  QuickSearchChip,
  composeSearchFilter,
  countFilterConditions,
  removeQuickSearchToken,
  translateQuickSearch,
} from '../../../shared/utils/quick-search';
import {
  AvailableFilter,
  FilterChangedEvent,
  FilterChipDescriptor,
  SerializedFilterState,
  EntryFilterComponent,
} from '../entry-filter/entry-filter.component';
import {
  DEFAULT_SORT_OPTIONS,
  EMPTY_FILTER_STATE,
  TimestampSortField,
  buildAvailableFilters,
  buildSortOptions,
  buildTableColumns,
  clearCoordinateBoxInState,
  compileFilterState,
  isTimestampSortField,
  parseEntryListQueryParams,
  removeFilterChipFromState,
  serializeEntryListQueryParams,
  setCoordinateBoxInState,
} from '../entry-filter/entry-query.utils';
import {
  ActiveChipItem,
  EntryBrowseToolbarComponent,
} from './entry-browse-toolbar/entry-browse-toolbar.component';

export type { ActiveChipItem };

@Component({
  selector: 'app-entry-list',
  templateUrl: './entry-list.component.html',
  styleUrls: ['./entry-list.component.css'],
  standalone: true,
  imports: [
    CommonModule,
    FormsModule,
    PageHeaderComponent,
    EntryBrowseToolbarComponent,
    EntryFilterComponent,
    EntryGridComponent,
    EntryListViewComponent,
    EntryMapComponent,
    FullscreenPlayerComponent,
    FileDragDropDirective,
  ],
})
export class EntryListComponent implements OnInit {
  private static readonly QUICK_SEARCH_DEBOUNCE_MS = 1000;

  @ViewChild(EntryBrowseToolbarComponent) browseToolbar?: EntryBrowseToolbarComponent;
  @Input() shareMode = false;

  public entriesToShow: Entry[] = [];
  public currentUser: User | null = null;
  public hasPlayableMediaTypes = false;

  public isLoading = true;
  public activeFiltersCount = 0;
  public isFilterDrawerCollapsed = true;
  public loadError = false;
  public isBulkProcessing = false;
  public tableColumns: string[] = [];
  public availableFilters: AvailableFilter[] = [];

  public dbId: string | null = null;
  public currentDb: Database | null = null;
  public fileAcceptString: string | null = null;

  // Permissions
  public canView = false;
  public canCreate = false;
  public canEdit = false;
  public canDelete = false;

  // Quick Search, Sort & Chips
  public quickSearchText = '';
  public isQuickSearchPending = false;
  public quickSearchChips: QuickSearchChip[] = [];
  public advancedFilterChips: FilterChipDescriptor[] = [];
  public activeChips: ActiveChipItem[] = [];
  public sortField: TimestampSortField = 'timestamp';
  public sortDirection: 'asc' | 'desc' = 'desc';
  public sortFieldOptions: Array<{ value: TimestampSortField; label: string }> = [
    ...DEFAULT_SORT_OPTIONS,
  ];
  public serializedFilterState: SerializedFilterState = { ...EMPTY_FILTER_STATE, customFilters: [] };

  // Map View state
  public coordinateFields: string[] = [];
  public selectedMapField = '';
  public mapMarkers: EntryMapMarkerItem[] = [];
  public mapPlottedCount = 0;
  public hasActiveAreaFilter = false;

  // View & Pagination state
  public viewMode: EntryViewMode = 'grid';
  public currentPage = 1;
  public imagesPerPage = 200;
  public hasNextPage = false;

  // Selection controller (with thin public getters for backwards compatibility)
  public readonly selection = new EntrySelectionController();

  // Fullscreen Player state
  public showFullscreenPlayer = false;
  public fullscreenSettings: FullscreenSettings | null = null;

  private readonly destroyRef = inject(DestroyRef);
  private readonly router = inject(Router);
  private readonly userPreferences = inject(UserPreferencesService);

  private manualFetchTrigger$ = new Subject<void>();
  private routeRetry$ = new Subject<void>();
  private quickSearchInput$ = new Subject<string>();
  private quickSearchReset$ = new Subject<void>();

  private advancedConditions: SearchCondition[] = [];
  private currentFilterConditions: SearchFilter | undefined;
  private pendingDeepLinkEntryId: number | null = null;
  private deepLinkHandledForDb: string | null = null;
  private detailModalOpenedFromList = false;
  private emptyPageFallbackAttempted = false;

  constructor(
    private route: ActivatedRoute,
    private databaseService: DatabaseService,
    private entryService: EntryService,
    private authService: AuthService,
    private modalService: ModalService,
    private notificationService: NotificationService,
    private cdr: ChangeDetectorRef,
  ) {
    this.viewMode = this.userPreferences.getViewMode();
    this.imagesPerPage = this.userPreferences.getImagesPerPage();
  }

  public get selectedEntryIds(): Set<number> {
    return this.selection.selectedIds;
  }

  public get lastSelectedEntryId(): number | null {
    return this.selection.lastSelectedId;
  }

  public get hasCoordinateFields(): boolean {
    return this.coordinateFields.length > 0;
  }

  public get effectiveViewMode(): EntryViewMode {
    return this.viewMode === 'map' && !this.hasCoordinateFields ? 'grid' : this.viewMode;
  }

  public get currentSort(): SearchSort {
    return { field: this.sortField, direction: this.sortDirection };
  }

  @HostListener('document:keydown', ['$event'])
  onGlobalKeydown(event: KeyboardEvent): void {
    if (
      event.key === '/' &&
      !event.ctrlKey &&
      !event.metaKey &&
      !event.altKey &&
      !this.showFullscreenPlayer &&
      !this.modalService.hasOpenModals() &&
      !isEditableEventTarget(event.target) &&
      this.canView
    ) {
      event.preventDefault();
      this.browseToolbar?.focusSearch();
    }
  }

  ngOnInit(): void {
    this.authService.currentUser$.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((user) => {
      this.currentUser = user;
      this.updatePermissions();
      if (this.currentDb) {
        this.setupTableColumns(this.currentDb);
      }
      this.tryOpenPendingDeepLink();
      this.cdr.markForCheck();
    });

    this.modalService
      .getModalEvents(EntryDetailModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'close' && this.detailModalOpenedFromList) {
          this.detailModalOpenedFromList = false;
          this.syncEntryParamToUrl(null, false);
        }
      });

    this.quickSearchReset$
      .pipe(
        switchMap(() =>
          this.quickSearchInput$.pipe(
            debounceTime(EntryListComponent.QUICK_SEARCH_DEBOUNCE_MS),
            tap(() => {
              this.isQuickSearchPending = false;
              this.cdr.markForCheck();
            }),
            distinctUntilChanged(),
          ),
        ),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe((query) => {
        this.applyQuickSearch(query, true);
      });
    this.quickSearchReset$.next();

    merge(
      this.route.paramMap.pipe(
        map((params: ParamMap) => params.get('id')),
        distinctUntilChanged(),
      ),
      this.routeRetry$.pipe(map(() => this.dbId)),
    )
      .pipe(
        switchMap((id) => {
          this.closeActiveOverlaysForDbSwitch();
          if (!id) {
            this.resetDatabaseContext(null);
            this.isLoading = false;
            this.cdr.markForCheck();
            return of(null);
          }

          this.resetDatabaseContext(id);
          const parsedUrl = parseEntryListQueryParams(this.route.snapshot.queryParamMap);
          this.currentPage = parsedUrl.page;
          this.quickSearchText = parsedUrl.quickSearchText;
          this.sortField = parsedUrl.sortField;
          this.sortDirection = parsedUrl.sortDirection;
          this.pendingDeepLinkEntryId = parsedUrl.deepLinkEntryId;
          this.serializedFilterState = parsedUrl.filterState;
          this.isLoading = true;
          this.cdr.markForCheck();

          return this.databaseService.selectDatabase(id).pipe(
            catchError(() => {
              this.loadError = true;
              this.isLoading = false;
              this.cdr.markForCheck();
              return of(null);
            }),
            tap((db) => {
              if (db) {
                this.currentDb = db;
                this.fileAcceptString = getFileAcceptStringForConfig(db.config);
                this.updatePermissions();
                this.availableFilters = buildAvailableFilters(db);
                this.sortFieldOptions = buildSortOptions(db);
                this.setupCoordinateFields(db);
                this.setupTableColumns(db);
                this.applyUrlStateForDb(db, parsedUrl.filterState);
              } else {
                this.resetDatabaseContext(id);
                this.loadError = true;
              }
              this.cdr.markForCheck();
            }),
            switchMap((db) => {
              if (!db) {
                this.isLoading = false;
                this.cdr.markForCheck();
                return of(null);
              }

              return merge(
                of({ isSilent: false }),
                this.manualFetchTrigger$.pipe(map(() => ({ isSilent: false }))),
                this.entryService.refreshRequired$.pipe(map(() => ({ isSilent: true }))),
              ).pipe(
                tap(({ isSilent }) => {
                  if (!isSilent) {
                    this.isLoading = true;
                    this.loadError = false;
                    this.clearSelection();
                  }
                  this.cdr.markForCheck();
                }),
                switchMap(() => {
                  if (this.currentUser && !this.canView) {
                    this.isLoading = false;
                    this.entriesToShow = [];
                    this.hasNextPage = false;
                    this.rebuildMapMarkers();
                    this.cdr.markForCheck();
                    return of([] as Entry[]);
                  }
                  return this.entryService.searchEntries(id, this.buildSearchPayload()).pipe(
                    catchError(() => {
                      this.loadError = true;
                      this.entriesToShow = [];
                      this.hasNextPage = false;
                      this.isLoading = false;
                      if (this.currentDb) {
                        this.setupTableColumns(this.currentDb);
                      }
                      this.rebuildMapMarkers();
                      return of(null);
                    }),
                  );
                }),
              );
            }),
          );
        }),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe({
        next: (entries) => {
          if (!entries) return;
          if (entries.length === 0 && this.currentPage > 1) {
            if (!this.emptyPageFallbackAttempted) {
              this.emptyPageFallbackAttempted = true;
              this.currentPage--;
            } else {
              this.emptyPageFallbackAttempted = false;
              this.currentPage = 1;
            }
            this.syncStateToUrl();
            this.manualFetchTrigger$.next();
            return;
          }
          this.emptyPageFallbackAttempted = false;
          this.applyPagedEntries(entries);
          this.selection.prune(this.entriesToShow);
          this.loadError = false;
          this.isLoading = false;
          if (this.currentDb) {
            this.setupTableColumns(this.currentDb);
          }
          this.rebuildMapMarkers();
          this.tryOpenPendingDeepLink();
          this.cdr.markForCheck();
        },
        error: () => {
          this.isLoading = false;
          this.loadError = true;
          this.entriesToShow = [];
          this.hasNextPage = false;
          if (this.currentDb) {
            this.setupTableColumns(this.currentDb);
          }
          this.rebuildMapMarkers();
          this.cdr.markForCheck();
        },
      });

    this.entryService.entryCreated$
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((newEntry) => {
        if (!this.currentDb || newEntry.database_id !== this.currentDb.id) {
          return;
        }
        if (this.currentPage !== 1 || this.currentFilterConditions) {
          this.entryService.triggerImageListRefresh();
          return;
        }
        if (!this.entriesToShow.some((e) => e.id === newEntry.id)) {
          const updated = [newEntry, ...this.entriesToShow];
          updated.sort((a, b) => {
            const aVal = (a[this.sortField] ?? a.timestamp) || 0;
            const bVal = (b[this.sortField] ?? b.timestamp) || 0;
            return this.sortDirection === 'asc' ? aVal - bVal : bVal - aVal;
          });
          this.applyPagedEntries(updated);
          this.selection.prune(this.entriesToShow);
          this.setupTableColumns(this.currentDb);
          this.rebuildMapMarkers();
          this.cdr.markForCheck();
        }
      });

    this.entryService.entryUpdated$
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((updatedEntry) => {
        if (
          !this.currentDb ||
          (updatedEntry.database_id && updatedEntry.database_id !== this.currentDb.id)
        ) {
          return;
        }
        const index = this.entriesToShow.findIndex((e) => e.id === updatedEntry.id);
        if (index !== -1) {
          this.entriesToShow[index] = { ...this.entriesToShow[index], ...updatedEntry };
          this.entriesToShow = [...this.entriesToShow];
          this.selection.prune(this.entriesToShow);
          this.setupTableColumns(this.currentDb);
          this.rebuildMapMarkers();
          this.cdr.markForCheck();
        }
      });
  }

  private closeActiveOverlaysForDbSwitch(): void {
    if (this.showFullscreenPlayer) {
      this.closeFullscreenPlayer();
    }
    if (this.detailModalOpenedFromList) {
      this.detailModalOpenedFromList = false;
      this.modalService.close(EntryDetailModalComponent.MODAL_ID);
    }
    this.quickSearchReset$.next();
    this.isQuickSearchPending = false;
  }

  private resetDatabaseContext(dbId: string | null): void {
    this.dbId = dbId;
    this.currentDb = null;
    this.fileAcceptString = null;
    this.hasPlayableMediaTypes = false;
    this.tableColumns = [];
    this.availableFilters = [];
    this.activeFiltersCount = 0;
    this.isFilterDrawerCollapsed = true;
    this.entriesToShow = [];
    this.coordinateFields = [];
    this.selectedMapField = '';
    this.mapMarkers = [];
    this.mapPlottedCount = 0;
    this.hasActiveAreaFilter = false;
    this.imagesPerPage = this.userPreferences.getImagesPerPage();
    this.viewMode = this.userPreferences.getViewMode();
    this.sortField = 'timestamp';
    this.sortDirection = 'desc';
    this.hasNextPage = false;
    this.clearSelection();
    this.deepLinkHandledForDb = null;
    this.pendingDeepLinkEntryId = null;
    this.emptyPageFallbackAttempted = false;
    this.advancedConditions = [];
    this.advancedFilterChips = [];
    this.quickSearchChips = [];
    this.activeChips = [];
    this.serializedFilterState = { ...EMPTY_FILTER_STATE, customFilters: [] };
    this.currentFilterConditions = undefined;
    this.loadError = false;
    this.updatePermissions();
  }

  private applyUrlStateForDb(db: Database, urlFilterState: SerializedFilterState): void {
    if (!this.sortFieldOptions.some((o) => o.value === this.sortField)) {
      this.sortField = 'timestamp';
      this.sortDirection = 'desc';
    }
    const compiled = compileFilterState(urlFilterState, this.availableFilters);
    this.serializedFilterState = compiled.state;
    this.advancedConditions = compiled.conditions;
    this.advancedFilterChips = compiled.chips;

    const translated = translateQuickSearch(this.quickSearchText, db.custom_fields);
    const composed = composeSearchFilter(this.advancedConditions, translated.groups);
    if (countFilterConditions(composed) <= MAX_SEARCH_FILTER_CONDITIONS) {
      this.quickSearchChips = translated.chips;
      this.currentFilterConditions = composed;
    } else {
      this.quickSearchChips = [];
      this.currentFilterConditions = composeSearchFilter(this.advancedConditions, []);
    }
    this.recomputeHasActiveAreaFilter();
    this.rebuildActiveChips();
  }

  // --- Quick Search, Sort & Chips ---

  public onQuickSearchInput(value: string): void {
    this.quickSearchText = value;
    this.isQuickSearchPending = true;
    this.quickSearchInput$.next(value);
  }

  public onQuickSearchEnter(): void {
    this.quickSearchReset$.next();
    this.isQuickSearchPending = false;
    this.applyQuickSearch(this.quickSearchText, true);
  }

  public onQuickSearchEscape(): void {
    if (this.quickSearchText) {
      this.clearQuickSearch();
    } else {
      this.browseToolbar?.blurSearch();
    }
  }

  public clearQuickSearch(): void {
    this.quickSearchText = '';
    this.quickSearchReset$.next();
    this.isQuickSearchPending = false;
    this.applyQuickSearch('', true);
  }

  private applyQuickSearch(query: string, triggerFetch: boolean): void {
    if (!this.currentDb) {
      this.quickSearchText = query;
      return;
    }
    this.applyComposedFilters({
      triggerFetch,
      nextQuickQuery: query,
      limitMessage:
        'Search query generates too many conditions. Please shorten it or use field:value shorthand.',
    });
  }

  private applyComposedFilters(options: {
    triggerFetch: boolean;
    limitMessage: string;
    nextQuickQuery?: string;
    nextSort?: { field: TimestampSortField; direction: 'asc' | 'desc' };
    nextAdvanced?: {
      conditions: SearchCondition[];
      chips: FilterChipDescriptor[];
      state: SerializedFilterState;
      limit: number;
    };
  }): boolean {
    const query = options.nextQuickQuery ?? this.quickSearchText;
    const advConditions = options.nextAdvanced?.conditions ?? this.advancedConditions;
    const translated = translateQuickSearch(query, this.currentDb?.custom_fields ?? []);
    const composed = composeSearchFilter(advConditions, translated.groups);
    if (countFilterConditions(composed) > MAX_SEARCH_FILTER_CONDITIONS) {
      this.notificationService.showInfo(options.limitMessage);
      return false;
    }
    if (options.nextQuickQuery !== undefined) {
      this.quickSearchText = options.nextQuickQuery;
    }
    if (options.nextSort) {
      this.sortField = options.nextSort.field;
      this.sortDirection = options.nextSort.direction;
    }
    if (options.nextAdvanced) {
      this.advancedConditions = options.nextAdvanced.conditions;
      this.advancedFilterChips = options.nextAdvanced.chips;
      this.serializedFilterState = options.nextAdvanced.state;
      this.imagesPerPage = options.nextAdvanced.limit;
      this.userPreferences.setImagesPerPage(options.nextAdvanced.limit);
    }
    this.quickSearchChips = translated.chips;
    this.currentFilterConditions = composed;
    this.recomputeHasActiveAreaFilter();
    this.rebuildActiveChips();
    if (options.triggerFetch) {
      this.emptyPageFallbackAttempted = false;
      this.currentPage = 1;
      this.syncStateToUrl();
      this.manualFetchTrigger$.next();
    }
    this.cdr.markForCheck();
    return true;
  }

  private applyPagedEntries(entries: Entry[]): void {
    if (entries.length > this.imagesPerPage) {
      this.hasNextPage = true;
      this.entriesToShow = entries.slice(0, this.imagesPerPage);
    } else {
      this.hasNextPage = false;
      this.entriesToShow = entries;
    }
  }

  public onSortFieldChange(field: string): void {
    this.sortField = isTimestampSortField(field) ? field : 'timestamp';
    this.rebuildActiveChips();
    this.currentPage = 1;
    this.syncStateToUrl();
    this.manualFetchTrigger$.next();
    this.cdr.markForCheck();
  }

  public toggleSortDirection(): void {
    this.sortDirection = this.sortDirection === 'desc' ? 'asc' : 'desc';
    this.rebuildActiveChips();
    this.currentPage = 1;
    this.syncStateToUrl();
    this.manualFetchTrigger$.next();
    this.cdr.markForCheck();
  }

  public removeActiveChip(chip: ActiveChipItem): void {
    if (chip.source === 'quick' && typeof chip.quickTokenIndex === 'number') {
      const next = removeQuickSearchToken(this.quickSearchText, chip.quickTokenIndex);
      this.quickSearchReset$.next();
      this.isQuickSearchPending = false;
      this.applyQuickSearch(next, true);
    } else if (chip.source === 'advanced' && chip.advancedChip) {
      this.applyAdvancedStateUpdate(
        removeFilterChipFromState(this.serializedFilterState, chip.advancedChip),
      );
    } else if (chip.source === 'sort') {
      this.sortField = 'timestamp';
      this.sortDirection = 'desc';
      this.rebuildActiveChips();
      this.currentPage = 1;
      this.syncStateToUrl();
      this.manualFetchTrigger$.next();
      this.cdr.markForCheck();
    }
  }

  public clearAllActiveFilters(): void {
    this.quickSearchText = '';
    this.quickSearchReset$.next();
    this.isQuickSearchPending = false;
    this.sortField = 'timestamp';
    this.sortDirection = 'desc';
    this.applyAdvancedStateUpdate({ ...EMPTY_FILTER_STATE, customFilters: [] });
  }

  private applyAdvancedStateUpdate(nextState: SerializedFilterState): void {
    const compiled = compileFilterState(nextState, this.availableFilters);
    this.applyComposedFilters({
      triggerFetch: true,
      nextQuickQuery: this.quickSearchText,
      nextAdvanced: {
        conditions: compiled.conditions,
        chips: compiled.chips,
        state: compiled.state,
        limit: this.imagesPerPage,
      },
      limitMessage: 'Combined filters exceed maximum condition limit. Please simplify your query.',
    });
  }

  private rebuildActiveChips(): void {
    const chips: ActiveChipItem[] = [
      ...this.quickSearchChips.map(
        (q): ActiveChipItem => ({
          id: q.id,
          label: q.label,
          source: 'quick',
          quickTokenIndex: q.tokenIndex,
        }),
      ),
      ...this.advancedFilterChips.map(
        (a): ActiveChipItem => ({
          id: a.id,
          label: a.label,
          source: 'advanced',
          advancedChip: a,
        }),
      ),
    ];
    if (this.sortField !== 'timestamp' || this.sortDirection !== 'desc') {
      const sortLabel =
        this.sortFieldOptions.find((o) => o.value === this.sortField)?.label ?? this.sortField;
      chips.push({
        id: 'sort-active',
        label: `Sort: ${sortLabel} ${this.sortDirection === 'desc' ? '↓' : '↑'}`,
        source: 'sort',
      });
    }
    this.activeChips = chips;
  }

  // --- Map View Helpers ---

  private setupCoordinateFields(db: Database): void {
    this.coordinateFields = db.custom_fields
      .filter((f) => f.type === 'COORDINATE' && !isReservedCustomFieldName(f.name))
      .map((f) => f.name);
    this.selectedMapField =
      this.coordinateFields.length > 0 && this.coordinateFields.includes(this.selectedMapField)
        ? this.selectedMapField
        : (this.coordinateFields[0] ?? '');
  }

  private recomputeHasActiveAreaFilter(): void {
    this.hasActiveAreaFilter =
      !!this.selectedMapField &&
      this.advancedConditions.some(
        (c) => c.field === this.selectedMapField && c.operator === 'in_box',
      );
  }

  public onMapFieldChange(fieldName: string): void {
    this.selectedMapField = fieldName;
    this.recomputeHasActiveAreaFilter();
    this.rebuildMapMarkers();
    this.cdr.markForCheck();
  }

  private rebuildMapMarkers(): void {
    this.mapMarkers = buildCoordinateMarkers(this.entriesToShow, this.selectedMapField);
    this.mapPlottedCount = this.mapMarkers.length;
  }

  public onMapAreaFilterRequested(box: CoordinateBoundingBox): void {
    if (!this.selectedMapField) return;
    this.applyAdvancedStateUpdate(
      setCoordinateBoxInState(this.serializedFilterState, this.selectedMapField, box),
    );
  }

  public onMapAreaFilterCleared(): void {
    if (!this.selectedMapField) return;
    this.applyAdvancedStateUpdate(
      clearCoordinateBoxInState(this.serializedFilterState, this.selectedMapField),
    );
  }

  // --- URL Sync & Deep Links ---

  private syncStateToUrl(replaceUrl = true): void {
    if (!this.dbId) return;
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: serializeEntryListQueryParams({
        page: this.currentPage,
        quickSearchText: this.quickSearchText,
        sortField: this.sortField,
        sortDirection: this.sortDirection,
        filterState: this.serializedFilterState,
      }),
      queryParamsHandling: 'merge',
      preserveFragment: true,
      replaceUrl,
    });
  }

  private syncEntryParamToUrl(entryId: number | null, pushHistory: boolean): void {
    if (!this.dbId) return;
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: { entry: entryId },
      queryParamsHandling: 'merge',
      preserveFragment: true,
      replaceUrl: !pushHistory,
    });
  }

  private tryOpenPendingDeepLink(): void {
    if (!this.dbId || this.pendingDeepLinkEntryId === null || this.deepLinkHandledForDb === this.dbId) {
      return;
    }
    if (!this.canView) {
      if (this.currentUser) {
        this.deepLinkHandledForDb = this.dbId;
        this.pendingDeepLinkEntryId = null;
        this.syncEntryParamToUrl(null, false);
      }
      return;
    }
    const targetId = this.pendingDeepLinkEntryId;
    this.deepLinkHandledForDb = this.dbId;
    this.pendingDeepLinkEntryId = null;

    const existing = this.entriesToShow.find((e) => e.id === targetId);
    if (existing) {
      if (isEntryProcessing(existing)) {
        this.notificationService.showInfo('Entry processing...');
        this.syncEntryParamToUrl(null, false);
        return;
      }
      this.openDetailModal(existing, false);
      return;
    }

    const dbId = this.dbId;
    this.entryService
      .getEntryMeta(dbId, targetId, { silent: true })
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: (entry) => {
          if (this.dbId !== dbId) return;
          if (isEntryProcessing(entry)) {
            this.notificationService.showInfo('Entry processing...');
            this.syncEntryParamToUrl(null, false);
            return;
          }
          this.openDetailModal(entry, false);
        },
        error: () => {
          if (this.dbId !== dbId) return;
          this.notificationService.showInfo(`Entry #${targetId} could not be found.`);
          this.syncEntryParamToUrl(null, false);
        },
      });
  }

  // --- Permissions & Filter Setup ---

  private updatePermissions(): void {
    if (this.shareMode) {
      this.canView = !!this.currentDb;
      this.canCreate = false;
      this.canEdit = false;
      this.canDelete = false;
      return;
    }
    const perms = resolveDatabasePermissions(this.currentUser, this.currentDb ? this.dbId : null);
    this.canView = perms.canView;
    this.canCreate = perms.canCreate;
    this.canEdit = perms.canEdit;
    this.canDelete = perms.canDelete;
  }

  onFilterApplied(event: FilterChangedEvent): void {
    this.quickSearchReset$.next();
    this.isQuickSearchPending = false;
    this.applyComposedFilters({
      triggerFetch: true,
      nextSort: { field: event.sortField, direction: event.sortDirection },
      nextAdvanced: {
        conditions: event.conditions,
        chips: event.chips,
        state: event.state,
        limit: event.limit,
      },
      limitMessage: 'Combined filters exceed maximum condition limit. Please simplify your query.',
    });
  }

  toggleFilters(): void {
    this.isFilterDrawerCollapsed = !this.isFilterDrawerCollapsed;
    this.cdr.markForCheck();
  }

  retryLoad(): void {
    if (this.loadError && !this.currentDb && this.dbId) {
      this.loadError = false;
      this.routeRetry$.next();
      return;
    }
    this.loadError = false;
    this.manualFetchTrigger$.next();
  }

  private buildSearchPayload(pageOverride?: number, limitOverride?: number): SearchRequest {
    const page = pageOverride ?? this.currentPage;
    const limit = limitOverride ?? this.imagesPerPage;
    const payload: SearchRequest = {
      pagination: { limit: limit + 1, offset: (page - 1) * limit },
      sort: this.currentSort,
    };
    if (this.currentFilterConditions) {
      payload.filter = this.currentFilterConditions;
    }
    return payload;
  }

  private setupTableColumns(db: Database): void {
    this.tableColumns = buildTableColumns(db, this.entriesToShow, this.canEdit || this.canDelete);
    this.hasPlayableMediaTypes =
      getAllowedMediaTypes(db.config).some(isPlayableMediaType) ||
      this.entriesToShow.some((e) => isPlayableMediaType(resolveEntryMediaType(e)));
  }

  // --- Selection & Bulk Actions ---

  toggleSelection(event: { entry: Entry; event: MouseEvent }): void {
    this.selection.toggle(event.entry, event.event, this.entriesToShow);
  }

  clearSelection(): void {
    this.selection.clear();
  }

  onBulkDownload(): void {
    if (!this.dbId || this.selectedEntryIds.size === 0) return;
    const dbId = this.dbId;
    const dbName = this.currentDb?.name || 'database';
    this.isBulkProcessing = true;
    this.entryService
      .bulkExportEntries(dbId, Array.from(this.selectedEntryIds))
      .pipe(
        takeUntilDestroyed(this.destroyRef),
        finalize(() => (this.isBulkProcessing = false)),
      )
      .subscribe({
        next: (blob) => {
          downloadBlob(blob, `${dbName}_export.zip`);
          this.notificationService.showSuccess('Export downloaded successfully.');
          if (this.dbId === dbId) this.clearSelection();
        },
        error: () => {},
      });
  }

  onBulkDelete(): void {
    if (this.shareMode || !this.canDelete || !this.dbId || !this.currentDb || this.selectedEntryIds.size === 0) return;
    const blocked = this.entriesToShow.find(
      (e) => this.selectedEntryIds.has(e.id) && !canDeleteEntry(e),
    );
    if (blocked) {
      return this.notificationService.showError(
        `Cannot delete: entry ${blocked.id} is still ${blocked.status}.`,
      );
    }
    const dbId = this.dbId;
    const ids = Array.from(this.selectedEntryIds);
    const modalData: ConfirmationModalData = {
      title: 'Confirm Bulk Deletion',
      message: `Are you sure you want to delete ${ids.length} selected entries from '${this.currentDb.name}'?`,
    };
    this.modalService
      .confirm(modalData)
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe(() => {
        this.isBulkProcessing = true;
        this.entryService
          .bulkDeleteEntries(dbId, ids)
          .pipe(
            takeUntilDestroyed(this.destroyRef),
            finalize(() => (this.isBulkProcessing = false)),
          )
          .subscribe({
            next: () => {
              if (this.dbId === dbId) this.clearSelection();
            },
            error: () => {},
          });
      });
  }

  // --- Modals, Fullscreen, Upload & Pagination ---

  openUploadModal(fileInput?: HTMLInputElement): void {
    if (!this.dbId || !this.currentDb) {
      this.notificationService.showInfo('Please select a database first.');
      return;
    }
    if (!this.canCreate) {
      this.notificationService.showInfo('Cannot upload here.');
      return;
    }
    if (fileInput) {
      fileInput.value = '';
      fileInput.click();
    } else {
      this.modalService.open(UploadEntryModalComponent.MODAL_ID);
    }
  }

  onFabFileSelected(event: Event): void {
    const input = event.target as HTMLInputElement;
    if (!input.files || input.files.length === 0 || !this.currentDb) return;
    this.handleIncomingFiles(Array.from(input.files), 'selected');
  }

  openEditModal(entry: Entry): void {
    if (this.shareMode || !this.canEdit || !this.dbId) return;
    if (!canEditEntry(entry)) {
      return this.notificationService.showError(`Cannot edit ${entry.status} entry.`);
    }
    this.entryService.selectEntry(entry);
    this.modalService.open(EditEntryModalComponent.MODAL_ID);
  }

  openDeleteConfirm(entry: Entry): void {
    if (this.shareMode || !this.canDelete || !this.currentDb) return;
    if (!canDeleteEntry(entry)) {
      return this.notificationService.showError(`Cannot delete ${entry.status} entry.`);
    }
    const dbId = this.currentDb.id;
    this.modalService
      .confirm({ message: `Delete entry ${entry.id}?` })
      .pipe(filter(Boolean), takeUntilDestroyed(this.destroyRef))
      .subscribe(() => {
        this.entryService
          .deleteEntry(dbId, entry.id)
          .pipe(takeUntilDestroyed(this.destroyRef))
          .subscribe({ error: () => {} });
      });
  }

  openFullscreenSettingsModal(): void {
    if (!this.dbId || !this.currentDb) {
      this.notificationService.showInfo('Please select a database first.');
      return;
    }
    this.modalService
      .open(FullscreenSettingsModalComponent.MODAL_ID)
      .pipe(take(1), takeUntilDestroyed(this.destroyRef))
      .subscribe((result) => {
        if (result) {
          this.fullscreenSettings = {
            ...result,
            activeFilter: result.source === 'filtered' ? this.currentFilterConditions : undefined,
            activeSort: this.currentSort,
          };
          this.showFullscreenPlayer = true;
          this.cdr.detectChanges();
        }
      });
  }

  private launchQuickFullscreen(entry: Entry): void {
    if (!this.dbId || !this.currentDb) return;
    const isOnCurrentPage = this.entriesToShow.some((e) => e.id === entry.id);
    const initialEntries = isOnCurrentPage ? [...this.entriesToShow] : [entry];
    this.fullscreenSettings = {
      mode: 'manual',
      source: 'filtered',
      delaySeconds: 20,
      entryLimit: Math.max(initialEntries.length, 1),
      shuffle: false,
      repeat: false,
      overlayVisibility: 'always',
      overlayFields: getAllOverlayFieldKeys(this.currentDb.custom_fields),
      startEntryId: entry.id,
      activeFilter: this.currentFilterConditions,
      activeSort: this.currentSort,
      initialEntries,
    };
    this.showFullscreenPlayer = true;
    this.cdr.detectChanges();
  }

  closeFullscreenPlayer(): void {
    this.showFullscreenPlayer = false;
    this.fullscreenSettings = null;
    this.cdr.markForCheck();
  }

  openDetailModal(entry: Entry, _pushUrlHistory = false): void {
    if (!this.dbId) return;
    if (isEntryProcessing(entry)) {
      this.notificationService.showInfo('Entry processing...');
      return;
    }
    const dbId = this.dbId;
    const navContext = {
      dbId,
      entries: [...this.entriesToShow],
      currentPage: this.currentPage,
      hasNextPage: this.hasNextPage,
      requestPage: (targetPage: number): Observable<Entry[]> =>
        this.entryService.searchEntries(dbId, this.buildSearchPayload(targetPage)).pipe(
          map((fetched) => {
            if (this.dbId !== dbId || fetched.length === 0) {
              return [] as Entry[];
            }
            const pageSlice =
              fetched.length > this.imagesPerPage ? fetched.slice(0, this.imagesPerPage) : fetched;
            const hasReady = pageSlice.some((e) => !isEntryProcessing(e) && !isEntryQueued(e));
            if (hasReady) {
              this.emptyPageFallbackAttempted = false;
              this.currentPage = targetPage;
              this.applyPagedEntries(fetched);
              this.clearSelection();
              if (this.currentDb) {
                this.setupTableColumns(this.currentDb);
              }
              navContext.hasNextPage = this.hasNextPage;
              navContext.currentPage = this.currentPage;
              navContext.entries = [...this.entriesToShow];
              this.rebuildMapMarkers();
              this.syncStateToUrl(true);
              this.cdr.markForCheck();
            }
            return pageSlice;
          }),
        ),
      onEntryChanged: (nextEntry: Entry) => this.syncEntryParamToUrl(nextEntry.id, false),
      onLaunchFullscreen: (targetEntry: Entry) => this.launchQuickFullscreen(targetEntry),
    };

    this.detailModalOpenedFromList = true;
    this.entryService.selectEntry(entry);
    this.syncEntryParamToUrl(entry.id, false);
    this.modalService.open(EntryDetailModalComponent.MODAL_ID, { navigation: navContext });
  }

  public setViewMode(mode: EntryViewMode): void {
    this.viewMode = mode;
    this.userPreferences.setViewMode(mode);
    if (mode === 'map') {
      this.rebuildMapMarkers();
    }
    this.cdr.markForCheck();
  }

  public nextPage(): void {
    if (this.hasNextPage) {
      this.currentPage++;
      this.syncStateToUrl();
      this.manualFetchTrigger$.next();
    }
  }

  public prevPage(): void {
    if (this.currentPage > 1) {
      this.currentPage--;
      this.syncStateToUrl();
      this.manualFetchTrigger$.next();
    }
  }

  onFilesDropped(files: File[]): void {
    if (this.shareMode) {
      return;
    }
    if (!this.currentDb || !this.canCreate) {
      this.notificationService.showInfo('Cannot upload here.');
      return;
    }
    this.handleIncomingFiles(files, 'dropped');
  }

  private handleIncomingFiles(files: File[], source: 'selected' | 'dropped'): void {
    if (!this.currentDb) return;
    const validFiles = files.filter((f) => isFileAllowedForConfig(this.currentDb!.config, f));
    if (validFiles.length === 0) {
      this.notificationService.showError(
        `No valid files ${source}. Allowed types: ${formatAllowedMediaTypes(this.currentDb.config)}`,
      );
      return;
    }
    if (validFiles.length < files.length) {
      this.notificationService.showInfo(
        `Skipped ${files.length - validFiles.length} file(s) of invalid type.`,
      );
    }
    this.modalService.open(UploadEntryModalComponent.MODAL_ID, { files: validFiles });
  }
}
