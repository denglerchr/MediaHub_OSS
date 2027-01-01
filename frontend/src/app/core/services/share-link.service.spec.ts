import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ShareLinkService } from './share-link.service';
import { NotificationService } from './notification.service';
import { DatabaseShareLink } from '../models';

describe('ShareLinkService', () => {
  let service: ShareLinkService;
  let httpMock: HttpTestingController;
  let notificationSpy: jasmine.SpyObj<NotificationService>;

  const sampleLink: DatabaseShareLink = {
    id: 'shr_id_1',
    database_id: 'db_1',
    name: 'Family Album',
    token: 'shr_' + 'a'.repeat(64),
    created_at: 1000,
    expires_at: 2000,
    last_used_at: null,
  };

  beforeEach(() => {
    notificationSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'showSuccess',
      'showError',
      'showGlobalError',
      'showInfo',
    ]);

    TestBed.configureTestingModule({
      providers: [
        ShareLinkService,
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: NotificationService, useValue: notificationSpy },
      ],
    });
    service = TestBed.inject(ShareLinkService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('lists share links for a database', () => {
    let result: DatabaseShareLink[] = [];
    service.listShareLinks('db_1').subscribe((links) => (result = links));

    const req = httpMock.expectOne('/api/database/db_1/shares');
    expect(req.request.method).toBe('GET');
    req.flush([sampleLink]);

    expect(result).toEqual([sampleLink]);
  });

  it('creates a share link and shows a success toast', () => {
    let result: DatabaseShareLink | undefined;
    service
      .createShareLink('db_1', { name: 'Family Album', expires_at: 2000 })
      .subscribe((link) => (result = link));

    const req = httpMock.expectOne('/api/database/db_1/share');
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual({ name: 'Family Album', expires_at: 2000 });
    req.flush(sampleLink);

    expect(result).toEqual(sampleLink);
    expect(notificationSpy.showSuccess).toHaveBeenCalled();
  });

  it('updates a share link via PATCH', () => {
    let result: DatabaseShareLink | undefined;
    service
      .updateShareLink('db_1', 'shr_id_1', { name: 'Updated' })
      .subscribe((link) => (result = link));

    const req = httpMock.expectOne('/api/database/db_1/share/shr_id_1');
    expect(req.request.method).toBe('PATCH');
    expect(req.request.body).toEqual({ name: 'Updated' });
    req.flush({ ...sampleLink, name: 'Updated' });

    expect(result?.name).toBe('Updated');
  });

  it('revokes a share link via DELETE', () => {
    let done = false;
    service.deleteShareLink('db_1', 'shr_id_1').subscribe(() => (done = true));

    const req = httpMock.expectOne('/api/database/db_1/share/shr_id_1');
    expect(req.request.method).toBe('DELETE');
    req.flush({ message: 'deleted' });

    expect(done).toBeTrue();
    expect(notificationSpy.showSuccess).toHaveBeenCalled();
  });

  it('builds share URLs using the fragment (#token=) and URL-encoding', () => {
    const url = service.buildShareUrl('db/1', 'shr_' + 'b'.repeat(64));
    expect(url).toContain('/share/db%2F1#token=shr_' + 'b'.repeat(64));
    expect(url).not.toContain('?token=');
  });
});
