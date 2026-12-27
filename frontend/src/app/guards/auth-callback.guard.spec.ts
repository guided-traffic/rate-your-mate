import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { authCallbackGuard } from './auth-callback.guard';
import { authGuard } from './auth.guard';
import { API, TOKEN_KEY, jwtExpiringIn, makeCurrentUser } from '../../testing/fixtures';

@Component({ template: 'callback page' })
class StubCallback {}

@Component({ template: 'games page' })
class StubGames {}

describe('authCallbackGuard', () => {
  let http: HttpTestingController;

  beforeEach(() => {
    localStorage.clear();
    vi.spyOn(console, 'log').mockImplementation(() => {});
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        provideRouter([
          { path: 'auth/callback', component: StubCallback, canActivate: [authCallbackGuard] },
          { path: 'games', component: StubGames, canActivate: [authGuard] },
        ]),
      ],
    });
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    http.verify();
    localStorage.clear();
    vi.restoreAllMocks();
  });

  async function open(url: string): Promise<string> {
    const harness = await RouterTestingHarness.create(url);
    return harness.routeNativeElement!.textContent!;
  }

  it('stores the token, loads the user and opens the games without showing the callback page', async () => {
    const token = jwtExpiringIn(3600);

    expect(await open(`/auth/callback?token=${token}&username=me`)).toBe('games page');
    expect(TestBed.inject(Router).url).toBe('/games');
    expect(localStorage.getItem(TOKEN_KEY)).toBe(token);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });
  });

  it.each([
    ['an error, even with a token', '?error=abgelehnt&token=ignored'],
    ['no token', ''],
  ])('leaves %s to the callback page and stores nothing', async (_, query) => {
    expect(await open(`/auth/callback${query}`)).toBe('callback page');
    expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
  });
});
