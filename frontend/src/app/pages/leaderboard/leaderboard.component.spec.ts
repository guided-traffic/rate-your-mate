import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { LeaderboardComponent } from './leaderboard.component';
import { SettingsService } from '../../services/settings.service';
import { WebSocketService } from '../../services/websocket.service';
import { API, makeAchievement, makeUser } from '../../../testing/fixtures';
import { AchievementLeaderboard, Champion, ChampionsResult } from '../../models/vote.model';
import { SettingsPayload } from '../../models/websocket.model';

describe('LeaderboardComponent', () => {
  let fixture: ComponentFixture<LeaderboardComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;
  let ws: WebSocketService;

  const NOW = new Date('2026-12-01T12:00:00Z');

  function champion(id: number, username: string, bonus = 0): Champion {
    return { user: makeUser({ id, username }), total_score: 10 + bonus, net_votes: 10, bonus_points: bonus, rank: 1 };
  }

  function board(id: string, isPositive: boolean, leaders: string[]): AchievementLeaderboard {
    return {
      achievement: makeAchievement({ id, name: id, is_positive: isPositive }),
      leaders: leaders.map((username, i) => ({ user: makeUser({ id: i + 10, username }), vote_count: 5 - i, rank: i + 1 })),
    };
  }

  function setup(countdownTarget: string | null = null): void {
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
    localStorage.clear();
    vi.spyOn(console, 'log').mockImplementation(() => {});
    vi.spyOn(console, 'error').mockImplementation(() => {});
    TestBed.configureTestingModule({
      imports: [LeaderboardComponent],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    ws = TestBed.inject(WebSocketService);
    TestBed.inject(SettingsService);
    http.expectOne(`${API}/voting-status`).flush({
      voting_paused: false, negative_voting_disabled: false, countdown_target: countdownTarget,
    });

    fixture = TestBed.createComponent(LeaderboardComponent);
    el = fixture.nativeElement;
    fixture.detectChanges();
  }

  function flushData(leaderboard: AchievementLeaderboard[], champions: ChampionsResult): void {
    http.expectOne(`${API}/leaderboard`).flush({ leaderboard });
    http.expectOne(`${API}/champions`).flush({ champions });
    fixture.detectChanges();
  }

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('shows a spinner until the champions are loaded', () => {
    setup();
    expect(el.querySelector('.loading-container')).not.toBeNull();

    flushData([], { king: null, second: null, third: null });
    expect(el.querySelector('.loading-container')).toBeNull();
  });

  it('splits achievements into positive and negative sections keeping server order', () => {
    setup();
    flushData(
      [board('a-pos', true, []), board('b-neg', false, []), board('c-pos', true, []), board('d-neg', false, [])],
      { king: null, second: null, third: null },
    );

    const names = (selector: string) =>
      Array.from(el.querySelectorAll(`${selector} .achievement-name`)).map(n => n.textContent);
    expect(names('.leaderboard-card.positive')).toEqual(['a-pos', 'c-pos']);
    expect(names('.leaderboard-card.negative')).toEqual(['b-neg', 'd-neg']);
  });

  it('lists leaders in server order with medals and vote counts', () => {
    setup();
    flushData([board('pro', true, ['Alice', 'Bob', 'Carol'])], { king: null, second: null, third: null });

    const rows = Array.from(el.querySelectorAll('.leader')).map(r => [
      r.className,
      r.querySelector('.medal')!.textContent,
      r.querySelector('.leader-name')!.textContent,
      r.querySelector('.vote-count')!.textContent,
    ]);
    expect(rows).toEqual([
      ['leader rank-1', '🥇', 'Alice', '5×'],
      ['leader rank-2', '🥈', 'Bob', '4×'],
      ['leader rank-3', '🥉', 'Carol', '3×'],
    ]);
  });

  it('shows "Noch keine Votes" for achievements without leaders', () => {
    setup();
    flushData([board('pro', true, [])], { king: null, second: null, third: null });

    expect(el.querySelector('.leaderboard-card .no-leaders')!.textContent).toContain('Noch keine Votes');
  });

  it('renders champions and shows bonus points only when positive', () => {
    setup();
    flushData([], { king: champion(1, 'King', 3), second: champion(2, 'Second'), third: null });

    const king = el.querySelector('.champion-card.king')!;
    expect(king.querySelector('.champion-name')!.textContent).toBe('King');
    expect(king.querySelector('.total-score')!.textContent).toBe('13 Punkte');
    expect(king.querySelector('.bonus')!.textContent).toBe('3 Bonus');

    const second = el.querySelector('.champion-card.second')!;
    expect(second.querySelector('.champion-name')!.textContent).toBe('Second');
    expect(second.querySelector('.bonus')).toBeNull();

    expect(el.querySelector('.champion-card.third .no-champion')!.textContent).toContain('Noch nicht ermittelt');
  });

  it.each([
    ['newVote$', { vote_id: 1 }],
    ['voteInvalidation$', { vote_id: 1, is_invalidated: true }],
  ] as const)('reloads leaderboard and champions on %s', (subject, payload) => {
    setup();
    flushData([], { king: null, second: null, third: null });

    (ws[subject] as import('rxjs').Subject<unknown>).next(payload);

    flushData([board('pro', true, ['Alice'])], { king: champion(1, 'New King'), second: null, third: null });
    expect(el.querySelector('.champion-card.king .champion-name')!.textContent).toBe('New King');
  });

  describe('countdown', () => {
    it('is hidden without a countdown target', () => {
      setup(null);
      flushData([], { king: null, second: null, third: null });
      expect(el.querySelector('.countdown-card')).toBeNull();
    });

    it('shows days, hours, minutes and seconds until the target and ticks every second', () => {
      setup('2026-12-03T15:04:05Z');
      flushData([], { king: null, second: null, third: null });

      const values = () => Array.from(el.querySelectorAll('.countdown-value')).map(v => v.textContent);
      expect(values()).toEqual(['02', '03', '04', '05']);

      vi.advanceTimersByTime(6000);
      fixture.detectChanges();
      expect(values()).toEqual(['02', '03', '03', '59']);
    });

    it('disappears once the target is reached', () => {
      setup('2026-12-01T12:00:02Z');
      flushData([], { king: null, second: null, third: null });
      expect(el.querySelector('.countdown-card')).not.toBeNull();

      vi.advanceTimersByTime(2000);
      fixture.detectChanges();
      expect(el.querySelector('.countdown-card')).toBeNull();
    });

    it('follows countdown changes pushed over the WebSocket', () => {
      setup(null);
      flushData([], { king: null, second: null, third: null });
      const update = (countdown_target: string | null | undefined): void => {
        ws.settingsUpdate$.next({ countdown_target } as SettingsPayload);
        fixture.detectChanges();
      };

      update('2026-12-01T13:00:00Z');
      expect(Array.from(el.querySelectorAll('.countdown-value')).map(v => v.textContent)).toEqual(['00', '01', '00', '00']);

      // A settings update without countdown_target leaves the countdown alone.
      update(undefined);
      expect(el.querySelector('.countdown-card')).not.toBeNull();

      update(null);
      expect(el.querySelector('.countdown-card')).toBeNull();
    });
  });
});
