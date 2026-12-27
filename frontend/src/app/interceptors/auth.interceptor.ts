import { HttpInterceptorFn, HttpErrorResponse, HttpResponse } from '@angular/common/http';
import { inject, Injector } from '@angular/core';
import { Router } from '@angular/router';
import { catchError, tap, throwError } from 'rxjs';
import { ConnectionStatusService } from '../services/connection-status.service';
import { LatencyService } from '../services/latency.service';
import { AuthService } from '../services/auth.service';
import { WebSocketService } from '../services/websocket.service';

const TOKEN_KEY = 'lan_party_token';

/**
 * Get token directly from localStorage to avoid circular dependency.
 * AuthService constructor makes HTTP requests, which would trigger this interceptor,
 * which would inject AuthService - causing a circular dependency (NG0200).
 */
function getTokenFromStorage(): string | null {
  return localStorage.getItem(TOKEN_KEY);
}

/**
 * End the whole session on 401: token, AuthService state and WebSocket, then go to login.
 * AuthService and WebSocketService are resolved lazily from the injector, only when a 401
 * arrives. Injecting them eagerly would recreate the cycle described above (NG0200);
 * by the time any response arrives, AuthService's constructor has long finished.
 */
function handleUnauthorized(injector: Injector, router: Router): void {
  localStorage.removeItem(TOKEN_KEY);
  // Clears the token signal and the loaded user, so the header, chat button and
  // credit timer disappear and isAuthenticated() becomes false.
  injector.get(AuthService).removeToken();
  injector.get(WebSocketService).disconnect();
  router.navigate(['/login']);
}

export const authInterceptor: HttpInterceptorFn = (req, next) => {
  const router = inject(Router);
  const injector = inject(Injector);
  const connectionStatus = inject(ConnectionStatusService);
  const latencyService = inject(LatencyService);

  const token = getTokenFromStorage();
  const startTime = performance.now();

  if (token) {
    req = req.clone({
      setHeaders: {
        Authorization: `Bearer ${token}`
      }
    });
  }

  return next(req).pipe(
    tap(event => {
      if (event instanceof HttpResponse) {
        const latency = Math.round(performance.now() - startTime);
        latencyService.recordLatency(latency);
      }
    }),
    catchError((error: HttpErrorResponse) => {
      console.log('[AuthInterceptor] Error:', error.status, req.url);

      if (error.status === 401 && token !== getTokenFromStorage()) {
        // Answer to a request of a previous session: a new login has replaced
        // the token since, and that session is not over
        console.log('[AuthInterceptor] 401 for an outdated token, ignoring');
      } else if (error.status === 401) {
        console.log('[AuthInterceptor] 401 - Removing token and redirecting to login');
        handleUnauthorized(injector, router);
      } else if (error.status === 0 || error.status >= 500) {
        // Network error or server error - backend is unavailable
        console.log('[AuthInterceptor] Backend unavailable:', error.status);
        connectionStatus.setDisconnected();
      }

      return throwError(() => error);
    })
  );
};
