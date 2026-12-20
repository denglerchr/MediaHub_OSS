import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of } from 'rxjs';
import { createDefaultDatabaseConfig, Database, DatabaseWebhook } from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { NotificationService } from '../../../core/services/notification.service';
import { WebhookService } from '../../../core/services/webhook.service';
import { DatabaseWebhooksSectionComponent } from './database-webhooks-section.component';

describe('DatabaseWebhooksSectionComponent', () => {
  let fixture: ComponentFixture<DatabaseWebhooksSectionComponent>;
  let component: DatabaseWebhooksSectionComponent;
  let webhookSpy: jasmine.SpyObj<WebhookService>;
  let modalSpy: jasmine.SpyObj<ModalService>;
  let notifSpy: jasmine.SpyObj<NotificationService>;

  const db: Database = {
    id: 'db1',
    name: 'Images',
    n_max_queued: 0,
    config: createDefaultDatabaseConfig(),
    housekeeping: { interval: '0', disk_space: '0', max_age: '0' },
    custom_fields: [],
  };

  const sampleWebhook: DatabaseWebhook = {
    id: 'wh1',
    database_id: 'db1',
    name: 'Hook 1',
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

  beforeEach(async () => {
    webhookSpy = jasmine.createSpyObj<WebhookService>('WebhookService', [
      'listWebhooks',
      'updateWebhook',
      'deleteWebhook',
      'testWebhook',
    ]);
    webhookSpy.listWebhooks.and.returnValue(of([sampleWebhook]));

    modalSpy = jasmine.createSpyObj<ModalService>('ModalService', ['open', 'confirm']);
    notifSpy = jasmine.createSpyObj<NotificationService>('NotificationService', [
      'showSuccess',
      'showError',
    ]);

    await TestBed.configureTestingModule({
      imports: [DatabaseWebhooksSectionComponent],
      providers: [
        { provide: WebhookService, useValue: webhookSpy },
        { provide: ModalService, useValue: modalSpy },
        { provide: NotificationService, useValue: notifSpy },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(DatabaseWebhooksSectionComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('database', db);
    fixture.componentRef.setInput('webhooksEnabled', true);
    fixture.detectChanges();
  });

  it('loads webhooks on database change and supports test/delete actions', () => {
    expect(webhookSpy.listWebhooks).toHaveBeenCalledWith('db1');
    expect(component.webhooks().length).toBe(1);

    webhookSpy.testWebhook.and.returnValue(
      of({ success: true, status_code: 200, latency_ms: 15, delivery_id: 'd1', error: '' }),
    );
    component.onTestWebhook(sampleWebhook);
    expect(notifSpy.showSuccess).toHaveBeenCalled();

    modalSpy.confirm.and.returnValue(of(true));
    webhookSpy.deleteWebhook.and.returnValue(of({ message: 'deleted' }));
    component.onDeleteWebhook(sampleWebhook);
    expect(webhookSpy.deleteWebhook).toHaveBeenCalledWith('db1', 'wh1');
    expect(component.webhooks().length).toBe(0);
  });

  it('renders No HTTP response and last_error_at on transport errors', () => {
    webhookSpy.listWebhooks.and.returnValue(
      of([
        {
          ...sampleWebhook,
          last_status_code: 0,
          last_error: 'dial tcp: connection refused',
          last_error_at: 2000,
          last_triggered_at: 2000,
        },
      ]),
    );

    component.loadWebhooks();
    fixture.detectChanges();

    const text = fixture.nativeElement.textContent as string;
    expect(text).toContain('No HTTP response');
    expect(text).not.toContain('HTTP 0');
    expect(text).toContain('Active error: dial tcp: connection refused');
  });
});
