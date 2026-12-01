import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter, Router } from '@angular/router';
import { LoginComponent } from './login.component';
import { AuthService } from '../../services/auth.service';
import { API, TOKEN_KEY, jwtExpiringIn, makeCurrentUser } from '../../../testing/fixtures';

describe('LoginComponent', () => {
  let fixture: ComponentFixture<LoginComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;
  let navigate: ReturnType<typeof vi.spyOn>;

  function setup(): void {
    vi.spyOn(console, 'log').mockImplementation(() => {});
    TestBed.configureTestingModule({
      imports: [LoginComponent],
      providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])],
    });
    http = TestBed.inject(HttpTestingController);
    navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    fixture = TestBed.createComponent(LoginComponent);
    el = fixture.nativeElement;
    fixture.detectChanges();
    // SettingsService loads the voting status on construction; irrelevant here.
    http.match(`${API}/voting-status`).forEach(r => r.flush({ voting_paused: false, negative_voting_disabled: false }));
  }

  beforeEach(() => {
    localStorage.clear();
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-01T12:00:00Z'));
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('redirects logged-in users to /games without loading the countdown', () => {
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    setup();
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });

    expect(navigate).toHaveBeenCalledWith(['/games']);
    http.expectNone(`${API}/countdown`);
  });

  it('shows the public countdown and counts down', () => {
    setup();
    http.expectOne({ url: `${API}/countdown`, method: 'GET' }).flush({ countdown_target: '2026-12-02T13:01:30Z' });
    fixture.detectChanges();

    const values = () => Array.from(el.querySelectorAll('.countdown-value')).map(v => v.textContent);
    expect(values()).toEqual(['01', '01', '01', '30']);

    vi.advanceTimersByTime(31_000);
    fixture.detectChanges();
    expect(values()).toEqual(['01', '01', '00', '59']);
    expect(navigate).not.toHaveBeenCalled();
  });

  it.each([null, undefined])('shows no countdown for target %s', target => {
    setup();
    http.expectOne(`${API}/countdown`).flush({ countdown_target: target });
    fixture.detectChanges();

    expect(el.querySelector('.countdown-card')).toBeNull();
  });

  it('shows no countdown for a target in the past', () => {
    setup();
    http.expectOne(`${API}/countdown`).flush({ countdown_target: '2026-11-30T12:00:00Z' });
    fixture.detectChanges();

    expect(el.querySelector('.countdown-card')).toBeNull();
  });

  it('starts the Steam login on click', () => {
    setup();
    http.expectOne(`${API}/countdown`).flush({});
    const login = vi.spyOn(TestBed.inject(AuthService), 'login').mockImplementation(() => {});

    el.querySelector<HTMLButtonElement>('.btn-steam')!.click();

    expect(login).toHaveBeenCalledTimes(1);
  });
});
