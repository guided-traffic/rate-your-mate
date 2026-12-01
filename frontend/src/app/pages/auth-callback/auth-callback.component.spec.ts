import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ActivatedRoute, provideRouter, Router } from '@angular/router';
import { AuthCallbackComponent } from './auth-callback.component';
import { API, TOKEN_KEY, jwtExpiringIn, makeCurrentUser } from '../../../testing/fixtures';

describe('AuthCallbackComponent', () => {
  let http: HttpTestingController;
  let navigate: ReturnType<typeof vi.spyOn>;

  function render(queryParams: Record<string, string>): HTMLElement {
    TestBed.configureTestingModule({
      imports: [AuthCallbackComponent],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        provideRouter([]),
        { provide: ActivatedRoute, useValue: { snapshot: { queryParams } } },
      ],
    });
    http = TestBed.inject(HttpTestingController);
    navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    const fixture = TestBed.createComponent(AuthCallbackComponent);
    fixture.detectChanges();
    return fixture.nativeElement;
  }

  beforeEach(() => {
    localStorage.clear();
    vi.useFakeTimers();
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('stores the token, loads the user and continues to /games after 500 ms', () => {
    const token = jwtExpiringIn(3600);
    const el = render({ token });

    expect(localStorage.getItem(TOKEN_KEY)).toBe(token);
    expect(el.querySelector('.loading-state')).not.toBeNull();
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });

    vi.advanceTimersByTime(499);
    expect(navigate).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(navigate).toHaveBeenCalledWith(['/games']);
  });

  it('shows the error from the backend and does not store anything', () => {
    const el = render({ error: 'Steam-Anmeldung abgelehnt', token: 'ignored' });

    expect(el.querySelector('.error-state p')!.textContent).toBe('Steam-Anmeldung abgelehnt');
    expect(localStorage.getItem(TOKEN_KEY)).toBeNull();
    vi.advanceTimersByTime(1000);
    expect(navigate).not.toHaveBeenCalled();
  });

  it('shows an error when no token arrived and offers the way back to login', () => {
    const el = render({});

    expect(el.querySelector('.error-state p')!.textContent).toBe('Kein Token erhalten. Bitte versuche es erneut.');
    el.querySelector<HTMLButtonElement>('.error-state button')!.click();
    expect(navigate).toHaveBeenCalledWith(['/login']);
  });
});
