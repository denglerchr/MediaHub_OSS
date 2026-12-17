import { Injectable } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { Observable } from 'rxjs';
import { tap } from 'rxjs/operators';
import {
  DatabaseSync,
  SyncBackfillOptions,
  SyncBackfillResponse,
  SyncCreatePayload,
  SyncOutEntry,
  SyncOutStatus,
  SyncPatchPayload,
  SyncTestResult,
} from '../models';
import { NotificationService } from './notification.service';
import { catchApiError } from '../../shared/utils/http-error';

export interface SyncRequestOptions {
  silent?: boolean;
}

@Injectable({
  providedIn: 'root',
})
export class SyncService {
  private readonly apiUrl = '/api';

  constructor(
    private http: HttpClient,
    private notificationService: NotificationService,
  ) {}

  listSyncs(dbId: string): Observable<DatabaseSync[]> {
    return this.http
      .get<DatabaseSync[]>(`${this.apiUrl}/database/${dbId}/syncs`)
      .pipe(catchApiError(this.notificationService, { notFoundResource: 'Database' }));
  }

  getSync(dbId: string, syncId: string): Observable<DatabaseSync> {
    return this.http
      .get<DatabaseSync>(`${this.apiUrl}/database/${dbId}/sync/${syncId}`)
      .pipe(catchApiError(this.notificationService, { notFoundResource: 'Sync rule' }));
  }

  createSync(
    dbId: string,
    payload: SyncCreatePayload,
    options?: SyncRequestOptions,
  ): Observable<DatabaseSync> {
    return this.http.post<DatabaseSync>(`${this.apiUrl}/database/${dbId}/sync`, payload).pipe(
      tap((syncRule) => {
        const msg =
          payload.backfill && syncRule.enabled
            ? `Sync target '${syncRule.name}' created. Background backfill started.`
            : payload.backfill
              ? `Sync target '${syncRule.name}' created (backfill scheduled once enabled).`
              : `Sync target '${syncRule.name}' created.`;
        this.notificationService.showSuccess(msg);
      }),
      catchApiError(this.notificationService, {
        notFoundResource: 'Database',
        silent: options?.silent,
      }),
    );
  }

  updateSync(
    dbId: string,
    syncId: string,
    payload: SyncPatchPayload,
    options?: SyncRequestOptions,
  ): Observable<DatabaseSync> {
    return this.http
      .patch<DatabaseSync>(`${this.apiUrl}/database/${dbId}/sync/${syncId}`, payload)
      .pipe(
        tap((syncRule) => {
          this.notificationService.showSuccess(`Sync target '${syncRule.name}' updated.`);
        }),
        catchApiError(this.notificationService, {
          notFoundResource: 'Sync rule',
          silent: options?.silent,
        }),
      );
  }

  deleteSync(dbId: string, syncId: string): Observable<{ message: string }> {
    return this.http
      .delete<{ message: string }>(`${this.apiUrl}/database/${dbId}/sync/${syncId}`)
      .pipe(
        tap(() => {
          this.notificationService.showSuccess('Sync target deleted.');
        }),
        catchApiError(this.notificationService, { notFoundResource: 'Sync rule' }),
      );
  }

  testSync(dbId: string, syncId: string): Observable<SyncTestResult> {
    return this.http
      .post<SyncTestResult>(`${this.apiUrl}/database/${dbId}/sync/${syncId}/test`, null)
      .pipe(catchApiError(this.notificationService, { notFoundResource: 'Sync rule' }));
  }

  backfillSync(
    dbId: string,
    syncId: string,
    options?: SyncBackfillOptions,
    reqOptions?: SyncRequestOptions,
  ): Observable<SyncBackfillResponse> {
    let params = new HttpParams();
    if (options?.idstart !== undefined && options.idstart !== null) {
      params = params.set('idstart', String(options.idstart));
    }
    if (options?.retry_failed !== undefined) {
      params = params.set('retry_failed', String(options.retry_failed));
    }

    return this.http
      .post<SyncBackfillResponse>(`${this.apiUrl}/database/${dbId}/sync/${syncId}/backfill`, null, {
        params,
      })
      .pipe(
        catchApiError(this.notificationService, {
          notFoundResource: 'Sync rule',
          silent: reqOptions?.silent,
        }),
      );
  }

  listSyncEntries(
    dbId: string,
    syncId: string,
    query?: { status?: SyncOutStatus | ''; limit?: number; offset?: number },
    reqOptions?: SyncRequestOptions,
  ): Observable<SyncOutEntry[]> {
    let params = new HttpParams();
    if (query?.status) {
      params = params.set('status', query.status);
    }
    if (query?.limit !== undefined) {
      params = params.set('limit', String(query.limit));
    }
    if (query?.offset !== undefined) {
      params = params.set('offset', String(query.offset));
    }

    return this.http
      .get<SyncOutEntry[]>(`${this.apiUrl}/database/${dbId}/sync/${syncId}/entries`, { params })
      .pipe(
        catchApiError(this.notificationService, {
          notFoundResource: 'Sync rule',
          silent: reqOptions?.silent,
        }),
      );
  }
}
