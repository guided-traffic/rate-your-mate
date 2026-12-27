import { TestBed } from '@angular/core/testing';
import { HttpClient, HttpErrorResponse, provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter, Router } from '@angular/router';
import { authInterceptor } from './auth.interceptor';
import { ConnectionStatusService } from '../services/connection-status.service';
import { LatencyService } from '../services/latency.service';
import { AuthService } from '../services/auth.service';
import { WebSocketService } from '../services/websocket.service';
import { API, TOKEN_KEY, jwtExpiringIn, makeCurrentUser } from '../../testing/fixtures';

describe('authInterceptor', () => {
  let client: HttpClient;
  let http: HttpTestingController;
  let navigate: ReturnType<typeof vi.spyOn>;
  let setDisconnected: ReturnType<typeof vi.spyOn>;
  let recordLatency: ReturnType<typeof vi.spyOn>;

  const URL = 'http://localhost:8080/api/v1/users';

  beforeEach(() => {
    localStorage.clear();
    vi.spyOn(console, 'log').mockImplementation(() => {});
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(withInterceptors([authInterceptor])),
        provideHttpClientTesting(),
        provideRouter([]),
      ],
    });
    client = TestBed.inject(HttpClient);
    http = TestBed.inject(HttpTestingController);
    navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    setDisconnected = vi.spyOn(TestBed.inject(ConnectionStatusService), 'setDisconnected').mockImplementation(() => {});
    recordLatency = vi.spyOn(TestBed.inject(LatencyService), 'recordLatency');
  });

  afterEach(() => {
    http.verify();
    vi.restoreAllMocks();
  });

  function requestAndCaptureError(): { error?: HttpErrorResponse } {
    const result: { error?: HttpErrorResponse } = {};
    client.get(URL).subscribe({ error: e => (result.error = e) });
    return result;
  }

  it('attaches the stored token as Bearer header', () => {
    localStorage.setItem(TOKEN_KEY, 'abc.def.ghi');
    client.get(URL).subscribe();

    const req = http.expectOne(URL);
    expect(req.request.headers.get('Authorization')).toBe('Bearer abc.def.ghi');
    req.flush({});
  });

  it('sends no Authorization header without a token', () => {
    client.post(URL, { a: 1 }).subscribe();

    const req = http.expectOne(URL);
    expect(req.request.headers.has('Authorization')).toBe(false);
    expect(req.request.body).toEqual({ a: 1 });
    req.flush({});
  });

  it('records the round-trip time of successful responses', () => {
    const now = vi.spyOn(performance, 'now').mockReturnValueOnce(1000).mockReturnValueOnce(1042.6);
    client.get(URL).subscribe();
    http.expectOne(URL).flush({});

    expect(now).toHaveBeenCalledTimes(2);
    expect(recordLatency).toHaveBeenCalledWith(43);
  });

  it('on 401 removes the token, redirects to /login and rethrows', () => {
    localStorage.setItem(TOKEN_KEY, 'abc.def.ghi');
    const result = requestAndCaptureError();

    http.expectOne(URL).flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });

    expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
    expect(navigate).toHaveBeenCalledWith(['/login']);
    expect(result.error?.status).toBe(401);
    expect(setDisconnected).not.toHaveBeenCalled();
    expect(recordLatency).not.toHaveBeenCalled();
  });

  it('ignores a 401 for a token that a new login has replaced', () => {
    localStorage.setItem(TOKEN_KEY, 'old.token.sig');
    const result = requestAndCaptureError();
    localStorage.setItem(TOKEN_KEY, 'new.token.sig');

    http.expectOne(URL).flush({}, { status: 401, statusText: 'Unauthorized' });

    expect(localStorage.getItem(TOKEN_KEY)).toBe('new.token.sig');
    expect(navigate).not.toHaveBeenCalled();
    expect(result.error?.status).toBe(401);
  });

  it.each([0, 500, 502, 503])('marks the backend as unavailable on status %i', status => {
    localStorage.setItem(TOKEN_KEY, 'abc.def.ghi');
    const result = requestAndCaptureError();

    const req = http.expectOne(URL);
    if (status === 0) {
      req.error(new ProgressEvent('error'));
    } else {
      req.flush({}, { status, statusText: 'Error' });
    }

    expect(setDisconnected).toHaveBeenCalledTimes(1);
    expect(result.error?.status).toBe(status);
    expect(localStorage.getItem(TOKEN_KEY)).toBe('abc.def.ghi');
    expect(navigate).not.toHaveBeenCalled();
  });

  it.each([400, 403, 404, 409, 429])('passes status %i through without side effects', status => {
    localStorage.setItem(TOKEN_KEY, 'abc.def.ghi');
    const result = requestAndCaptureError();

    http.expectOne(URL).flush({}, { status, statusText: 'Error' });

    expect(result.error?.status).toBe(status);
    expect(localStorage.getItem(TOKEN_KEY)).toBe('abc.def.ghi');
    expect(navigate).not.toHaveBeenCalled();
    expect(setDisconnected).not.toHaveBeenCalled();
  });

  describe('401 ends the whole session', () => {
    it('clears AuthService state, closes the WebSocket and redirects to /login', () => {
      localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
      // AuthService's constructor request runs through this interceptor; this must not raise NG0200.
      const auth = TestBed.inject(AuthService);
      http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });
      const disconnect = vi.spyOn(TestBed.inject(WebSocketService), 'disconnect');
      expect(auth.isAuthenticated()).toBe(true);

      const result = requestAndCaptureError();
      http.expectOne(URL).flush({ error: 'kicked' }, { status: 401, statusText: 'Unauthorized' });

      expect(auth.isAuthenticated()).toBe(false);
      expect(auth.user()).toBeNull();
      expect(auth.credits()).toBe(0);
      expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
      expect(disconnect).toHaveBeenCalled();
      expect(navigate).toHaveBeenCalledWith(['/login']);
      expect(result.error?.status).toBe(401);
    });

    it('leaves the session alone for non-401 errors', () => {
      localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
      const auth = TestBed.inject(AuthService);
      http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });
      const disconnect = vi.spyOn(TestBed.inject(WebSocketService), 'disconnect');

      requestAndCaptureError();
      http.expectOne(URL).flush({}, { status: 403, statusText: 'Forbidden' });

      expect(auth.isAuthenticated()).toBe(true);
      expect(auth.user()).not.toBeNull();
      expect(disconnect).not.toHaveBeenCalled();
    });
  });
});
