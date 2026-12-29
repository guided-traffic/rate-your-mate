import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter, Router } from '@angular/router';
import { HeaderComponent } from './header.component';
import { NotificationService } from '../../services/notification.service';
import { AuthService } from '../../services/auth.service';
import { SoundService } from '../../services/sound.service';
import { WebSocketService } from '../../services/websocket.service';
import { PlayerRanking } from '../../services/ranking.service';
import { API, TOKEN_KEY, jwtExpiringIn, makeCurrentUser, makeUser } from '../../../testing/fixtures';
import { CurrentUser } from '../../models/user.model';
import { SettingsPayload, VotePayload } from '../../models/websocket.model';

describe('HeaderComponent', () => {
  let fixture: ComponentFixture<HeaderComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;
  let ws: WebSocketService;
  let notifications: NotificationService;
  let sound: Record<'playNewCredit' | 'playGoodReview' | 'playBadReview' | 'playNewKing', ReturnType<typeof vi.fn>>;

  interface Options {
    user?: Partial<CurrentUser>;
    votingPaused?: boolean;
    ranking?: { rank: number | null; total_votes: number; min_votes_for_ranking: number; ranking_active: boolean };
  }

  function setup({ user = {}, votingPaused = false, ranking }: Options = {}): void {
    vi.useFakeTimers();
    localStorage.clear();
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    vi.spyOn(console, 'log').mockImplementation(() => {});
    vi.spyOn(console, 'error').mockImplementation(() => {});
    sound = { playNewCredit: vi.fn(), playGoodReview: vi.fn(), playBadReview: vi.fn(), playNewKing: vi.fn() };
    TestBed.configureTestingModule({
      imports: [HeaderComponent],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        provideRouter([]),
        { provide: SoundService, useValue: sound },
      ],
    });
    http = TestBed.inject(HttpTestingController);
    ws = TestBed.inject(WebSocketService);
    notifications = TestBed.inject(NotificationService);
    vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser(user) });

    fixture = TestBed.createComponent(HeaderComponent);
    el = fixture.nativeElement;
    fixture.detectChanges();

    http.expectOne(`${API}/voting-status`).flush({ voting_paused: votingPaused, negative_voting_disabled: false });
    const rankingBody = ranking ?? { rank: null, total_votes: 0, min_votes_for_ranking: 10, ranking_active: false };
    http.expectOne(`${API}/ranking/me`).flush({
      ...rankingBody,
      rank: rankingBody.rank === null ? null : rank(makeUser({ id: 1 }), 5, 5, 0, rankingBody.rank),
    });
    fixture.detectChanges();
  }

  function rank(user = makeUser(), total = 0, net = total, bonus = 0, position = 1): PlayerRanking {
    return { user, total_score: total, net_votes: net, bonus_points: bonus, rank: position };
  }

  function tick(ms: number): void {
    vi.advanceTimersByTime(ms);
    fixture.detectChanges();
  }

  const countdown = () => el.querySelector('.credits-countdown')!.textContent;
  const slots = () => Array.from(el.querySelectorAll<HTMLElement>('.credit-slot'));

  afterEach(() => {
    http.verify();
    fixture?.destroy();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('shows neither credits nor a default avatar before the user is loaded', () => {
    setup();
    TestBed.inject(AuthService).removeToken();
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    TestBed.inject(AuthService).setToken(localStorage.getItem(TOKEN_KEY)!);
    fixture.detectChanges();

    expect(el.querySelector('.nav')).not.toBeNull();
    expect(el.querySelector('.credits-bar-container')).toBeNull();
    expect(el.querySelector('img')).toBeNull();
  });

  describe('credit bar', () => {
    it('renders one slot per max credit, fills owned credits and charges the next one', () => {
      setup({ user: { credits: 2, credit_max: 5, seconds_until_credit: 150, credit_interval_seconds: 600 } });

      expect(slots().map(s => (s.classList.contains('filled') ? 'F' : s.classList.contains('charging') ? 'C' : '-')))
        .toEqual(['F', 'F', 'C', '-', '-']);
      expect(el.querySelector('.credits-count')!.textContent).toBe('2');
      expect(el.querySelector<HTMLElement>('.credits-bar-container')!.title).toBe('2 / 5 Credits');
      // (600 - 150) / 600 = 75 %
      expect(el.querySelector<HTMLElement>('.charge-progress')!.style.height).toBe('75%');
    });

    it('shows -:-- and no charging slot when credits are full', () => {
      setup({ user: { credits: 3, credit_max: 3 } });

      expect(countdown()).toBe('-:--');
      expect(el.querySelector('.credit-slot.charging')).toBeNull();
      expect(el.querySelector('.credits-countdown')!.classList).toContain('full');
    });

    it('counts down every second as m:ss', () => {
      setup({ user: { credits: 1, seconds_until_credit: 65 } });
      expect(countdown()).toBe('1:05');

      tick(1000);
      expect(countdown()).toBe('1:04');
      tick(5000);
      expect(countdown()).toBe('0:59');
    });

    it('refreshes the user, plays a sound and restarts the timer when a credit is due', () => {
      setup({ user: { credits: 1, seconds_until_credit: 2, credit_interval_seconds: 300 } });

      tick(2000);
      expect(countdown()).toBe('0:00');
      http.expectNone(`${API}/auth/me`);

      tick(1000);
      expect(sound.playNewCredit).toHaveBeenCalledTimes(1);
      expect(countdown()).toBe('5:00');
      http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits: 2, seconds_until_credit: 299, credit_interval_seconds: 300 }) });
      fixture.detectChanges();

      expect(el.querySelector('.credits-count')!.textContent).toBe('2');
      expect(countdown()).toBe('4:59');
    });

    it('does not play the credit sound when the timer starts at zero', () => {
      setup({ user: { credits: 1, seconds_until_credit: 0 } });

      tick(1000);
      http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits: 2 }) });
      expect(sound.playNewCredit).not.toHaveBeenCalled();
    });

    it('pauses the countdown while voting is paused', () => {
      setup({ user: { credits: 1, seconds_until_credit: 65 }, votingPaused: true });

      expect(countdown()).toBe('⏸');
      expect(el.querySelector<HTMLElement>('.charge-progress')!.style.height).toBe('0%');
      tick(10_000);
      http.expectNone(`${API}/auth/me`);

      ws.settingsUpdate$.next(settings({ voting_paused: false }));
      http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits: 1, seconds_until_credit: 65 }) });
      fixture.detectChanges();
      expect(countdown()).toBe('1:05');
    });
  });

  it('stops the credit timer outside the voting time and restarts it when it begins', () => {
    setup({ user: { credits: 1, seconds_until_credit: 65 } });
    const inSeconds = (s: number) => new Date(Date.now() + s * 1000).toISOString();
    ws.settingsUpdate$.next(settings({ voting_start: inSeconds(10), voting_end: inSeconds(3600) }));
    fixture.detectChanges();
    expect(countdown()).toBe('⏸');

    tick(9000);
    http.expectNone(`${API}/auth/me`);
    expect(countdown()).toBe('⏸');

    tick(1000);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits: 1, seconds_until_credit: 600 }) });
    fixture.detectChanges();
    expect(countdown()).toBe('10:00');
  });

  function settings(overrides: Partial<SettingsPayload> = {}): SettingsPayload {
    return {
      credit_interval_minutes: 10,
      credit_max: 10,
      voting_paused: false,
      vote_visibility_mode: 'user_choice',
      negative_voting_disabled: false,
      ...overrides,
    };
  }

  describe('settings updates', () => {
    it('applies a new credit maximum from the WebSocket', () => {
      setup({ user: { credits: 2, credit_max: 10 } });

      ws.settingsUpdate$.next(settings({ credit_max: 4 }));
      fixture.detectChanges();

      expect(slots()).toHaveLength(4);
    });

    it('notifies only when the pause state actually changes', () => {
      setup();
      const info = vi.spyOn(notifications, 'info');

      ws.settingsUpdate$.next(settings({ voting_paused: false }));
      expect(info).not.toHaveBeenCalled();

      ws.settingsUpdate$.next(settings({ voting_paused: true }));
      expect(info).toHaveBeenCalledWith('⏸️ Voting pausiert', 'Der Admin hat das Voting pausiert');
      fixture.detectChanges();
      expect(countdown()).toBe('⏸');
    });

    it('notifies when negative voting is toggled', () => {
      setup();
      const info = vi.spyOn(notifications, 'info');

      ws.settingsUpdate$.next(settings({ negative_voting_disabled: true }));
      ws.settingsUpdate$.next(settings({ negative_voting_disabled: false }));

      expect(info.mock.calls.map(c => c[0])).toEqual([
        '🚫 Negative Bewertungen deaktiviert',
        '👎 Negative Bewertungen aktiviert',
      ]);
    });
  });

  describe('vote notifications', () => {
    function vote(overrides: Partial<VotePayload>): VotePayload {
      return {
        vote_id: 1, from_user_id: 2, from_username: 'Alice', from_avatar: 'a.jpg', to_user_id: 1,
        to_username: 'me', to_avatar: 'm.jpg', achievement_id: 'pro', achievement_name: 'Pro Player',
        is_positive: true, is_secret: false, created_at: '2026-12-01T12:00:00Z', ...overrides,
      };
    }

    it.each([
      [true, 'playGoodReview'],
      [false, 'playBadReview'],
    ] as const)('notifies the recipient (positive=%s) and refreshes user and ranking', (isPositive, soundName) => {
      setup();
      const voteReceived = vi.spyOn(notifications, 'voteReceived');

      ws.newVote$.next(vote({ to_user_id: 1, is_positive: isPositive }));

      expect(sound[soundName]).toHaveBeenCalledTimes(1);
      expect(voteReceived).toHaveBeenCalledWith('Alice', 'Pro Player', 'a.jpg', isPositive);
      http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });
      http.expectOne(`${API}/ranking/me`).flush({ rank: null, total_votes: 1, min_votes_for_ranking: 10, ranking_active: false });
    });

    it('only refreshes the ranking for votes to other players', () => {
      setup();
      const voteReceived = vi.spyOn(notifications, 'voteReceived');

      ws.newVote$.next(vote({ to_user_id: 99 }));

      expect(voteReceived).not.toHaveBeenCalled();
      expect(sound.playGoodReview).not.toHaveBeenCalled();
      http.expectNone(`${API}/auth/me`);
      http.expectOne(`${API}/ranking/me`).flush({ rank: null, total_votes: 1, min_votes_for_ranking: 10, ranking_active: false });
    });
  });

  it('announces a new king with sound and notification', () => {
    setup();
    const success = vi.spyOn(notifications, 'success');

    ws.newKing$.next({ user_id: 5, username: 'Carol', avatar: '' });

    expect(sound.playNewKing).toHaveBeenCalledTimes(1);
    expect(success).toHaveBeenCalledWith('👑 Neuer König!', 'Carol ist der neue König der LAN-Party!');
  });

  it('refreshes the user when the admin gives everyone a credit', () => {
    setup();
    ws.creditsGiven$.next({ message: 'ok' });

    expect(sound.playNewCredit).toHaveBeenCalledTimes(1);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits: 4 }) });
  });

  describe('rank badge', () => {
    it('shows an hourglass and the missing votes while the ranking is inactive', () => {
      setup({ ranking: { rank: null, total_votes: 4, min_votes_for_ranking: 10, ranking_active: false } });

      const badge = el.querySelector<HTMLElement>('.rank-badge')!;
      expect(badge.querySelector('.rank-hourglass')).not.toBeNull();
      expect(badge.title).toBe('Noch 6 Votes bis zum Ranking');
    });

    it('shows the rank once the ranking is active', () => {
      setup({ ranking: { rank: 2, total_votes: 30, min_votes_for_ranking: 10, ranking_active: true } });

      const badge = el.querySelector<HTMLElement>('.rank-badge')!;
      expect(badge.querySelector('.rank-number')!.textContent).toBe('2');
      expect(badge.title).toBe('Dein aktueller Platz');
    });
  });

  describe('ranking overlay', () => {
    function openOverlay(rankings: PlayerRanking[]): void {
      el.querySelector<HTMLElement>('.rank-badge-container')!.click();
      http.expectOne(`${API}/ranking`).flush({ rankings, total_votes: 30, min_votes_for_ranking: 10, ranking_active: true });
    }

    async function settle(): Promise<void> {
      // loadGlobalRanking resolves a Promise; let it settle before rendering.
      await Promise.resolve();
      await Promise.resolve();
      fixture.detectChanges();
    }

    it('sorts players by username, case-insensitively', async () => {
      setup();
      openOverlay([
        rank(makeUser({ id: 2, username: 'Charlie' }), 1),
        rank(makeUser({ id: 3, username: 'bob' }), 9),
        rank(makeUser({ id: 4, username: 'Alice' }), 5),
      ]);
      await settle();

      // A plain code-point sort would put 'Charlie' before 'bob'.
      const names = Array.from(el.querySelectorAll('.player-avatar')).map(i => i.getAttribute('alt'));
      expect(names).toEqual(['Alice', 'bob', 'Charlie']);
    });

    it('extends the axis in steps of 5 to cover negative and high scores', async () => {
      setup();
      openOverlay([
        rank(makeUser({ id: 2, username: 'a' }), -7),
        rank(makeUser({ id: 3, username: 'b' }), 3),
        rank(makeUser({ id: 4, username: 'c' }), 12),
      ]);
      await settle();

      const ticks = Array.from(el.querySelectorAll('.tick')).map(t => t.querySelector('.tick-label')!.textContent);
      expect(ticks).toEqual(['-10', '-5', '0', '5', '10', '15']);
      expect(el.querySelector('.tick.zero-tick .tick-label')!.textContent).toBe('0');

      // Score 12 on an axis from -10 to 15: (12 + 10) / 25 = 88 %
      const markers = Array.from(el.querySelectorAll<HTMLElement>('.player-marker'));
      expect(markers[2].style.left).toBe('88%');
    });

    it('uses a 0..10 axis for small non-negative scores', async () => {
      setup();
      openOverlay([rank(makeUser({ id: 2, username: 'a' }), 2), rank(makeUser({ id: 3, username: 'b' }), 4)]);
      await settle();

      const ticks = Array.from(el.querySelectorAll('.tick-label')).map(t => t.textContent);
      expect(ticks).toEqual(['0', '5', '10']);
    });

    it('draws a bonus stripe from net votes to total score', async () => {
      setup();
      openOverlay([rank(makeUser({ id: 2, username: 'a' }), 8, 5, 3)]);
      await settle();

      const stripe = el.querySelector<HTMLElement>('.bonus-stripe')!;
      expect(stripe.style.left).toBe('50%');
      expect(stripe.style.width).toBe('30%');
      expect(stripe.title).toBe('Bonus: +3 Punkte');
    });

    it('extends the axis to the net-vote start so the bonus stripe stays inside the chart', async () => {
      setup();
      // Net votes -8 plus 5 bonus: total -3. The stripe starts at -8.
      openOverlay([rank(makeUser({ id: 2, username: 'a' }), -3, -8, 5)]);
      await settle();

      const ticks = Array.from(el.querySelectorAll('.tick-label')).map(t => t.textContent);
      expect(ticks).toEqual(['-10', '-5', '0', '5', '10']);

      // Axis -10..10: net -8 at 10 %, total -3 at 35 %.
      const stripe = el.querySelector<HTMLElement>('.bonus-stripe')!;
      expect(stripe.style.left).toBe('10%');
      expect(stripe.style.width).toBe('25%');
      expect(el.querySelector<HTMLElement>('.player-marker')!.style.left).toBe('35%');
    });

    it('closes on the next click anywhere in the document', async () => {
      setup();
      openOverlay([]);
      await settle();
      expect(el.querySelector('.ranking-overlay')).not.toBeNull();

      document.body.click();
      fixture.detectChanges();
      expect(el.querySelector('.ranking-overlay')).toBeNull();
    });
  });

  describe('user menu', () => {
    function openMenu(): void {
      el.querySelector<HTMLElement>('.user-menu')!.click();
      fixture.detectChanges();
    }

    it('offers the admin entry only to admins', () => {
      setup({ user: { is_admin: false } });
      openMenu();
      expect(el.querySelector('.dropdown-menu')).not.toBeNull();
      expect(Array.from(el.querySelectorAll('.dropdown-item')).some(i => i.textContent!.includes('Admin'))).toBe(false);
    });

    it('shows the admin entry for admins', () => {
      setup({ user: { is_admin: true } });
      openMenu();
      expect(Array.from(el.querySelectorAll('.dropdown-item')).some(i => i.textContent!.includes('Admin'))).toBe(true);
    });

    it('logout closes the WebSocket and calls the logout endpoint', () => {
      setup();
      const disconnect = vi.spyOn(ws, 'disconnect');
      openMenu();

      el.querySelector<HTMLButtonElement>('.dropdown-item.logout')!.click();

      expect(disconnect).toHaveBeenCalled();
      http.expectOne({ url: `${API}/auth/logout`, method: 'POST' }).flush({});
      expect(TestBed.inject(Router).navigate).toHaveBeenCalledWith(['/login']);
    });
  });
});
