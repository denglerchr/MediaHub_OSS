import { inject } from '@angular/core';
import {
  HttpRequest,
  HttpHandlerFn,
  HttpEvent,
  HttpErrorResponse,
  HttpInterceptorFn,
} from '@angular/common/http';
import { Observable, throwError } from 'rxjs';
import { catchError, switchMap } from 'rxjs/operators';
import { AuthService } from '../services/auth.service';
import { TokenResponse } from '../models';
import { SKIP_AUTH_REFRESH } from './http-context.tokens';
import { suppressApiErrorNotification } from '../../shared/utils/http-error';

/**
 * Step 8 (tooling leftovers): functional interceptor registered via
 * `provideHttpClient(withInterceptors([jwtInterceptorFn]))` — the class-based
 * `HTTP_INTERCEPTORS` token / `HttpClientModule` are deprecated on Angular 20.
 * The behaviour is unchanged from the former `JwtInterceptor` class and is guarded
 * by the FE-006/FE-007 specs in jwt.interceptor.spec.ts.
 */
export const jwtInterceptorFn: HttpInterceptorFn = (
  request: HttpRequest<unknown>,
  next: HttpHandlerFn,
): Observable<HttpEvent<unknown>> => {
  const authService = inject(AuthService);
  let authReq = request;

  // UPDATED: Check for 'api/token' without the leading slash to match our relative paths!
  // This ensures both 'api/token' and 'api/token/refresh' are skipped
  if (request.url.includes('api/token')) {
    return next(request);
  }

  // Public share mode uses the in-memory share token exclusively and never falls
  // back to user token refresh or logout flows.
  const shareToken = authService.getShareToken();
  if (shareToken) {
    authReq = addTokenHeader(request, shareToken);
    return next(authReq).pipe(
      catchError((error) => {
        if (error instanceof HttpErrorResponse && (error.status === 401 || error.status === 403)) {
          suppressApiErrorNotification(error);
          if (authService.getShareToken() === shareToken) {
            authService.notifyShareAuthError(error.status);
          }
        }
        return throwError(() => error);
      }),
    );
  }

  const token = authService.getAccessToken();

  // 1. Add Bearer token if available
  if (token) {
    authReq = addTokenHeader(request, token);
  }

  // 2. Handle the request and catch 401s
  return next(authReq).pipe(
    catchError((error) => {
      if (error instanceof HttpErrorResponse && error.status === 401) {
        // FE-007: requests marked with SKIP_AUTH_REFRESH (logout, password change) must fail as-is.
        // Refreshing + retrying them would revoke the wrong token or log out on wrong password.
        if (request.context.get(SKIP_AUTH_REFRESH)) {
          return throwError(() => error);
        }
        // If 401, try to refresh the token (or retry once if already rotated)
        return handle401Error(authService, authReq, token, next);
      }
      return throwError(() => error);
    }),
  );
};

function handle401Error(
  authService: AuthService,
  request: HttpRequest<unknown>,
  sentToken: string | null,
  next: HttpHandlerFn,
): Observable<HttpEvent<unknown>> {
  const currentToken = authService.getAccessToken();
  if (currentToken && currentToken !== sentToken) {
    return next(addTokenHeader(request, currentToken)).pipe(
      catchError((retryErr) => {
        if (retryErr instanceof HttpErrorResponse && retryErr.status === 401) {
          return refreshAndRetry(authService, request, next);
        }
        return throwError(() => retryErr);
      }),
    );
  }
  return refreshAndRetry(authService, request, next);
}

function refreshAndRetry(
  authService: AuthService,
  request: HttpRequest<unknown>,
  next: HttpHandlerFn,
): Observable<HttpEvent<unknown>> {
  // The refresh itself is single-flighted inside AuthService (FE-009) and retries
  // once with the currently stored token if a concurrent rotation invalidated ours.
  return authService.refreshToken().pipe(
    // FE-006: this catchError must sit on the *refresh* stream only. Only a failed
    // refresh means the session is dead; an error from the retried request below
    // must reach the caller untouched instead of logging the user out.
    catchError((err) => {
      // FE-010: only clear the session locally when the refresh failure indicates
      // an invalid/dead session; preserve it on transient errors (status 0, 5xx, 429).
      if (
        (err instanceof HttpErrorResponse && (err.status === 401 || err.status === 403)) ||
        (err instanceof Error && err.message === 'No refresh token available')
      ) {
        authService.logout(false); // Logout locally without hitting API (since tokens are dead)
      }
      return throwError(() => err);
    }),
    switchMap((tokenResponse: TokenResponse) => {
      return next(addTokenHeader(request, tokenResponse.access_token));
    }),
  );
}

function addTokenHeader(request: HttpRequest<unknown>, token: string): HttpRequest<unknown> {
  return request.clone({
    setHeaders: {
      Authorization: `Bearer ${token}`,
    },
  });
}
