import { Injectable, inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { Observable } from 'rxjs';
import { tap } from 'rxjs/operators';
import {
  DatabaseShareLink,
  ShareLinkCreatePayload,
  ShareLinkPatchPayload,
} from '../models';
import { NotificationService } from './notification.service';
import { ApiRequestOptions, catchApiError } from '../../shared/utils/http-error';

@Injectable({
  providedIn: 'root',
})
export class ShareLinkService {
  private readonly http = inject(HttpClient);
  private readonly notificationService = inject(NotificationService);
  private readonly apiUrl = '/api';

  listShareLinks(dbId: string): Observable<DatabaseShareLink[]> {
    return this.http
      .get<DatabaseShareLink[]>(`${this.apiUrl}/database/${dbId}/shares`)
      .pipe(catchApiError(this.notificationService, { notFoundResource: 'Database' }));
  }

  createShareLink(
    dbId: string,
    payload: ShareLinkCreatePayload,
    options?: ApiRequestOptions,
  ): Observable<DatabaseShareLink> {
    return this.http
      .post<DatabaseShareLink>(`${this.apiUrl}/database/${dbId}/share`, payload)
      .pipe(
        tap((link) => {
          this.notificationService.showSuccess(`Share link '${link.name}' created.`);
        }),
        catchApiError(this.notificationService, {
          notFoundResource: 'Database',
          silent: options?.silent,
        }),
      );
  }

  updateShareLink(
    dbId: string,
    shareId: string,
    payload: ShareLinkPatchPayload,
    options?: ApiRequestOptions,
  ): Observable<DatabaseShareLink> {
    return this.http
      .patch<DatabaseShareLink>(`${this.apiUrl}/database/${dbId}/share/${shareId}`, payload)
      .pipe(
        tap((link) => {
          this.notificationService.showSuccess(`Share link '${link.name}' updated.`);
        }),
        catchApiError(this.notificationService, {
          notFoundResource: 'Share link',
          silent: options?.silent,
        }),
      );
  }

  deleteShareLink(dbId: string, shareId: string): Observable<{ message: string }> {
    return this.http
      .delete<{ message: string }>(`${this.apiUrl}/database/${dbId}/share/${shareId}`)
      .pipe(
        tap(() => {
          this.notificationService.showSuccess('Share link revoked.');
        }),
        catchApiError(this.notificationService, { notFoundResource: 'Share link' }),
      );
  }

  buildShareUrl(dbId: string, token: string): string {
    const relative = `share/${encodeURIComponent(dbId)}#token=${encodeURIComponent(token)}`;
    const base = typeof document !== 'undefined' ? document.baseURI : window.location.origin + '/';
    return new URL(relative, base).toString();
  }
}
