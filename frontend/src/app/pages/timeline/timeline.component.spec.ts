import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { TimelineComponent } from './timeline.component';
import { WebSocketService } from '../../services/websocket.service';
import { API, TOKEN_KEY, jwtExpiringIn, makeAchievement, makeCurrentUser, makeVote } from '../../../testing/fixtures';
import { Vote } from '../../models/vote.model';
import { SettingsPayload, VotePayload } from '../../models/websocket.model';

describe('TimelineComponent', () => {
  let fixture: ComponentFixture<TimelineComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;
  let ws: WebSocketService;

  const NOW = new Date('2026-12-01T12:00:00Z');

  function setup(votes: Vote[], { admin = false } = {}): void {
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
    localStorage.clear();
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    vi.spyOn(console, 'log').mockImplementation(() => {});
    vi.spyOn(console, 'error').mockImplementation(() => {});
    TestBed.configureTestingModule({
      imports: [TimelineComponent],
      providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])],
    });
    http = TestBed.inject(HttpTestingController);
    ws = TestBed.inject(WebSocketService);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ is_admin: admin }) });

    fixture = TestBed.createComponent(TimelineComponent);
    el = fixture.nativeElement;
    fixture.detectChanges();
    flushVotes(votes);
  }

  function flushVotes(votes: Vote[]): void {
    http.expectOne({ url: `${API}/votes`, method: 'GET' }).flush({ votes });
    fixture.detectChanges();
  }

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  const items = () => Array.from(el.querySelectorAll<HTMLElement>('.timeline-item'));

  it('shows the empty state without votes', () => {
    setup([]);
    expect(el.querySelector('.empty-state-title')!.textContent).toBe('Noch keine Achievements vergeben');
  });

  it('renders each vote with users, achievement, points and comment', () => {
    setup([
      makeVote({ id: 1, points: 3, comment: 'clutch!', created_at: '2026-12-01T11:55:00Z' }),
      makeVote({ id: 2, achievement: makeAchievement({ id: 'rager', name: 'Rage Quitter', is_positive: false }), is_invalidated: true }),
    ]);

    const [first, second] = items();
    expect(Array.from(first.querySelectorAll('.avatar-name')).map(n => n.textContent)).toEqual(['player2', 'player3']);
    expect(first.querySelector('.achievement-name')!.textContent).toBe('Pro Player');
    expect(first.querySelector('.points-badge')!.textContent).toBe('+3');
    expect(first.querySelector('.comment-bubble')!.textContent).toBe('clutch!');
    expect(first.querySelector('.time-relative')!.textContent).toBe('(vor 5 Min)');
    expect(first.classList).toContain('positive');

    expect(second.classList).toContain('negative');
    expect(second.classList).toContain('invalidated');
    expect(second.querySelector('.comment-bubble')).toBeNull();
  });

  it('falls back to the achievement id when the name is missing', () => {
    setup([makeVote({ achievement_id: 'legacy-id', achievement: makeAchievement({ name: '' }) })]);
    expect(el.querySelector('.achievement-name')!.textContent).toBe('legacy-id');
  });

  it.each([
    [0, 'gerade eben'],
    [45 * 60 * 1000, 'vor 45 Min'],
    [5 * 3600 * 1000, 'vor 5 Std'],
    [2 * 86400 * 1000, 'vor 2 Tagen'],
    [6 * 86400 * 1000 + 23 * 3600 * 1000, 'vor 6 Tagen'],
  ])('formats a vote %i ms old as "%s"', (ageMs, text) => {
    setup([makeVote({ created_at: new Date(NOW.getTime() - ageMs).toISOString() })]);
    expect(el.querySelector('.time-relative')!.textContent).toBe(`(${text})`);
  });

  it('shows the date for votes older than a week', () => {
    // Local time (no zone suffix) keeps the expectation independent of the machine's time zone.
    setup([makeVote({ created_at: '2026-11-20T12:00:00' })]);
    expect(el.querySelector('.time-relative')!.textContent).toBe('(20.11.)');
  });

  describe('admin invalidation', () => {
    it('is not offered to regular users', () => {
      setup([makeVote()], { admin: false });
      expect(el.querySelector('.invalidate-btn')).toBeNull();
    });

    it('toggles a vote via PUT and reflects the result', () => {
      setup([makeVote({ id: 7, is_invalidated: false })], { admin: true });
      const button = () => el.querySelector<HTMLButtonElement>('.invalidate-btn')!;
      expect(button().title).toBe('Vote invalidieren');

      button().click();
      fixture.detectChanges();
      expect(button().disabled).toBe(true);

      const req = http.expectOne(`${API}/admin/votes/7/invalidate`);
      expect(req.request.method).toBe('PUT');
      req.flush({ vote_id: 7, is_invalidated: true });
      fixture.detectChanges();

      expect(button().disabled).toBe(false);
      expect(button().title).toBe('Vote wieder aktivieren');
      expect(items()[0].classList).toContain('invalidated');
    });

    it('re-enables the button when the toggle fails', () => {
      setup([makeVote({ id: 7 })], { admin: true });
      el.querySelector<HTMLButtonElement>('.invalidate-btn')!.click();
      http.expectOne(`${API}/admin/votes/7/invalidate`).flush({}, { status: 403, statusText: 'Forbidden' });
      fixture.detectChanges();

      expect(el.querySelector<HTMLButtonElement>('.invalidate-btn')!.disabled).toBe(false);
      expect(items()[0].classList).not.toContain('invalidated');
    });
  });

  it('applies invalidation changes pushed over the WebSocket', () => {
    setup([makeVote({ id: 1 }), makeVote({ id: 2 })]);

    ws.voteInvalidation$.next({ vote_id: 2, is_invalidated: true });
    fixture.detectChanges();

    expect(items().map(i => i.classList.contains('invalidated'))).toEqual([false, true]);
  });

  it('reloads on a new vote and highlights only the new ones for 3 seconds', () => {
    setup([makeVote({ id: 1 })]);

    ws.newVote$.next({ vote_id: 2 } as VotePayload);
    flushVotes([makeVote({ id: 2 }), makeVote({ id: 1 })]);

    expect(items().map(i => i.classList.contains('new'))).toEqual([true, false]);
    vi.advanceTimersByTime(2999);
    fixture.detectChanges();
    expect(items()[0].classList).toContain('new');
    vi.advanceTimersByTime(1);
    fixture.detectChanges();
    expect(items().some(i => i.classList.contains('new'))).toBe(false);
  });

  it('reloads the votes when the settings change (visibility mode)', () => {
    setup([makeVote({ id: 1, is_secret: false })]);

    ws.settingsUpdate$.next({ vote_visibility_mode: 'all_secret' } as SettingsPayload);
    flushVotes([makeVote({ id: 1, is_secret: true, from_user: makeCurrentUser({ username: 'Anonym' }) })]);

    expect(items()[0].querySelector('.avatar-name')!.textContent).toBe('Anonym');
  });
});
