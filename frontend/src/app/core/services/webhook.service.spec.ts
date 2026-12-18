import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { WebhookService } from './webhook.service';
import { NotificationService } from './notification.service';
import { DatabaseWebhook } from '../models';

describe('WebhookService', () => {
  let service: WebhookService;
  let httpMock: HttpTestingController;
  let notificationSpy: jasmine.SpyObj<NotificationService>;

  const sampleWebhook: DatabaseWebhook = {
    id: 'wh1',
    database_id: 'db1',
    name: 'Anomaly Hook',
    url: 'https://hooks.internal/a',
    events: ['entry.ready'],
    headers: { 'X-Token': 'abc' },
    filter: null,
    enabled: true,
    last_status_code: 200,
    last_error: '',
    last_error_at: null,
    last_triggered_at: 1000,
    created_at: 1000,
    updated_at: 1000,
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
        WebhookService,
        { provide: NotificationService, useValue: notificationSpy },
      ],
    });

    service = TestBed.inject(WebhookService);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('lists, creates, patches, tests, and deletes webhooks', () => {
    service.listWebhooks('db1').subscribe((list) => {
      expect(list.length).toBe(1);
      expect(list[0].id).toBe('wh1');
    });
    const listReq = httpMock.expectOne('/api/database/db1/webhooks');
    expect(listReq.request.method).toBe('GET');
    listReq.flush([sampleWebhook]);

    service
      .createWebhook('db1', { name: 'Anomaly Hook', url: 'https://hooks.internal/a' })
      .subscribe((created) => {
        expect(created.name).toBe('Anomaly Hook');
      });
    const createReq = httpMock.expectOne('/api/database/db1/webhook');
    expect(createReq.request.method).toBe('POST');
    createReq.flush(sampleWebhook);
    expect(notificationSpy.showSuccess).toHaveBeenCalled();

    service.updateWebhook('db1', 'wh1', { enabled: false, filter: null }).subscribe();
    const patchReq = httpMock.expectOne('/api/database/db1/webhook/wh1');
    expect(patchReq.request.method).toBe('PATCH');
    expect(patchReq.request.body).toEqual({ enabled: false, filter: null });
    patchReq.flush({ ...sampleWebhook, enabled: false });

    service.getWebhook('db1', 'wh1').subscribe((wh) => {
      expect(wh.id).toBe('wh1');
    });
    const getReq = httpMock.expectOne('/api/database/db1/webhook/wh1');
    expect(getReq.request.method).toBe('GET');
    getReq.flush(sampleWebhook);

    service.testWebhook('db1', 'wh1').subscribe((res) => {
      expect(res.success).toBeTrue();
    });
    const testReq = httpMock.expectOne('/api/database/db1/webhook/wh1/test');
    expect(testReq.request.method).toBe('POST');
    testReq.flush({
      success: true,
      status_code: 200,
      latency_ms: 12,
      delivery_id: 'd1',
      error: '',
    });

    service.deleteWebhook('db1', 'wh1').subscribe();
    const delReq = httpMock.expectOne('/api/database/db1/webhook/wh1');
    expect(delReq.request.method).toBe('DELETE');
    delReq.flush({ message: 'deleted' });
  });

  it('suppresses error toast when silent is true', () => {
    service
      .createWebhook('db1', { name: 'X', url: 'http://bad' }, { silent: true })
      .subscribe({ error: () => {} });
    const req = httpMock.expectOne('/api/database/db1/webhook');
    req.flush({ error: 'blocked by policy' }, { status: 400, statusText: 'Bad Request' });
    expect(notificationSpy.showError).not.toHaveBeenCalled();
  });
});
