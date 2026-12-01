import { TestBed } from '@angular/core/testing';
import { HttpClientTestingModule, HttpTestingController } from '@angular/common/http/testing';
import { Router } from '@angular/router';
import { Subject } from 'rxjs';
import { DatabaseService } from './database.service';
import { NotificationService } from './notification.service';
import { AuthService } from './auth.service';
import { ContentType, Database } from '../models';

describe('DatabaseService', () => {
  let service: DatabaseService;
  let httpMock: HttpTestingController;
  let sessionCleared$: Subject<void>;
  let notificationSpy: jasmine.SpyObj<NotificationService>;
  let routerSpy: jasmine.SpyObj<Router>;

  const makeDb = (id: string, name: string): Database => ({
    id,
    name,
    content_type: ContentType.Image,
    n_max_queued: 10,
    config: { create_preview: true, auto_conversion: '' },
    housekeeping: {
      interval: '24h',
      disk_space: '',
      max_age: '',
    },
    custom_fields: [],
  });

  beforeEach(() => {
    sessionCleared$ = new Subject<void>();
    notificationSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'showError',
      'showSuccess',
      'showInfo',
      'showGlobalError',
      'clearGlobalError',
    ]);
    routerSpy = jasmine.createSpyObj<Router>('Router', ['navigate']);

    TestBed.configureTestingModule({
      imports: [HttpClientTestingModule],
      providers: [
        DatabaseService,
        { provide: NotificationService, useValue: notificationSpy },
        { provide: Router, useValue: routerSpy },
        { provide: AuthService, useValue: { sessionCleared$: sessionCleared$.asObservable() } },
      ],
    });

    service = TestBed.inject(DatabaseService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('stores, reads, and clears latest entry created_at timestamps per database', () => {
    expect(service.getLatestEntryCreatedAt('db1')).toBeUndefined();

    service.setLatestEntryCreatedAt('db1', 123456);
    expect(service.getLatestEntryCreatedAt('db1')).toBe(123456);

    service.clearLatestEntryCreatedAt('db1');
    expect(service.getLatestEntryCreatedAt('db1')).toBeUndefined();
  });

  it('clears cached timestamps when AuthService.sessionCleared$ emits', () => {
    service.setLatestEntryCreatedAt('db1', 1000);
    service.setLatestEntryCreatedAt('db2', 2000);

    sessionCleared$.next();

    expect(service.getLatestEntryCreatedAt('db1')).toBeUndefined();
    expect(service.getLatestEntryCreatedAt('db2')).toBeUndefined();
  });

  it('prunes removed database IDs from the timestamp cache when loadDatabases() resolves', () => {
    service.setLatestEntryCreatedAt('db1', 1000);
    service.setLatestEntryCreatedAt('db2', 2000);

    service.loadDatabases().subscribe();
    const req = httpMock.expectOne('/api/databases');
    expect(req.request.method).toBe('GET');
    req.flush([makeDb('db1', 'Alpha')]);

    expect(service.getLatestEntryCreatedAt('db1')).toBe(1000);
    expect(service.getLatestEntryCreatedAt('db2')).toBeUndefined();
  });
});
