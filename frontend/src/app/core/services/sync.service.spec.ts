import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { SyncService } from './sync.service';
import { NotificationService } from './notification.service';
import { DatabaseSync } from '../models';

describe('SyncService', () => {
  let service: SyncService;
  let httpMock: HttpTestingController;
  let notificationSpy: jasmine.SpyObj<NotificationService>;

  const sampleSync: DatabaseSync = {
    id: 'sync1',
    database_id: 'db1',
    name: 'Central Archive',
    remote_url: 'https://central.internal',
    remote_database_id: '01CENTRAL00000000000000001',
    api_key_hint: 'srv_...1234',
    filter: null,
    static_fields: { site: 'plant-1' },
    enabled: true,
    sync_cursor_id: 10,
    pending_count: 2,
    in_progress_count: 0,
    synced_count: 10,
    failed_count: 1,
    last_error: '',
    last_error_at: null,
    last_synced_at: 2000,
    created_at: 1000,
    updated_at: 2000,
  };

  beforeEach(() => {
    notificationSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'showSuccess',
      'showError',
    ]);

    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        SyncService,
        { provide: NotificationService, useValue: notificationSpy },
      ],
    });

    service = TestBed.inject(SyncService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('calls sync CRUD, test, backfill, and entries endpoints with query parameters', () => {
    service.listSyncs('db1').subscribe((rows) => {
      expect(rows.length).toBe(1);
    });
    httpMock.expectOne('/api/database/db1/syncs').flush([sampleSync]);

    service
      .createSync('db1', {
        name: 'Central Archive',
        remote_url: 'https://central.internal',
        remote_database_id: '01CENTRAL00000000000000001',
        api_key: 'srv_secret',
        backfill: true,
      })
      .subscribe();
    const createReq = httpMock.expectOne('/api/database/db1/sync');
    expect(createReq.request.method).toBe('POST');
    createReq.flush({ ...sampleSync, sync_cursor_id: 0 });
    expect(notificationSpy.showSuccess).toHaveBeenCalledWith(
      "Sync target 'Central Archive' created. Background backfill started.",
    );

    service.backfillSync('db1', 'sync1', { idstart: 10, retry_failed: true }).subscribe();
    const bfReq = httpMock.expectOne(
      (req) =>
        req.url === '/api/database/db1/sync/sync1/backfill' &&
        req.params.get('idstart') === '10' &&
        req.params.get('retry_failed') === 'true' &&
        !req.params.has('limit'),
    );
    expect(bfReq.request.method).toBe('POST');
    bfReq.flush({
      sync_id: 'sync1',
      sync_cursor_id: 9,
      retried_failed_count: 2,
      message: 'Scheduled background backfill from sync cursor #9.',
    });

    service.listSyncEntries('db1', 'sync1', { status: 'failed', limit: 50, offset: 0 }).subscribe();
    const entriesReq = httpMock.expectOne(
      (req) =>
        req.url === '/api/database/db1/sync/sync1/entries' &&
        req.params.get('status') === 'failed' &&
        req.params.get('limit') === '50' &&
        req.params.get('offset') === '0',
    );
    expect(entriesReq.request.method).toBe('GET');
    entriesReq.flush([]);
  });

  it('supports getSync, createSync toast variants, updateSync, testSync, deleteSync, and silent errors', () => {
    service.getSync('db1', 'sync1').subscribe((rule) => {
      expect(rule.id).toBe('sync1');
    });
    const getReq = httpMock.expectOne('/api/database/db1/sync/sync1');
    expect(getReq.request.method).toBe('GET');
    getReq.flush(sampleSync);

    service
      .createSync('db1', {
        name: 'Disabled Backfill',
        remote_url: 'https://central.internal',
        remote_database_id: '01CENTRAL00000000000000001',
        api_key: 'srv_secret',
        enabled: false,
        backfill: true,
      })
      .subscribe();
    httpMock.expectOne('/api/database/db1/sync').flush({
      ...sampleSync,
      name: 'Disabled Backfill',
      enabled: false,
    });
    expect(notificationSpy.showSuccess).toHaveBeenCalledWith(
      "Sync target 'Disabled Backfill' created (backfill scheduled once enabled).",
    );

    service
      .createSync('db1', {
        name: 'Forward Only',
        remote_url: 'https://central.internal',
        remote_database_id: '01CENTRAL00000000000000001',
        api_key: 'srv_secret',
        backfill: false,
      })
      .subscribe();
    httpMock
      .expectOne('/api/database/db1/sync')
      .flush({ ...sampleSync, name: 'Forward Only', enabled: true });
    expect(notificationSpy.showSuccess).toHaveBeenCalledWith("Sync target 'Forward Only' created.");

    service.updateSync('db1', 'sync1', { enabled: false, filter: null }).subscribe();
    const patchReq = httpMock.expectOne('/api/database/db1/sync/sync1');
    expect(patchReq.request.method).toBe('PATCH');
    expect(patchReq.request.body).toEqual({ enabled: false, filter: null });
    patchReq.flush({ ...sampleSync, enabled: false });
    expect(notificationSpy.showSuccess).toHaveBeenCalledWith(
      "Sync target 'Central Archive' updated.",
    );

    service.testSync('db1', 'sync1').subscribe((res) => {
      expect(res.success).toBeTrue();
    });
    const testReq = httpMock.expectOne('/api/database/db1/sync/sync1/test');
    expect(testReq.request.method).toBe('POST');
    testReq.flush({
      success: true,
      latency_ms: 14,
      remote_database_name: 'Central',
      can_create: true,
      content_type_match: true,
      warnings: [],
      error: '',
    });

    service.deleteSync('db1', 'sync1').subscribe();
    const delReq = httpMock.expectOne('/api/database/db1/sync/sync1');
    expect(delReq.request.method).toBe('DELETE');
    delReq.flush({ message: 'deleted' });
    expect(notificationSpy.showSuccess).toHaveBeenCalledWith('Sync target deleted.');

    service
      .createSync(
        'db1',
        {
          name: 'Bad',
          remote_url: 'http://bad',
          remote_database_id: '01CENTRAL00000000000000001',
          api_key: 'srv_secret',
        },
        { silent: true },
      )
      .subscribe({ error: () => {} });
    httpMock
      .expectOne('/api/database/db1/sync')
      .flush({ error: 'blocked' }, { status: 400, statusText: 'Bad Request' });
    expect(notificationSpy.showError).not.toHaveBeenCalled();
  });
});
