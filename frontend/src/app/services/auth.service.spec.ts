import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter, Router } from '@angular/router';
import { AuthService } from './auth.service';
import { readStoredGames, storeGames } from './games-store';
import { API, TOKEN_KEY, jwtExpiringIn, makeCurrentUser, makeGame, makeJwt } from '../../testing/fixtures';

describe('AuthService', () => {
  let http: HttpTestingController;
  let navigate: ReturnType<typeof vi.fn>;

  function setup(): AuthService {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])],
    });
    http = TestBed.inject(HttpTestingController);
    navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true) as never;
    return TestBed.inject(AuthService);
  }

  beforeEach(() => {
    localStorage.clear();
    vi.spyOn(console, 'log').mockImplementation(() => {});
    vi.spyOn(console, 'error').mockImplementation(() => {});
  });

  afterEach(() => {
    http.verify();
    vi.restoreAllMocks();
  });

  describe('startup', () => {
    it('is unauthenticated and sends no request without a stored token', () => {
      const auth = setup();

      expect(auth.isAuthenticated()).toBe(false);
      expect(auth.isLoading()).toBe(false);
      expect(auth.user()).toBeNull();
      expect(auth.credits()).toBe(0);
      http.expectNone(`${API}/auth/me`);
    });

    it('is authenticated while loading the user for a valid stored token', () => {
      localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
      const auth = setup();

      expect(auth.isAuthenticated()).toBe(true);
      expect(auth.isLoading()).toBe(true);
      expect(auth.user()).toBeNull();

      const req = http.expectOne(`${API}/auth/me`);
      expect(req.request.method).toBe('GET');
      req.flush({ user: makeCurrentUser({ credits: 7 }) });

      expect(auth.isLoading()).toBe(false);
      expect(auth.user()?.username).toBe('me');
      expect(auth.credits()).toBe(7);
    });

    it('drops an expired token from storage and does not load the user', () => {
      localStorage.setItem(TOKEN_KEY, jwtExpiringIn(-60));
      const auth = setup();

      expect(auth.isAuthenticated()).toBe(false);
      expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
      http.expectNone(`${API}/auth/me`);
    });

    it.each([
      ['a token that is not three dot-separated parts', 'not-a-jwt'],
      ['a token without exp claim', makeJwt({ uid: 1 })],
      ['a token whose payload is not JSON', 'aGVhZGVy.bm90LWpzb24.sig'],
    ])('treats %s as expired', (_label, token) => {
      localStorage.setItem(TOKEN_KEY, token);
      const auth = setup();

      expect(auth.isAuthenticated()).toBe(false);
      expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
    });
  });

  describe('isTokenExpired', () => {
    it('decodes base64url payloads with non-ASCII claims', () => {
      // "?>?>" and "Jörg" force '-'/'_' characters and multi-byte UTF-8 into the payload.
      const token = jwtExpiringIn(600, { name: 'Jörg ?>?>?>', steam_id: '76561198000000001' });
      expect(token.split('.')[1]).toMatch(/[-_]/);

      const auth = setup();
      expect(auth.isTokenExpired(token)).toBe(false);
    });

    it('treats a token as expired exactly at its exp second', () => {
      vi.useFakeTimers();
      try {
        vi.setSystemTime(new Date('2026-12-01T12:00:00Z'));
        const exp = Math.floor(Date.now() / 1000);
        const auth = setup();

        expect(auth.isTokenExpired(makeJwt({ exp: exp + 1 }))).toBe(false);
        expect(auth.isTokenExpired(makeJwt({ exp }))).toBe(true);
      } finally {
        vi.useRealTimers();
      }
    });
  });

  describe('loadCurrentUser errors', () => {
    it.each([401, 404])('removes the token and redirects to /login on %i', status => {
      localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
      const auth = setup();

      http.expectOne(`${API}/auth/me`).flush({ error: 'nope' }, { status, statusText: 'Error' });

      expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
      expect(auth.isAuthenticated()).toBe(false);
      expect(auth.isLoading()).toBe(false);
      expect(navigate).toHaveBeenCalledWith(['/login']);
    });

    it.each([0, 500, 503])('keeps the token and stays put on status %i', status => {
      const token = jwtExpiringIn(3600);
      localStorage.setItem(TOKEN_KEY, token);
      const auth = setup();

      const req = http.expectOne(`${API}/auth/me`);
      if (status === 0) {
        req.error(new ProgressEvent('error'));
      } else {
        req.flush({}, { status, statusText: 'Server Error' });
      }

      expect(localStorage.getItem(TOKEN_KEY)).toBe(token);
      expect(auth.isAuthenticated()).toBe(true);
      expect(auth.user()).toBeNull();
      expect(auth.isLoading()).toBe(false);
      expect(navigate).not.toHaveBeenCalled();
    });
  });

  it('handleCallback stores the token and loads the user', () => {
    const auth = setup();
    const token = jwtExpiringIn(3600);

    auth.handleCallback(token);

    expect(localStorage.getItem(TOKEN_KEY)).toBe(token);
    expect(auth.isAuthenticated()).toBe(true);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });
    expect(auth.user()?.id).toBe(1);
  });

  it.each([
    ['a late user', {}, 200],
    ['a late 401', { error: 'expired' }, 401],
  ])('%s of the previous session does not touch a new login', (_, body, status) => {
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600, { uid: 9 }));
    const auth = setup();
    const previous = http.expectOne(`${API}/auth/me`);
    const token = jwtExpiringIn(3600);
    auth.handleCallback(token);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });

    previous.flush(status === 200 ? { user: makeCurrentUser({ id: 9 }) } : body, { status, statusText: 'x' });

    expect(auth.user()?.id).toBe(1);
    expect(localStorage.getItem(TOKEN_KEY)).toBe(token);
    expect(navigate).not.toHaveBeenCalled();
  });

  describe('logout', () => {
    function loggedIn(): AuthService {
      localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
      const auth = setup();
      http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });
      return auth;
    }

    it('posts to /auth/logout, clears state and redirects to /login', () => {
      const auth = loggedIn();

      auth.logout();
      const req = http.expectOne(`${API}/auth/logout`);
      expect(req.request.method).toBe('POST');
      expect(req.request.body).toEqual({});
      // State is only cleared once the request finishes.
      expect(auth.isAuthenticated()).toBe(true);

      req.flush({});

      expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
      expect(auth.isAuthenticated()).toBe(false);
      expect(auth.user()).toBeNull();
      expect(navigate).toHaveBeenCalledWith(['/login']);
    });

    it('removes the stored games', () => {
      const auth = loggedIn();
      const token = localStorage.getItem(TOKEN_KEY)!;
      storeGames(token, { pinned_games: [makeGame()] });

      auth.logout();
      http.expectOne(`${API}/auth/logout`).flush({});

      expect(readStoredGames(token)).toBeNull();
      expect(localStorage).toHaveLength(0);
    });

    it('clears local state even if the logout request fails', () => {
      const auth = loggedIn();

      auth.logout();
      http.expectOne(`${API}/auth/logout`).flush({}, { status: 500, statusText: 'Server Error' });

      expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
      expect(auth.isAuthenticated()).toBe(false);
      expect(navigate).toHaveBeenCalledWith(['/login']);
    });
  });

  it('updateCredits replaces the credits of the loaded user only', () => {
    const auth = setup();
    auth.updateCredits(5);
    expect(auth.user()).toBeNull();
    expect(auth.credits()).toBe(0);

    auth.handleCallback(jwtExpiringIn(3600));
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits: 1, username: 'me' }) });

    auth.updateCredits(5);
    expect(auth.credits()).toBe(5);
    expect(auth.user()?.username).toBe('me');
  });

  it('refreshUser re-requests /auth/me and replaces the user', () => {
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    const auth = setup();
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits: 1 }) });

    auth.refreshUser();
    expect(auth.isLoading()).toBe(true);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits: 4 }) });

    expect(auth.credits()).toBe(4);
  });
});
