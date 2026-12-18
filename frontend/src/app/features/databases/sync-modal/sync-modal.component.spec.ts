import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Subject, of } from 'rxjs';
import { ContentType, Database, DatabaseSync } from '../../../core/models';
import { ModalEvent, ModalService } from '../../../core/services/modal.service';
import { SyncService } from '../../../core/services/sync.service';
import { SyncModalComponent } from './sync-modal.component';

describe('SyncModalComponent', () => {
  let fixture: ComponentFixture<SyncModalComponent>;
  let component: SyncModalComponent;
  let modalEvents$: Subject<ModalEvent>;
  let modalSpy: jasmine.SpyObj<ModalService>;
  let syncSpy: jasmine.SpyObj<SyncService>;

  const db: Database = {
    id: '01HGFB9Z5W7ABCDEFGHJKMNPQR',
    name: 'EdgeCam',
    content_type: ContentType.Image,
    n_max_queued: 0,
    config: { create_preview: true, auto_conversion: '' },
    housekeeping: { interval: '0', disk_space: '0', max_age: '0' },
    custom_fields: [{ id: 1, name: 'anomaly', type: 'BOOLEAN' }],
  };

  beforeEach(async () => {
    modalEvents$ = new Subject<ModalEvent>();
    modalSpy = jasmine.createSpyObj<ModalService>('ModalService', [
      'getModalEvents',
      'registerCloseGuard',
      'unregisterCloseGuard',
      'close',
      'isTopmostOpen',
      'getLayerIndex',
      'hasOpenModals',
      'release',
      'abandon',
    ]);
    modalSpy.getModalEvents.and.returnValue(modalEvents$.asObservable());
    modalSpy.getLayerIndex.and.returnValue(0);

    syncSpy = jasmine.createSpyObj<SyncService>('SyncService', ['createSync', 'updateSync']);

    await TestBed.configureTestingModule({
      imports: [SyncModalComponent],
      providers: [
        { provide: ModalService, useValue: modalSpy },
        { provide: SyncService, useValue: syncSpy },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(SyncModalComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('creates a sync rule with typed static_fields and rejects reserved keys', () => {
    syncSpy.createSync.and.returnValue(of({} as DatabaseSync));
    modalEvents$.next({ id: 'syncModal', action: 'open', data: { database: db } });
    fixture.detectChanges();

    component.syncForm.patchValue({
      name: 'Central Archive',
      remote_url: 'https://central.internal',
      remote_database_id: '01HGFB9Z5W7ABCDEFGHJKMNPQS',
      api_key: 'srv_secret',
      backfill: true,
    });
    component.staticFieldsEditor()?.addRow('filename', 'TEXT', 'bad');
    component.onSubmit();
    expect(syncSpy.createSync).not.toHaveBeenCalled();

    component.staticFieldsEditor()?.removeRow(0);
    component.staticFieldsEditor()?.addRow('site', 'TEXT', 'plant-2');
    component.staticFieldsEditor()?.addRow('priority', 'INTEGER', '3');
    component.onSubmit();

    expect(syncSpy.createSync).toHaveBeenCalledWith(
      db.id,
      jasmine.objectContaining({
        name: 'Central Archive',
        remote_url: 'https://central.internal',
        remote_database_id: '01HGFB9Z5W7ABCDEFGHJKMNPQS',
        api_key: 'srv_secret',
        static_fields: { site: 'plant-2', priority: 3 },
        backfill: true,
      }),
      { silent: true },
    );
    expect(modalSpy.close).toHaveBeenCalledWith('syncModal', true);
  });

  it('keeps remote_url and remote_database_id immutable, re-enables them on close, and registers a close guard', () => {
    syncSpy.updateSync.and.returnValue(of({} as DatabaseSync));
    const existing: DatabaseSync = {
      id: 'sync1',
      database_id: db.id,
      name: 'Central',
      remote_url: 'https://central.internal',
      remote_database_id: '01HGFB9Z5W7ABCDEFGHJKMNPQS',
      api_key_hint: 'srv_...1234',
      filter: null,
      static_fields: { site: 'plant-1' },
      enabled: true,
      sync_cursor_id: 1,
      pending_count: 0,
      in_progress_count: 0,
      synced_count: 1,
      failed_count: 0,
      last_error: '',
      last_error_at: null,
      last_synced_at: null,
      created_at: 1000,
      updated_at: 1000,
    };

    modalEvents$.next({
      id: 'syncModal',
      action: 'open',
      data: { database: db, syncRule: existing },
    });
    fixture.detectChanges();

    expect(component.syncForm.controls.remote_url.disabled).toBeTrue();
    expect(component.syncForm.controls.remote_database_id.disabled).toBeTrue();
    expect(component.staticFieldsEditor()?.getStaticFields()).toEqual({ site: 'plant-1' });

    const closeGuard = modalSpy.registerCloseGuard.calls.mostRecent().args[1];
    expect(closeGuard()).toBeTrue();
    component.isSubmitting.set(true);
    expect(closeGuard()).toBeFalse();
    component.isSubmitting.set(false);

    component.syncForm.patchValue({ name: 'Central Renamed', enabled: false });
    component.onSubmit();

    const patchArg = syncSpy.updateSync.calls.mostRecent().args[2] as Record<string, unknown>;
    expect(patchArg['remote_url']).toBeUndefined();
    expect(patchArg['remote_database_id']).toBeUndefined();
    expect(patchArg['api_key']).toBeUndefined();
    expect(patchArg['name']).toBe('Central Renamed');
    expect(patchArg['enabled']).toBeFalse();

    modalEvents$.next({ id: 'syncModal', action: 'close' });
    expect(component.syncForm.controls.remote_url.enabled).toBeTrue();
    expect(component.syncForm.controls.remote_database_id.enabled).toBeTrue();
  });
});
