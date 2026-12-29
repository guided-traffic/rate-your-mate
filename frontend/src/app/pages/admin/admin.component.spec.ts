import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { AdminComponent } from './admin.component';
import { NotificationService } from '../../services/notification.service';
import { API, TOKEN_KEY, jwtExpiringIn, makeCurrentUser } from '../../../testing/fixtures';

describe('AdminComponent voting time', () => {
  let fixture: ComponentFixture<AdminComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;

  const base = {
    credit_interval_minutes: 10, credit_max: 5, voting_paused: false, vote_visibility_mode: 'user_choice',
    min_votes_for_ranking: 10, negative_voting_disabled: false,
  };
  // The form works in the time zone of the browser
  const iso = (local: string) => new Date(local).toISOString();

  async function setup(window: object = {}): Promise<void> {
    localStorage.clear();
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    TestBed.configureTestingModule({
      imports: [AdminComponent],
      providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])],
    });
    http = TestBed.inject(HttpTestingController);
    fixture = TestBed.createComponent(AdminComponent);
    el = fixture.nativeElement;
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ is_admin: true }) });
    http.expectOne(`${API}/voting-status`).flush({ voting_paused: false, negative_voting_disabled: false, ...window });
    fixture.detectChanges();
    http.expectOne(`${API}/admin/password-required`).flush({ password_required: false });
    http.expectOne(`${API}/admin/settings`).flush({ ...base, ...window });
    http.expectOne(`${API}/admin/users`).flush({ users: [] });
    http.expectOne(`${API}/admin/users/banned`).flush({ banned_users: [] });
    await render();
  }

  // ngModel writes to the inputs asynchronously
  async function render(): Promise<void> {
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  }

  afterEach(() => {
    http.verify();
    vi.restoreAllMocks();
  });

  const card = () => el.querySelector<HTMLElement>('.voting-window-card')!;
  const input = (id: string) => el.querySelector<HTMLInputElement>(`#${id}`)!;
  const button = (kind: 'save' | 'clear') => card().querySelector<HTMLButtonElement>(`.${kind}-countdown-btn`)!;

  function enter(id: string, value: string): void {
    input(id).value = value;
    input(id).dispatchEvent(new Event('input'));
    fixture.detectChanges();
  }

  it('saves the entered local times', async () => {
    await setup();
    expect(button('save').disabled).toBe(true);
    expect(button('clear').disabled).toBe(true);

    enter('votingStart', '2020-12-28T09:00');
    enter('votingEnd', '2020-12-29T02:00');
    button('save').click();

    const window = { voting_start: iso('2020-12-28T09:00'), voting_end: iso('2020-12-29T02:00') };
    const req = http.expectOne({ url: `${API}/admin/settings`, method: 'PUT' });
    expect(req.request.body).toEqual(window);
    req.flush({ ...base, ...window });
    await render();

    expect(card().textContent).toContain('28.12.2020, 09:00 bis 29.12.2020, 02:00 Uhr – Voting ist geschlossen');
    expect(el.querySelector('.voting-control-card')!.textContent).toContain('Außerhalb der Votingzeit');
  });

  it('shows the stored window in the form and removes it after a confirmation', async () => {
    await setup({ voting_start: iso('2020-12-28T09:00'), voting_end: iso('2020-12-29T02:00') });
    expect(input('votingStart').value).toBe('2020-12-28T09:00');
    expect(input('votingEnd').value).toBe('2020-12-29T02:00');

    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    button('clear').click();
    http.expectNone({ url: `${API}/admin/settings`, method: 'PUT' });

    confirm.mockReturnValue(true);
    button('clear').click();
    const req = http.expectOne({ url: `${API}/admin/settings`, method: 'PUT' });
    expect(req.request.body).toEqual({ voting_start: '', voting_end: '' });
    req.flush(base);
    await render();
    expect(input('votingStart').value).toBe('');
    expect(card().querySelector('.current-countdown')).toBeNull();
  });

  it('rejects an end before the start without a request', async () => {
    await setup();
    const error = vi.spyOn(TestBed.inject(NotificationService), 'error');
    enter('votingStart', '2020-12-29T02:00');
    enter('votingEnd', '2020-12-28T09:00');
    button('save').click();
    expect(error).toHaveBeenCalledWith('❌ Fehler', 'Das Ende der Votingzeit muss nach dem Beginn liegen');
  });
});
