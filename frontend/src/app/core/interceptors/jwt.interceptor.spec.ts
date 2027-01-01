// frontend/src/app/interceptors/jwt.interceptor.spec.ts
// Regression specs for FE-006 (a failing retried request must not log the user out)
// and FE-007 (the logout request must never enter the refresh+retry path).
// Step 8: the interceptor is functional (`jwtInterceptorFn`) and registered through
// provideHttpClient(withInterceptors(...)); the specs exercise that exact wiring.
import { TestBed } from '@angular/core/testing';
import { provideHttpClientTesting, HttpTestingController } from '@angular/common/http/testing';
import {
  provideHttpClient,
  withInterceptors,
  HttpClient,
  HttpContext,
  HttpErrorResponse,
} from '@angular/common/http';
import { of, throwError } from 'rxjs';
import { jwtInterceptorFn } from './jwt.interceptor';
import { SKIP_AUTH_REFRESH } from './http-context.tokens';
import { AuthService } from '../services/auth.service';
import { TokenResponse } from '../models';

describe('JwtInterceptor — FE-006/FE-007 regressions', () => {
  let http: HttpClient;
  let httpMock: HttpTestingController;
  let authSpy: jasmine.SpyObj<AuthService>;
  let capturedError: HttpErrorResponse | null;

  const freshTokens = {
    access_token: 'fresh-access',
    refresh_token: 'fresh-refresh',
  } as TokenResponse;

  beforeEach(() => {
    capturedError = null;
    authSpy = jasmine.createSpyObj<AuthService>('AuthService', [
      'getAccessToken',
      'getShareToken',
      'notifyShareAuthError',
      'getRefreshToken',
      'refreshToken',
      'logout',
    ]);
    authSpy.getAccessToken.and.returnValue('stale-access');
    authSpy.getShareToken.and.returnValue(null);
    authSpy.getRefreshToken.and.returnValue('stored-refresh');
    authSpy.refreshToken.and.returnValue(of(freshTokens));

    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(withInterceptors([jwtInterceptorFn])),
        provideHttpClientTesting(),
        { provide: AuthService, useValue: authSpy },
      ],
    });
    http = TestBed.inject(HttpClient);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    httpMock.verify();
  });

  it('FE-006: a 500 from the *retried* request must NOT call logout(false)', () => {
    http.get('/api/database/db1/entry/999').subscribe({
      error: (err: HttpErrorResponse) => (capturedError = err),
    });

    const first = httpMock.expectOne('/api/database/db1/entry/999');
    expect(first.request.headers.get('Authorization')).toBe('Bearer stale-access');
    first.flush(null, { status: 401, statusText: 'Unauthorized' });

    expect(authSpy.refreshToken).toHaveBeenCalledTimes(1);

    const retried = httpMock.expectOne('/api/database/db1/entry/999');
    expect(retried.request.headers.get('Authorization')).toBe('Bearer fresh-access');
    retried.flush(null, { status: 500, statusText: 'Server Error' });

    expect(authSpy.logout).not.toHaveBeenCalled();
    expect(capturedError?.status).toBe(500);
  });

  it('FE-006: a 404 (or second 401) from the retried request must NOT call logout(false)', () => {
    http.get('/api/database/db1/entry/404').subscribe({
      error: (err: HttpErrorResponse) => (capturedError = err),
    });

    httpMock
      .expectOne('/api/database/db1/entry/404')
      .flush(null, { status: 401, statusText: 'Unauthorized' });

    const retried = httpMock.expectOne('/api/database/db1/entry/404');
    retried.flush(null, { status: 404, statusText: 'Not Found' });

    expect(authSpy.logout).not.toHaveBeenCalled();
    expect(capturedError?.status).toBe(404);
  });

  it('FE-006: a network error (status 0) from the retried request must NOT call logout(false)', () => {
    http.get('/api/database/db1/entry/0').subscribe({
      error: (err: HttpErrorResponse) => (capturedError = err),
    });

    httpMock
      .expectOne('/api/database/db1/entry/0')
      .flush(null, { status: 401, statusText: 'Unauthorized' });

    const retried = httpMock.expectOne('/api/database/db1/entry/0');
    retried.flush(null, { status: 0, statusText: 'Unknown Error' });

    expect(authSpy.logout).not.toHaveBeenCalled();
    expect(capturedError?.status).toBe(0);
  });

  it('FE-006: a failed *refresh* still logs out locally (session is genuinely dead)', () => {
    authSpy.refreshToken.and.returnValue(throwError(() => new Error('No refresh token available')));

    http.get('/api/database/db1/entry/1').subscribe({
      error: (err: HttpErrorResponse) => (capturedError = err),
    });

    httpMock
      .expectOne('/api/database/db1/entry/1')
      .flush(null, { status: 401, statusText: 'Unauthorized' });

    expect(authSpy.logout).toHaveBeenCalledTimes(1);
    expect(authSpy.logout).toHaveBeenCalledWith(false);
  });

  [401, 403].forEach((status) => {
    it(`FE-010: a ${status} from refreshToken() logs out locally`, () => {
      authSpy.refreshToken.and.returnValue(
        throwError(() => new HttpErrorResponse({ status, statusText: 'Auth Error' })),
      );

      http.get('/api/database/db1/entry/dead').subscribe({
        error: (err: HttpErrorResponse) => (capturedError = err),
      });

      httpMock
        .expectOne('/api/database/db1/entry/dead')
        .flush(null, { status: 401, statusText: 'Unauthorized' });

      expect(authSpy.logout).toHaveBeenCalledTimes(1);
      expect(authSpy.logout).toHaveBeenCalledWith(false);
      expect(capturedError?.status).toBe(status);
    });
  });

  [0, 500, 502, 503, 429].forEach((status) => {
    it(`FE-010: a transient ${status} from refreshToken() preserves the session (no logout)`, () => {
      authSpy.refreshToken.and.returnValue(
        throwError(() => new HttpErrorResponse({ status, statusText: 'Transient Error' })),
      );

      http.get('/api/database/db1/entry/transient').subscribe({
        error: (err: HttpErrorResponse) => (capturedError = err),
      });

      httpMock
        .expectOne('/api/database/db1/entry/transient')
        .flush(null, { status: 401, statusText: 'Unauthorized' });

      expect(authSpy.logout).not.toHaveBeenCalled();
      expect(capturedError?.status).toBe(status);
    });
  });

  it('FE-007: a 401 on the logout request must NOT trigger refresh + retry', () => {
    http
      .post(
        '/api/logout',
        { refresh_token: 'stored-refresh' },
        {
          context: new HttpContext().set(SKIP_AUTH_REFRESH, true),
        },
      )
      .subscribe({
        error: (err: HttpErrorResponse) => (capturedError = err),
      });

    const req = httpMock.expectOne('/api/logout');
    expect(req.request.headers.get('Authorization')).toBe('Bearer stale-access');
    req.flush(null, { status: 401, statusText: 'Unauthorized' });

    // No refresh, no local logout, and — crucially — no retried logout call.
    expect(authSpy.refreshToken).not.toHaveBeenCalled();
    expect(authSpy.logout).not.toHaveBeenCalled();
    httpMock.expectNone('/api/logout');
    expect(capturedError?.status).toBe(401);
  });

  it('regression guard: PATCH /api/me (password change) with SKIP_AUTH_REFRESH skips the refresh flow on 401', () => {
    http
      .patch(
        '/api/me',
        { old_password: 'x', new_password: 'y' },
        { context: new HttpContext().set(SKIP_AUTH_REFRESH, true) },
      )
      .subscribe({
        error: (err: HttpErrorResponse) => (capturedError = err),
      });

    httpMock.expectOne('/api/me').flush(null, { status: 401, statusText: 'Unauthorized' });

    expect(authSpy.refreshToken).not.toHaveBeenCalled();
    expect(authSpy.logout).not.toHaveBeenCalled();
    expect(capturedError?.status).toBe(401);
  });

  it('uses share token exclusively and notifies shareAuthError on 401 without refresh/logout', () => {
    const shareToken = 'shr_' + 'a'.repeat(64);
    authSpy.getShareToken.and.returnValue(shareToken);

    http.get('/api/database/db1').subscribe({
      error: (err: HttpErrorResponse) => (capturedError = err),
    });

    const req = httpMock.expectOne('/api/database/db1');
    expect(req.request.headers.get('Authorization')).toBe(`Bearer ${shareToken}`);
    req.flush(null, { status: 401, statusText: 'Unauthorized' });

    expect(authSpy.notifyShareAuthError).toHaveBeenCalledWith(401);
    expect(authSpy.refreshToken).not.toHaveBeenCalled();
    expect(authSpy.logout).not.toHaveBeenCalled();
    expect(capturedError?.status).toBe(401);
  });

  it('notifies shareAuthError on 403 in share mode without calling logout', () => {
    const shareToken = 'shr_' + 'f'.repeat(64);
    authSpy.getShareToken.and.returnValue(shareToken);

    http.get('/api/database/db2').subscribe({
      error: (err: HttpErrorResponse) => (capturedError = err),
    });

    httpMock.expectOne('/api/database/db2').flush(null, { status: 403, statusText: 'Forbidden' });

    expect(authSpy.notifyShareAuthError).toHaveBeenCalledWith(403);
    expect(authSpy.refreshToken).not.toHaveBeenCalled();
    expect(authSpy.logout).not.toHaveBeenCalled();
    expect(capturedError?.status).toBe(403);
  });

  it('does not notify shareAuthError when a newer share token replaced the in-flight one', () => {
    const staleToken = 'shr_' + '1'.repeat(64);
    const newerToken = 'shr_' + '2'.repeat(64);
    authSpy.getShareToken.and.returnValue(staleToken);

    http.get('/api/database/db1').subscribe({
      error: (err: HttpErrorResponse) => (capturedError = err),
    });

    const req = httpMock.expectOne('/api/database/db1');
    authSpy.getShareToken.and.returnValue(newerToken);
    req.flush(null, { status: 401, statusText: 'Unauthorized' });

    expect(authSpy.notifyShareAuthError).not.toHaveBeenCalled();
    expect(capturedError?.status).toBe(401);
  });
});
