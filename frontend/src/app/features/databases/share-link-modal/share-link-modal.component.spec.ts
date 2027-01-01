import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Subject, of } from 'rxjs';
import { ShareLinkModalComponent } from './share-link-modal.component';
import { ModalEvent, ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { ShareLinkService } from '../../../core/services/share-link.service';
import {
  Database,
  DatabaseShareLink,
  MAX_SHARE_LINK_LIFETIME_MS,
  createDefaultDatabaseConfig,
} from '../../../core/models';
import { toDatetimeLocal } from '../../../shared/utils/datetime';

describe('ShareLinkModalComponent', () => {
  let fixture: ComponentFixture<ShareLinkModalComponent>;
  let component: ShareLinkModalComponent;
  let modalEvents$: Subject<ModalEvent>;
  let modalSpy: jasmine.SpyObj<ModalService>;
  let shareServiceSpy: jasmine.SpyObj<ShareLinkService>;
  let notificationSpy: jasmine.SpyObj<NotificationService>;

  const db = {
    id: 'db1',
    name: 'Bird Cam',
    n_max_queued: 0,
    config: createDefaultDatabaseConfig(),
    housekeeping: { interval: '0', disk_space: '0', max_age: '0' },
    custom_fields: [],
  } as unknown as Database;

  const createdLink: DatabaseShareLink = {
    id: 's1',
    database_id: 'db1',
    name: 'Family',
    token: 'shr_' + 'c'.repeat(64),
    created_at: Date.now(),
    expires_at: Date.now() + 7 * 24 * 60 * 60 * 1000,
    last_used_at: null,
  };

  beforeEach(async () => {
    modalEvents$ = new Subject<ModalEvent>();
    modalSpy = jasmine.createSpyObj<ModalService>('ModalService', [
      'getModalEvents',
      'registerCloseGuard',
      'unregisterCloseGuard',
      'close',
      'emitResult',
      'isTopmostOpen',
      'getLayerIndex',
      'getStackIndex',
      'hasOpenModals',
      'release',
      'abandon',
    ]);
    modalSpy.getModalEvents.and.returnValue(modalEvents$.asObservable());
    modalSpy.isTopmostOpen.and.returnValue(true);
    modalSpy.getLayerIndex.and.returnValue(1);
    modalSpy.getStackIndex.and.returnValue(0);
    modalSpy.hasOpenModals.and.returnValue(true);

    shareServiceSpy = jasmine.createSpyObj<ShareLinkService>('ShareLinkService', [
      'createShareLink',
      'updateShareLink',
      'buildShareUrl',
    ]);
    shareServiceSpy.createShareLink.and.returnValue(of(createdLink));
    shareServiceSpy.updateShareLink.and.returnValue(of(createdLink));
    shareServiceSpy.buildShareUrl.and.callFake(
      (dbId, token) => `https://example.test/share/${dbId}#token=${token}`,
    );

    notificationSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'showSuccess',
      'showError',
    ]);

    await TestBed.configureTestingModule({
      imports: [ShareLinkModalComponent],
      providers: [
        { provide: ModalService, useValue: modalSpy },
        { provide: ShareLinkService, useValue: shareServiceSpy },
        { provide: NotificationService, useValue: notificationSpy },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(ShareLinkModalComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('rejects expiry dates beyond 1 year', () => {
    modalEvents$.next({ action: 'open', id: 'shareLinkModal', data: { database: db, mode: 'create' } });
    component.shareForm.patchValue({
      name: 'Too Far',
      expires_at: toDatetimeLocal(Date.now() + MAX_SHARE_LINK_LIFETIME_MS + 24 * 60 * 60 * 1000),
    });
    expect(component.shareForm.controls.expires_at.hasError('exceedsMaxLifetime')).toBeTrue();
  });

  it('transitions into reveal view with Link/QR toggle and emits result after creating a share link', () => {
    modalEvents$.next({
      action: 'open',
      id: 'shareLinkModal',
      data: { database: db, mode: 'create' },
    });
    fixture.detectChanges();

    component.shareForm.patchValue({ name: 'Family' });
    component.onSubmit();
    fixture.detectChanges();

    expect(shareServiceSpy.createShareLink).toHaveBeenCalled();
    expect(modalSpy.emitResult).toHaveBeenCalledWith(ShareLinkModalComponent.MODAL_ID, true);
    expect(component.isViewMode()).toBeTrue();
    expect(component.revealTab()).toBe('link');

    component.setRevealTab('qr');
    fixture.detectChanges();
    const svg = fixture.nativeElement.querySelector('svg.qr-svg');
    expect(svg).not.toBeNull();
    expect(component.qrResult().data).not.toBeNull();
  });

  it('opens view mode directly on the QR Code tab', () => {
    modalEvents$.next({
      action: 'open',
      id: 'shareLinkModal',
      data: { database: db, shareLink: createdLink, mode: 'view' },
    });
    fixture.detectChanges();

    expect(component.isViewMode()).toBeTrue();
    expect(component.revealTab()).toBe('qr');
    expect(fixture.nativeElement.querySelector('svg.qr-svg')).not.toBeNull();
  });

  it('skips empty PATCH when editing without changes', () => {
    modalEvents$.next({
      action: 'open',
      id: 'shareLinkModal',
      data: { database: db, shareLink: createdLink, mode: 'edit' },
    });
    fixture.detectChanges();

    component.onSubmit();
    expect(shareServiceSpy.updateShareLink).not.toHaveBeenCalled();
    expect(modalSpy.close).toHaveBeenCalledWith(ShareLinkModalComponent.MODAL_ID, false);
  });

  it('sends only changed fields when updating a share link name', () => {
    modalEvents$.next({
      action: 'open',
      id: 'shareLinkModal',
      data: { database: db, shareLink: createdLink, mode: 'edit' },
    });
    component.shareForm.controls.name.setValue('New Name');
    component.onSubmit();

    expect(shareServiceSpy.updateShareLink).toHaveBeenCalledWith(
      'db1',
      's1',
      { name: 'New Name' },
      { silent: true },
    );
    expect(modalSpy.close).toHaveBeenCalledWith(ShareLinkModalComponent.MODAL_ID, true);
  });
});
