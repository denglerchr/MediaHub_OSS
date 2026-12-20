import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Subject, of, throwError } from 'rxjs';
import { createDefaultDatabaseConfig, Database, DatabaseSync } from '../../../core/models';
import { ModalEvent, ModalService } from '../../../core/services/modal.service';
import { SyncService } from '../../../core/services/sync.service';
import { SyncEntriesModalComponent } from './sync-entries-modal.component';

describe('SyncEntriesModalComponent', () => {
  let fixture: ComponentFixture<SyncEntriesModalComponent>;
  let component: SyncEntriesModalComponent;
  let modalEvents$: Subject<ModalEvent>;
  let modalSpy: jasmine.SpyObj<ModalService>;
  let syncSpy: jasmine.SpyObj<SyncService>;

  const db: Database = {
    id: 'db1',
    name: 'EdgeDB',
    n_max_queued: 0,
    config: createDefaultDatabaseConfig(),
    housekeeping: { interval: '0', disk_space: '0', max_age: '0' },
    custom_fields: [],
  };

  const syncRule: DatabaseSync = {
    id: 'sync1',
    database_id: 'db1',
    name: 'Central',
    remote_url: 'https://central.internal',
    remote_database_id: '01CENTRAL00000000000000001',
    api_key_hint: 'srv_...1234',
    filter: null,
    static_fields: {},
    enabled: true,
    sync_cursor_id: 50,
    pending_count: 1,
    in_progress_count: 0,
    synced_count: 0,
    failed_count: 0,
    last_error: '',
    last_error_at: null,
    last_synced_at: null,
    created_at: 1000,
    updated_at: 1000,
  };

  beforeEach(async () => {
    modalEvents$ = new Subject<ModalEvent>();
    modalSpy = jasmine.createSpyObj<ModalService>('ModalService', [
      'getModalEvents',
      'registerCloseGuard',
      'unregisterCloseGuard',
      'emitResult',
      'close',
      'isTopmostOpen',
      'getLayerIndex',
      'hasOpenModals',
      'release',
      'abandon',
    ]);
    modalSpy.getModalEvents.and.returnValue(modalEvents$.asObservable());
    modalSpy.getLayerIndex.and.returnValue(0);

    syncSpy = jasmine.createSpyObj<SyncService>('SyncService', ['listSyncEntries', 'backfillSync']);
    syncSpy.listSyncEntries.and.returnValue(
      of([
        {
          local_entry_id: 42,
          remote_entry_id: null,
          remote_created_at: null,
          status: 'failed',
          attempts: 2,
          next_retry_at: 5000,
          last_error: 'dial timeout',
        },
      ]),
    );
    syncSpy.backfillSync.and.returnValue(
      of({
        sync_id: 'sync1',
        sync_cursor_id: 9,
        retried_failed_count: 1,
        message:
          'Scheduled background backfill from sync cursor #9 and re-queued 1 failed entries.',
      }),
    );

    await TestBed.configureTestingModule({
      imports: [SyncEntriesModalComponent],
      providers: [
        { provide: ModalService, useValue: modalSpy },
        { provide: SyncService, useValue: syncSpy },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(SyncEntriesModalComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('loads sync entries and schedules cursor backfill', () => {
    modalEvents$.next({
      id: 'syncEntriesModal',
      action: 'open',
      data: { database: db, syncRule, syncEnabled: true },
    });
    fixture.detectChanges();

    expect(syncSpy.listSyncEntries).toHaveBeenCalledWith(
      'db1',
      'sync1',
      { status: '', limit: component.pageSize + 1, offset: 0 },
      { silent: true },
    );
    expect(component.entries().length).toBe(1);
    expect(component.hasNextPage()).toBeFalse();

    component.backfillForm.patchValue({ idstart: 10, retry_failed: true });
    component.onRunBackfill();
    fixture.detectChanges();

    expect(syncSpy.backfillSync).toHaveBeenCalledWith(
      'db1',
      'sync1',
      { idstart: 10, retry_failed: true },
      { silent: true },
    );
    expect(component.backfillResult()?.sync_cursor_id).toBe(9);
    expect(component.syncRule()?.sync_cursor_id).toBe(9);
    expect(fixture.nativeElement.textContent).toContain('Cursor: #9');
    expect(component.hasChanges()).toBeTrue();
    expect(modalSpy.emitResult).toHaveBeenCalledWith('syncEntriesModal', true);

    component.onClose();
    expect(modalSpy.close).toHaveBeenCalledWith('syncEntriesModal', true);
  });

  it('detects exact pageSize multiples via limit pageSize + 1 and handles entryTimestamp', () => {
    const fiftyOneRows = Array.from({ length: component.pageSize + 1 }, (_, i) => ({
      local_entry_id: i + 1,
      remote_entry_id: null,
      remote_created_at: null,
      status: 'pending',
      attempts: 0,
      next_retry_at: null,
      last_error: '',
    }));
    syncSpy.listSyncEntries.and.returnValue(of(fiftyOneRows));

    modalEvents$.next({
      id: 'syncEntriesModal',
      action: 'open',
      data: { database: db, syncRule, syncEnabled: true },
    });
    fixture.detectChanges();

    expect(component.entries().length).toBe(component.pageSize);
    expect(component.hasNextPage()).toBeTrue();
    expect(
      component.entryTimestamp({
        local_entry_id: 1,
        remote_entry_id: 10,
        remote_created_at: null,
        status: 'synced',
        attempts: 1,
        next_retry_at: 999,
        last_error: '',
      }),
    ).toBeNull();
  });

  it('omits idstart when cleared (null) instead of passing NaN', () => {
    modalEvents$.next({
      id: 'syncEntriesModal',
      action: 'open',
      data: { database: db, syncRule, syncEnabled: true },
    });
    fixture.detectChanges();

    component.backfillForm.patchValue({ idstart: null, retry_failed: false });
    component.onRunBackfill();

    expect(syncSpy.backfillSync).toHaveBeenCalledWith(
      'db1',
      'sync1',
      { retry_failed: false },
      { silent: true },
    );
  });

  it('shows inline validation error immediately when idstart is dirty and invalid', () => {
    modalEvents$.next({
      id: 'syncEntriesModal',
      action: 'open',
      data: { database: db, syncRule, syncEnabled: true },
    });
    fixture.detectChanges();

    const idCtrl = component.backfillForm.get('idstart');
    idCtrl?.setValue('-1');
    idCtrl?.markAsDirty();
    fixture.detectChanges();

    expect(component.backfillForm.invalid).toBeTrue();
    expect(fixture.nativeElement.textContent).toContain(
      'Min Entry ID must be a non-negative integer.',
    );
  });

  it('clears stale entries and hides pagination when loadEntries fails', () => {
    modalEvents$.next({
      id: 'syncEntriesModal',
      action: 'open',
      data: { database: db, syncRule, syncEnabled: true },
    });
    fixture.detectChanges();

    expect(component.entries().length).toBe(1);

    syncSpy.listSyncEntries.and.returnValue(throwError(() => new Error('network down')));
    component.onStatusFilterChange('failed');
    fixture.detectChanges();

    expect(component.entriesError()).toBe('network down');
    expect(component.entries()).toEqual([]);
    expect(component.hasNextPage()).toBeFalse();
    expect(fixture.nativeElement.querySelector('.entries-table')).toBeNull();
    expect(fixture.nativeElement.querySelector('.pagination-row')).toBeNull();
  });
});
