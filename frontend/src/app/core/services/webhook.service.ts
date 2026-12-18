import { Injectable, inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { Observable } from 'rxjs';
import { tap } from 'rxjs/operators';
import {
  DatabaseWebhook,
  WebhookCreatePayload,
  WebhookPatchPayload,
  WebhookTestResult,
} from '../models';
import { NotificationService } from './notification.service';
import { ApiRequestOptions, catchApiError } from '../../shared/utils/http-error';

@Injectable({
  providedIn: 'root',
})
export class WebhookService {
  private readonly http = inject(HttpClient);
  private readonly notificationService = inject(NotificationService);
  private readonly apiUrl = '/api';

  listWebhooks(dbId: string): Observable<DatabaseWebhook[]> {
    return this.http
      .get<DatabaseWebhook[]>(`${this.apiUrl}/database/${dbId}/webhooks`)
      .pipe(catchApiError(this.notificationService, { notFoundResource: 'Database' }));
  }

  getWebhook(dbId: string, webhookId: string): Observable<DatabaseWebhook> {
    return this.http
      .get<DatabaseWebhook>(`${this.apiUrl}/database/${dbId}/webhook/${webhookId}`)
      .pipe(catchApiError(this.notificationService, { notFoundResource: 'Webhook' }));
  }

  createWebhook(
    dbId: string,
    payload: WebhookCreatePayload,
    options?: ApiRequestOptions,
  ): Observable<DatabaseWebhook> {
    return this.http.post<DatabaseWebhook>(`${this.apiUrl}/database/${dbId}/webhook`, payload).pipe(
      tap((wh) => {
        this.notificationService.showSuccess(`Webhook '${wh.name}' created.`);
      }),
      catchApiError(this.notificationService, {
        notFoundResource: 'Database',
        silent: options?.silent,
      }),
    );
  }

  updateWebhook(
    dbId: string,
    webhookId: string,
    payload: WebhookPatchPayload,
    options?: ApiRequestOptions,
  ): Observable<DatabaseWebhook> {
    return this.http
      .patch<DatabaseWebhook>(`${this.apiUrl}/database/${dbId}/webhook/${webhookId}`, payload)
      .pipe(
        tap((wh) => {
          this.notificationService.showSuccess(`Webhook '${wh.name}' updated.`);
        }),
        catchApiError(this.notificationService, {
          notFoundResource: 'Webhook',
          silent: options?.silent,
        }),
      );
  }

  deleteWebhook(dbId: string, webhookId: string): Observable<{ message: string }> {
    return this.http
      .delete<{ message: string }>(`${this.apiUrl}/database/${dbId}/webhook/${webhookId}`)
      .pipe(
        tap(() => {
          this.notificationService.showSuccess('Webhook deleted.');
        }),
        catchApiError(this.notificationService, { notFoundResource: 'Webhook' }),
      );
  }

  testWebhook(dbId: string, webhookId: string): Observable<WebhookTestResult> {
    return this.http
      .post<WebhookTestResult>(`${this.apiUrl}/database/${dbId}/webhook/${webhookId}/test`, null)
      .pipe(catchApiError(this.notificationService, { notFoundResource: 'Webhook' }));
  }
}
