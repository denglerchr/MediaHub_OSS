import { ComponentFixture, TestBed } from '@angular/core/testing';
import { NO_ERRORS_SCHEMA } from '@angular/core';
import { Router } from '@angular/router';
import { BehaviorSubject, Observable, Subject, of } from 'rxjs';
import { OVERVIEW_SORT_STORAGE_KEY, OverviewPageComponent } from './overview-page.component';
import { DatabaseService } from '../../../core/services/database.service';
import { EntryService } from '../../../core/services/entry.service';
import { AuthService } from '../../../core/services/auth.service';
import { ModalService } from '../../../core/services/modal.service';
import { SecureImageDirective } from '../../../shared/directives/secure-image.directive';
import { ContentType, Database, Entry, User } from '../../../core/models';

describe('OverviewPageComponent', () => {
  let fixture: ComponentFixture<OverviewPageComponent>;
  let component: OverviewPageComponent;
  let databases$: BehaviorSubject<Database[]>;
  let currentUser$: BehaviorSubject<User | null>;
  let searchEntriesSpy: jasmine.Spy;
  let hasDatabasePermissionSpy: jasmine.Spy;
  let latestCache: Map<string, number>;

  const makeDb = (
    id: string,
    name: string,
    contentType: ContentType,
    entryCount = 0,
  ): Database => ({
    id,
    name,
    content_type: contentType,
    n_max_queued: 10,
    config: { create_preview: true, auto_conversion: '' },
    housekeeping: {
      interval: '24h',
      disk_space: '',
      max_age: '',
    },
    custom_fields: [],
    stats: {
      entry_count: entryCount,
      total_disk_space_bytes: entryCount * 1024,
      queued_count: 0,
    },
  });

  const makeEntry = (id: number, createdAt: number, previewFilesize = 512): Entry =>
    ({
      id,
      timestamp: createdAt,
      created_at: createdAt,
      updated_at: createdAt,
      status: 'ready',
      mime_type: 'image/webp',
      preview_filesize: previewFilesize,
    }) as Entry;

  const defaultUser: User = {
    id: 'u1',
    username: 'alice',
    is_admin: true,
    account_type: 'local',
    permissions: [],
  };

  function createComponent(): void {
    fixture = TestBed.createComponent(OverviewPageComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  }

  function cardTitles(): string[] {
    return Array.from(
      fixture.nativeElement.querySelectorAll('.db-card-title') as NodeListOf<HTMLElement>,
    ).map((el) => el.textContent?.trim() || '');
  }

  beforeEach(async () => {
    localStorage.removeItem(OVERVIEW_SORT_STORAGE_KEY);
    databases$ = new BehaviorSubject<Database[]>([]);
    currentUser$ = new BehaviorSubject<User | null>(defaultUser);
    latestCache = new Map<string, number>();

    searchEntriesSpy = jasmine.createSpy('searchEntries').and.returnValue(of([]));
    hasDatabasePermissionSpy = jasmine.createSpy('hasDatabasePermission').and.returnValue(true);

    const databaseServiceMock = {
      databases$,
      loadDatabases: jasmine.createSpy('loadDatabases').and.returnValue(of([])),
      getLatestEntryCreatedAt: (dbId: string) => latestCache.get(dbId),
      setLatestEntryCreatedAt: (dbId: string, createdAt: number) =>
        latestCache.set(dbId, createdAt),
      clearLatestEntryCreatedAt: (dbId: string) => latestCache.delete(dbId),
    };

    const entryServiceMock = {
      searchEntries: searchEntriesSpy,
      getEntryPreviewUrl: (dbId: string, entryId: number) =>
        `/api/database/${dbId}/entry/${entryId}/preview`,
    };

    const authServiceMock = {
      currentUser$,
      hasDatabasePermission: hasDatabasePermissionSpy,
    };

    const modalServiceMock = {
      open: jasmine.createSpy('open'),
    };

    const routerMock = {
      navigate: jasmine.createSpy('navigate'),
    };

    await TestBed.configureTestingModule({
      imports: [OverviewPageComponent],
      providers: [
        { provide: DatabaseService, useValue: databaseServiceMock },
        { provide: EntryService, useValue: entryServiceMock },
        { provide: AuthService, useValue: authServiceMock },
        { provide: ModalService, useValue: modalServiceMock },
        { provide: Router, useValue: routerMock },
      ],
    })
      .overrideComponent(OverviewPageComponent, {
        remove: { imports: [SecureImageDirective] },
        add: { schemas: [NO_ERRORS_SCHEMA] },
      })
      .compileComponents();
  });

  afterEach(() => {
    localStorage.removeItem(OVERVIEW_SORT_STORAGE_KEY);
  });

  it('hides the sort control when 0 or 1 database is present and shows it when > 1', () => {
    createComponent();
    expect(fixture.nativeElement.querySelector('.sort-control')).toBeNull();

    databases$.next([makeDb('db1', 'Alpha', ContentType.Image)]);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.sort-control')).toBeNull();

    databases$.next([
      makeDb('db1', 'Alpha', ContentType.Image),
      makeDb('db2', 'Beta', ContentType.Video),
    ]);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.sort-control')).not.toBeNull();
  });

  it('defaults to case-insensitive alphabetical sorting with deterministic tie-breaking', () => {
    databases$.next([
      makeDb('id-z', 'zeta', ContentType.File),
      makeDb('id-b', 'Beta', ContentType.Audio),
      makeDb('id-a2', 'alpha', ContentType.Video),
      makeDb('id-a1', 'alpha', ContentType.Image),
    ]);
    createComponent();

    expect(component.sortMode).toBe('name');
    expect(component.databases.map((db) => db.id)).toEqual(['id-a1', 'id-a2', 'id-b', 'id-z']);
    expect(cardTitles()).toEqual(['alpha', 'alpha', 'Beta', 'zeta']);
  });

  it('sorts by media type (image -> video -> audio -> file) then name and persists choice', () => {
    databases$.next([
      makeDb('f1', 'Docs', ContentType.File),
      makeDb('a1', 'Podcasts', ContentType.Audio),
      makeDb('v1', 'Clips', ContentType.Video),
      makeDb('i2', 'Zebra Shots', ContentType.Image),
      makeDb('i1', 'Alpha Shots', ContentType.Image),
    ]);
    createComponent();

    const select = fixture.nativeElement.querySelector('select.sort-select') as HTMLSelectElement;
    expect(select).toBeTruthy();

    select.value = 'type';
    select.dispatchEvent(new Event('change'));
    fixture.detectChanges();

    expect(component.sortMode).toBe('type');
    expect(localStorage.getItem(OVERVIEW_SORT_STORAGE_KEY)).toBe('type');
    expect(cardTitles()).toEqual(['Alpha Shots', 'Zebra Shots', 'Clips', 'Podcasts', 'Docs']);
  });

  it('queries searchEntries by created_at desc and places empty/unviewable DBs last in latest mode', () => {
    localStorage.setItem(OVERVIEW_SORT_STORAGE_KEY, 'latest');
    hasDatabasePermissionSpy.and.callFake((dbId: string) => dbId !== 'db-restricted');

    searchEntriesSpy.and.callFake((dbId: string): Observable<Entry[]> => {
      if (dbId === 'db-older') return of([makeEntry(1, 1000)]);
      if (dbId === 'db-newer') return of([makeEntry(2, 5000)]);
      return of([]);
    });

    databases$.next([
      makeDb('db-empty-z', 'Zebra Empty', ContentType.Image, 0),
      makeDb('db-older', 'Older DB', ContentType.Image, 3),
      makeDb('db-restricted', 'Alpha Restricted', ContentType.Video, 4),
      makeDb('db-newer', 'Newer DB', ContentType.Video, 2),
      makeDb('db-empty-a', 'Beta Empty', ContentType.Audio, 0),
    ]);

    createComponent();

    expect(searchEntriesSpy).toHaveBeenCalledTimes(2);
    expect(searchEntriesSpy).toHaveBeenCalledWith(
      'db-older',
      { pagination: { limit: 1 }, sort: { field: 'created_at', direction: 'desc' } },
      { silent: true },
    );
    expect(searchEntriesSpy).toHaveBeenCalledWith(
      'db-newer',
      { pagination: { limit: 1 }, sort: { field: 'created_at', direction: 'desc' } },
      { silent: true },
    );

    expect(cardTitles()).toEqual([
      'Newer DB',
      'Older DB',
      'Alpha Restricted',
      'Beta Empty',
      'Zebra Empty',
    ]);
  });

  it('batches cold-load sorting in latest mode until all preview queries settle', () => {
    localStorage.setItem(OVERVIEW_SORT_STORAGE_KEY, 'latest');

    const subjects: Record<string, Subject<Entry[]>> = {
      'db-1': new Subject<Entry[]>(),
      'db-2': new Subject<Entry[]>(),
      'db-3': new Subject<Entry[]>(),
    };
    searchEntriesSpy.and.callFake((dbId: string) => subjects[dbId].asObservable());

    databases$.next([
      makeDb('db-1', 'Alpha', ContentType.Image, 1),
      makeDb('db-2', 'Beta', ContentType.Image, 1),
      makeDb('db-3', 'Gamma', ContentType.Image, 1),
    ]);

    createComponent();
    expect(cardTitles()).toEqual(['Alpha', 'Beta', 'Gamma']);

    // Resolve first DB only: order must NOT jump yet.
    subjects['db-2'].next([makeEntry(20, 9000)]);
    subjects['db-2'].complete();
    fixture.detectChanges();
    expect(cardTitles()).toEqual(['Alpha', 'Beta', 'Gamma']);

    // Error on second DB: third is still pending, so order still waits.
    subjects['db-1'].error(new Error('network error'));
    fixture.detectChanges();
    expect(cardTitles()).toEqual(['Alpha', 'Beta', 'Gamma']);

    // Resolve final pending DB: single batch re-sort now applies.
    subjects['db-3'].next([makeEntry(30, 3000)]);
    subjects['db-3'].complete();
    fixture.detectChanges();
    expect(cardTitles()).toEqual(['Beta', 'Gamma', 'Alpha']);
  });

  it('orders immediately from warm DatabaseService cache before async preview requests finish', () => {
    localStorage.setItem(OVERVIEW_SORT_STORAGE_KEY, 'latest');
    latestCache.set('db-1', 1000);
    latestCache.set('db-2', 9000);

    const pending = new Subject<Entry[]>();
    searchEntriesSpy.and.returnValue(pending.asObservable());

    databases$.next([
      makeDb('db-1', 'Alpha', ContentType.Image, 1),
      makeDb('db-2', 'Zeta', ContentType.Image, 1),
    ]);

    createComponent();
    expect(cardTitles()).toEqual(['Zeta', 'Alpha']);
    pending.complete();
  });

  it('restores valid sort mode from localStorage and falls back to name on invalid value', () => {
    localStorage.setItem(OVERVIEW_SORT_STORAGE_KEY, 'type');
    databases$.next([
      makeDb('db1', 'Alpha', ContentType.Image),
      makeDb('db2', 'Beta', ContentType.Video),
    ]);
    createComponent();
    expect(component.sortMode).toBe('type');
    const restoredSelect = fixture.nativeElement.querySelector(
      'select.sort-select',
    ) as HTMLSelectElement;
    expect(restoredSelect.value).toBe('type');

    fixture.destroy();
    localStorage.setItem(OVERVIEW_SORT_STORAGE_KEY, 'invalid-mode');
    createComponent();
    expect(component.sortMode).toBe('name');
  });

  it('skips setting preview URL when latest entry has preview_filesize === 0 while keeping latest timestamp', () => {
    localStorage.setItem(OVERVIEW_SORT_STORAGE_KEY, 'latest');
    searchEntriesSpy.and.callFake((dbId: string): Observable<Entry[]> => {
      if (dbId === 'db-no-prev') return of([makeEntry(1, 9000, 0)]);
      if (dbId === 'db-with-prev') return of([makeEntry(2, 3000, 512)]);
      return of([]);
    });

    databases$.next([
      makeDb('db-with-prev', 'With Preview', ContentType.Image, 1),
      makeDb('db-no-prev', 'No Preview', ContentType.File, 1),
    ]);

    createComponent();

    expect(component.dbPreviews['db-no-prev']).toBeUndefined();
    expect(component.dbPreviews['db-with-prev']).toBe('/api/database/db-with-prev/entry/2/preview');
    expect(cardTitles()).toEqual(['No Preview', 'With Preview']);
  });

  it('clears preview state when can_view is revoked and reloads when re-granted', () => {
    searchEntriesSpy.and.returnValue(of([makeEntry(1, 5000, 512)]));
    databases$.next([makeDb('db-1', 'Alpha', ContentType.Image, 1)]);

    createComponent();
    expect(component.dbPreviews['db-1']).toBe('/api/database/db-1/entry/1/preview');
    expect(searchEntriesSpy).toHaveBeenCalledTimes(1);

    hasDatabasePermissionSpy.and.returnValue(false);
    currentUser$.next({ ...defaultUser, permissions: [] });
    fixture.detectChanges();
    expect(component.dbPreviews['db-1']).toBeUndefined();

    hasDatabasePermissionSpy.and.returnValue(true);
    currentUser$.next({ ...defaultUser, permissions: [] });
    fixture.detectChanges();
    expect(searchEntriesSpy).toHaveBeenCalledTimes(2);
    expect(component.dbPreviews['db-1']).toBe('/api/database/db-1/entry/1/preview');
  });
});
