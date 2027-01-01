import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of } from 'rxjs';
import { DatabaseSharesSectionComponent, ShareLinksSummary } from './database-shares-section.component';
import { ShareLinkService } from '../../../core/services/share-link.service';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { Database, DatabaseShareLink, createDefaultDatabaseConfig } from '../../../core/models';

describe('DatabaseSharesSectionComponent', () => {
  let fixture: ComponentFixture<DatabaseSharesSectionComponent>;
  let component: DatabaseSharesSectionComponent;
  let shareServiceSpy: jasmine.SpyObj<ShareLinkService>;
  let modalSpy: jasmine.SpyObj<ModalService>;
  let notificationSpy: jasmine.SpyObj<NotificationService>;

  const db = {
    id: 'db1',
    name: 'Bird Cam',
    n_max_queued: 0,
    config: createDefaultDatabaseConfig(),
    housekeeping: { interval: '0', disk_space: '0', max_age: '0' },
    custom_fields: [],
  } as unknown as Database;

  const now = Date.now();
  const links: DatabaseShareLink[] = [
    {
      id: 'active1',
      database_id: 'db1',
      name: 'Active Link',
      token: 'shr_' + '1'.repeat(64),
      created_at: now - 1000,
      expires_at: now + 30 * 24 * 60 * 60 * 1000,
      last_used_at: now - 500,
    },
    {
      id: 'expiring1',
      database_id: 'db1',
      name: 'Expiring Link',
      token: 'shr_' + '2'.repeat(64),
      created_at: now - 1000,
      expires_at: now + 2 * 24 * 60 * 60 * 1000,
      last_used_at: null,
    },
    {
      id: 'expired1',
      database_id: 'db1',
      name: 'Expired Link',
      token: 'shr_' + '3'.repeat(64),
      created_at: now - 10_000,
      expires_at: now - 1000,
      last_used_at: null,
    },
  ];

  beforeEach(async () => {
    shareServiceSpy = jasmine.createSpyObj<ShareLinkService>('ShareLinkService', [
      'listShareLinks',
      'deleteShareLink',
      'buildShareUrl',
    ]);
    shareServiceSpy.listShareLinks.and.returnValue(of(links));
    shareServiceSpy.deleteShareLink.and.returnValue(of({ message: 'deleted' }));
    shareServiceSpy.buildShareUrl.and.callFake(
      (dbId, token) => `https://example.test/share/${dbId}#token=${token}`,
    );

    modalSpy = jasmine.createSpyObj<ModalService>('ModalService', ['open', 'confirm']);
    modalSpy.confirm.and.returnValue(of(true));

    notificationSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'showSuccess',
      'showError',
    ]);

    await TestBed.configureTestingModule({
      imports: [DatabaseSharesSectionComponent],
      providers: [
        { provide: ShareLinkService, useValue: shareServiceSpy },
        { provide: ModalService, useValue: modalSpy },
        { provide: NotificationService, useValue: notificationSpy },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(DatabaseSharesSectionComponent);
    component = fixture.componentInstance;
  });

  it('loads share links, classifies status badges, and emits summary counts', () => {
    let emitted: ShareLinksSummary | undefined;
    component.summaryChange.subscribe((s) => (emitted = s));

    fixture.componentRef.setInput('database', db);
    fixture.detectChanges();

    expect(shareServiceSpy.listShareLinks).toHaveBeenCalledWith('db1');
    const statuses = component.rows().map((r) => r.status);
    expect(statuses).toEqual(['active', 'expiring', 'expired']);
    expect(emitted).toEqual({ total: 3, active: 2, expired: 1 });
  });

  it('revokes a share link after confirmation and removes it from the list', () => {
    fixture.componentRef.setInput('database', db);
    fixture.detectChanges();

    component.onRevokeShareLink(links[0]);
    expect(modalSpy.confirm).toHaveBeenCalled();
    expect(shareServiceSpy.deleteShareLink).toHaveBeenCalledWith('db1', 'active1');
    expect(component.shareLinks().map((l) => l.id)).toEqual(['expiring1', 'expired1']);
  });
});
