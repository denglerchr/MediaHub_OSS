import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Subject, of, throwError } from 'rxjs';
import { ContentType, Database, DatabaseWebhook } from '../../../core/models';
import { ModalEvent, ModalService } from '../../../core/services/modal.service';
import { WebhookService } from '../../../core/services/webhook.service';
import { WebhookModalComponent } from './webhook-modal.component';

describe('WebhookModalComponent', () => {
  let fixture: ComponentFixture<WebhookModalComponent>;
  let component: WebhookModalComponent;
  let modalEvents$: Subject<ModalEvent>;
  let modalSpy: jasmine.SpyObj<ModalService>;
  let webhookSpy: jasmine.SpyObj<WebhookService>;

  const db: Database = {
    id: '01HGFB9Z5W7ABCDEFGHJKMNPQR',
    name: 'Inspections',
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

    webhookSpy = jasmine.createSpyObj<WebhookService>('WebhookService', [
      'createWebhook',
      'updateWebhook',
    ]);

    await TestBed.configureTestingModule({
      imports: [WebhookModalComponent],
      providers: [
        { provide: ModalService, useValue: modalSpy },
        { provide: WebhookService, useValue: webhookSpy },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(WebhookModalComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  it('creates a webhook with valid inputs and closes modal on success', () => {
    webhookSpy.createWebhook.and.returnValue(of({} as DatabaseWebhook));
    modalEvents$.next({ id: 'webhookModal', action: 'open', data: { database: db } });
    fixture.detectChanges();

    component.webhookForm.patchValue({
      name: 'Alert Hook',
      url: 'https://hooks.internal/notify',
    });
    component.addHeaderRow('X-Hook-Token', 'secret');
    component.onSubmit();

    expect(webhookSpy.createWebhook).toHaveBeenCalledWith(
      db.id,
      jasmine.objectContaining({
        name: 'Alert Hook',
        url: 'https://hooks.internal/notify',
        events: ['entry.ready'],
        headers: { 'X-Hook-Token': 'secret' },
        filter: null,
        enabled: true,
      }),
      { silent: true },
    );
    expect(modalSpy.close).toHaveBeenCalledWith('webhookModal', true);
  });

  it('blocks submission when a reserved header is entered and surfaces server errors inline', () => {
    modalEvents$.next({ id: 'webhookModal', action: 'open', data: { database: db } });
    fixture.detectChanges();

    component.webhookForm.patchValue({ name: 'H1', url: 'https://hooks.internal/h' });
    component.addHeaderRow('webhook-id', 'bad');
    component.onSubmit();
    expect(webhookSpy.createWebhook).not.toHaveBeenCalled();

    component.removeHeaderRow(0);
    webhookSpy.createWebhook.and.returnValue(throwError(() => new Error('Host blocked')));
    component.onSubmit();
    expect(component.serverError()).toContain('Host blocked');

    const closeGuard = modalSpy.registerCloseGuard.calls.mostRecent().args[1];
    expect(closeGuard()).toBeTrue();
    component.isSubmitting.set(true);
    expect(closeGuard()).toBeFalse();
  });
});
