import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of } from 'rxjs';
import { ContentType, Database, DatabaseSync } from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { SyncService } from '../../../core/services/sync.service';
import { DatabaseSyncsSectionComponent } from './database-syncs-section.component';

describe('DatabaseSyncsSectionComponent', () => {
  let fixture: ComponentFixture<DatabaseSyncsSectionComponent>;
  let component: DatabaseSyncsSectionComponent;
  let syncSpy: jasmine.SpyObj<SyncService>;
  let modalSpy: jasmine.SpyObj<ModalService>;
  let notifSpy: jasmine.SpyObj<NotificationService>;

  const db: Database = {
    id: 'db1',
    name: 'EdgeDB',
    content_type: ContentType.Image,
    n_max_queued: 0,
    config: {},
    housekeeping: { interval: '0', disk_space: '0', max_age: '0' },
    custom_fields: [],
  };

  const sampleSync: DatabaseSync = {
    id: 'sync1',
    database_id: 'db1',
    name: 'Central',
    remote_url: 'https://central.internal',
    remote_database_id: '01CENTRAL00000000000000001',
    api_key_hint: 'srv_...1234',
    filter: null,
    static_fields: { site: 'plant-1' },
    enabled: true,
    sync_cursor_id: 10,
    pending_count: 3,
    in_progress_count: 0,
    synced_count: 10,
    failed_count: 0,
    last_error: '',
    last_error_at: null,
    last_synced_at: 2000,
    created_at: 1000,
    updated_at: 2000,
  };

  beforeEach(async () => {
    syncSpy = jasmine.createSpyObj<SyncService>('SyncService', [
      'listSyncs',
      'updateSync',
      'deleteSync',
      'testSync',
    ]);
    syncSpy.listSyncs.and.returnValue(of([sampleSync]));

    modalSpy = jasmine.createSpyObj<ModalService>('ModalService', ['open', 'confirm']);
    notifSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'showSuccess',
      'showError',
    ]);

    await TestBed.configureTestingModule({
      imports: [DatabaseSyncsSectionComponent],
      providers: [
        { provide: SyncService, useValue: syncSpy },
        { provide: ModalService, useValue: modalSpy },
        { provide: NotificationService, useValue: notifSpy },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(DatabaseSyncsSectionComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('database', db);
    fixture.componentRef.setInput('syncEnabled', true);
    fixture.detectChanges();
  });

  it('loads sync targets, displays test diagnostics, and deletes safely', () => {
    expect(syncSpy.listSyncs).toHaveBeenCalledWith('db1');
    expect(component.syncRules().length).toBe(1);

    syncSpy.testSync.and.returnValue(
      of({
        success: true,
        latency_ms: 40,
        remote_database_name: 'CentralDB',
        remote_version: '2.5.0',
        can_create: true,
        content_type_match: true,
        warnings: [
          'static_fields site not on Central',
          'Target MediaHub major version (2.5.0) differs from this instance (3.4.0); API incompatibilities may occur.',
        ],
        error: '',
      }),
    );
    component.onTestConnection(sampleSync);
    fixture.detectChanges();
    expect(component.testResults()['sync1'].remote_database_name).toBe('CentralDB');
    expect(component.testResults()['sync1'].remote_version).toBe('2.5.0');
    expect(fixture.nativeElement.textContent).toContain('Version: 2.5.0');
    expect(fixture.nativeElement.textContent).toContain(
      'Target MediaHub major version (2.5.0) differs',
    );

    modalSpy.confirm.and.returnValue(of(true));
    syncSpy.deleteSync.and.returnValue(of({ message: 'deleted' }));
    component.onDeleteSync(sampleSync);
    expect(syncSpy.deleteSync).toHaveBeenCalledWith('db1', 'sync1');
    expect(component.syncRules().length).toBe(0);
  });

  it('reloads sync rules only when the queue modal emits true', () => {
    syncSpy.listSyncs.calls.reset();
    modalSpy.open.and.returnValue(of(null));
    component.openQueueModal(sampleSync);
    expect(syncSpy.listSyncs).not.toHaveBeenCalled();

    modalSpy.open.and.returnValue(of(true));
    component.openQueueModal(sampleSync);
    expect(syncSpy.listSyncs).toHaveBeenCalledTimes(1);
  });
});
