import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { RateComponent } from './rate.component';
import { AuthService } from '../../services/auth.service';
import { NotificationService } from '../../services/notification.service';
import { SoundService } from '../../services/sound.service';
import { API, TOKEN_KEY, jwtExpiringIn, makeAchievement, makeCurrentUser, makeUser } from '../../../testing/fixtures';

describe('RateComponent', () => {
  let fixture: ComponentFixture<RateComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;
  let auth: AuthService;
  let notifications: NotificationService;
  let playReviewGiven: ReturnType<typeof vi.fn>;

  const alice = makeUser({ id: 2, username: 'Alice' });
  const bob = makeUser({ id: 3, username: 'Bob' });
  const pro = makeAchievement({ id: 'pro', name: 'Pro Player', is_positive: true });
  const rager = makeAchievement({ id: 'rager', name: 'Rage Quitter', is_positive: false });

  interface Options {
    credits?: number;
    votingPaused?: boolean;
    negativeVotingDisabled?: boolean;
    negativeVoteMaxPoints?: number;
    negativeVoteCost?: number;
    votingStart?: string;
    votingEnd?: string;
  }

  function setup({
    credits = 3, votingPaused = false, negativeVotingDisabled = false, negativeVoteMaxPoints = 1, negativeVoteCost = 3,
    votingStart, votingEnd,
  }: Options = {}): void {
    localStorage.clear();
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    vi.spyOn(console, 'error').mockImplementation(() => {});
    vi.spyOn(console, 'log').mockImplementation(() => {});
    playReviewGiven = vi.fn();
    TestBed.configureTestingModule({
      imports: [RateComponent],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        provideRouter([]),
        { provide: SoundService, useValue: { playReviewGiven } },
      ],
    });
    http = TestBed.inject(HttpTestingController);
    auth = TestBed.inject(AuthService);
    notifications = TestBed.inject(NotificationService);
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser({ credits }) });

    fixture = TestBed.createComponent(RateComponent);
    el = fixture.nativeElement;
    fixture.detectChanges();

    http.expectOne(`${API}/voting-status`).flush({
      voting_paused: votingPaused, negative_voting_disabled: negativeVotingDisabled,
      negative_vote_max_points: negativeVoteMaxPoints, negative_vote_cost: negativeVoteCost,
      voting_start: votingStart, voting_end: votingEnd,
    });
    http.expectOne(`${API}/users/others`).flush({ users: [alice, bob] });
    http.expectOne(`${API}/achievements`).flush({ achievements: [pro, rager], positive: [pro], negative: [rager] });
    fixture.detectChanges();
  }

  afterEach(() => {
    http.verify();
    vi.restoreAllMocks();
  });

  const playerCards = () => Array.from(el.querySelectorAll<HTMLElement>('.player-card'));
  const achievementButton = (name: string) =>
    Array.from(el.querySelectorAll<HTMLButtonElement>('.achievement-btn')).find(
      b => b.querySelector('.achievement-name')!.textContent === name,
    )!;
  const submitButton = () => el.querySelector<HTMLButtonElement>('.confirm-card .btn-primary')!;

  function choose(player: string, achievement: string): void {
    playerCards().find(c => c.textContent!.includes(player))!.click();
    fixture.detectChanges();
    achievementButton(achievement).click();
    fixture.detectChanges();
  }

  function setPoints(points: number): void {
    const slider = el.querySelector<HTMLInputElement>('.points-slider')!;
    slider.value = String(points);
    slider.dispatchEvent(new Event('input'));
    slider.dispatchEvent(new Event('change'));
    fixture.detectChanges();
  }

  it('lists the other players and shows no achievements before one is chosen', () => {
    setup();

    expect(playerCards().map(c => c.querySelector('.player-name')!.textContent)).toEqual(['Alice', 'Bob']);
    expect(el.querySelector('.achievement-btn')).toBeNull();
    expect(el.querySelector('.confirm-card')).toBeNull();
  });

  it('shows the empty state when no other players exist', () => {
    localStorage.setItem(TOKEN_KEY, jwtExpiringIn(3600));
    TestBed.configureTestingModule({
      imports: [RateComponent],
      providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([]), { provide: SoundService, useValue: {} }],
    });
    http = TestBed.inject(HttpTestingController);
    fixture = TestBed.createComponent(RateComponent);
    el = fixture.nativeElement;
    fixture.detectChanges();
    http.expectOne(`${API}/auth/me`).flush({ user: makeCurrentUser() });
    http.expectOne(`${API}/voting-status`).flush({ voting_paused: false, negative_voting_disabled: false });
    http.expectOne(`${API}/users/others`).flush({ users: [] });
    http.expectOne(`${API}/achievements`).flush({ achievements: [], positive: [], negative: [] });
    fixture.detectChanges();

    expect(el.querySelector('.empty-state-title')!.textContent).toBe('Keine anderen Spieler online');
  });

  describe('secret default', () => {
    it('makes positive achievements open by default', () => {
      setup();
      choose('Alice', 'Pro Player');
      expect(el.querySelector('.toggle-label')!.textContent).toContain('Offen abstimmen');
    });

    it('makes negative achievements secret by default and can be toggled', () => {
      setup();
      choose('Alice', 'Rage Quitter');
      expect(el.querySelector('.toggle-label')!.textContent).toContain('Geheim abstimmen');

      el.querySelector<HTMLElement>('.toggle-container')!.click();
      fixture.detectChanges();
      expect(el.querySelector('.toggle-label')!.textContent).toContain('Offen abstimmen');
    });
  });

  it('hides negative achievements while negative voting is disabled', () => {
    setup({ negativeVotingDisabled: true });
    playerCards()[0].click();
    fixture.detectChanges();

    expect(el.querySelectorAll('.achievement-btn.positive')).toHaveLength(1);
    expect(el.querySelectorAll('.achievement-btn.negative')).toHaveLength(0);
  });

  it('resets achievement and points when another player is chosen', () => {
    setup();
    choose('Alice', 'Pro Player');
    setPoints(3);
    expect(el.querySelector('.points-value')!.textContent).toContain('3 Punkte');

    playerCards()[1].click();
    fixture.detectChanges();

    expect(el.querySelector('.confirm-card')).toBeNull();
    achievementButton('Pro Player').click();
    fixture.detectChanges();
    expect(el.querySelector('.points-value')!.textContent).toContain('1 Punkt');
  });

  describe('credit handling', () => {
    it('blocks voting without credits', () => {
      setup({ credits: 0 });
      choose('Alice', 'Pro Player');

      expect(submitButton().disabled).toBe(true);
      expect(submitButton().textContent).toContain('Nicht genug Credits');
    });

    it('blocks a vote that costs more points than the user has credits', () => {
      setup({ credits: 2 });
      choose('Alice', 'Pro Player');

      setPoints(2);
      expect(submitButton().disabled).toBe(false);
      expect(submitButton().textContent).toContain('Bewerten');

      setPoints(3);
      expect(submitButton().disabled).toBe(true);
      expect(submitButton().textContent).toContain('Nicht genug Credits');
    });

    it('marks only the affordable point markers', () => {
      setup({ credits: 2 });
      choose('Alice', 'Pro Player');

      const markers = Array.from(el.querySelectorAll('.points-markers span'));
      expect(markers.map(m => m.classList.contains('affordable'))).toEqual([true, true, false]);
    });
  });

  describe('negative votes', () => {
    const cost = () => el.querySelector('.cost-value')!.textContent;

    it('offers no point choice at a limit of 1 and shows the price', () => {
      setup({ credits: 3 });
      choose('Alice', 'Rage Quitter');

      expect(el.querySelector('.points-slider')).toBeNull();
      expect(cost()).toBe('3 Credits');
      expect(submitButton().disabled).toBe(false);
    });

    it('blocks the vote below its price, but not a positive one', () => {
      setup({ credits: 2 });
      choose('Alice', 'Rage Quitter');
      expect(submitButton().disabled).toBe(true);
      expect(submitButton().textContent).toContain('Nicht genug Credits');

      choose('Alice', 'Pro Player');
      expect(cost()).toBe('1 Credit');
      expect(submitButton().disabled).toBe(false);
    });

    it('follows the configured limit and price', () => {
      setup({ credits: 3, negativeVoteMaxPoints: 2, negativeVoteCost: 2 });
      choose('Alice', 'Rage Quitter');

      const markers = Array.from(el.querySelectorAll('.points-markers span'));
      expect(markers.map(m => m.classList.contains('affordable'))).toEqual([true, false]);

      setPoints(2);
      expect(cost()).toBe('4 Credits');
      expect(submitButton().disabled).toBe(true);
    });
  });

  it('blocks voting and shows a banner while voting is paused', () => {
    setup({ votingPaused: true });
    expect(el.querySelector('.paused-banner')).not.toBeNull();

    choose('Alice', 'Pro Player');
    expect(submitButton().disabled).toBe(true);
    expect(submitButton().textContent).toContain('Voting pausiert');
  });

  it('blocks voting and names the voting time outside of it', () => {
    setup({ votingStart: '2020-12-28T09:00:00', votingEnd: '2020-12-29T02:00:00' });
    expect(el.querySelector('.paused-banner')!.textContent).toContain('28.12.2020, 09:00 bis 29.12.2020, 02:00 Uhr');

    choose('Alice', 'Pro Player');
    expect(submitButton().disabled).toBe(true);
    expect(submitButton().textContent).toContain('Voting geschlossen');
  });

  describe('submitting', () => {
    it('posts the vote, applies the returned credits and resets the form', () => {
      setup({ credits: 3 });
      const success = vi.spyOn(notifications, 'success');
      choose('Bob', 'Rage Quitter');
      const comment = el.querySelector<HTMLTextAreaElement>('#vote-comment')!;
      comment.value = '  nice rage  ';
      comment.dispatchEvent(new Event('input'));
      fixture.detectChanges();

      submitButton().click();
      fixture.detectChanges();
      expect(submitButton().disabled).toBe(true);
      expect(submitButton().textContent).toContain('Wird gesendet...');

      const req = http.expectOne(`${API}/votes`);
      expect(req.request.method).toBe('POST');
      expect(req.request.body).toEqual({
        to_user_id: 3, achievement_id: 'rager', points: 1, is_secret: true, comment: 'nice rage',
      });
      req.flush({ vote: {}, credits: 0 });
      fixture.detectChanges();

      expect(auth.credits()).toBe(0);
      expect(playReviewGiven).toHaveBeenCalledTimes(1);
      expect(success).toHaveBeenCalledWith(
        'Bewertung abgegeben!',
        'Du hast Bob 1 Punkt für "Rage Quitter" gegeben. (geheim)',
      );
      expect(el.querySelector('.confirm-card')).toBeNull();
      expect(el.querySelector('.player-card.selected')).toBeNull();
    });

    it('sends no comment when it is blank', () => {
      setup();
      choose('Alice', 'Pro Player');
      const comment = el.querySelector<HTMLTextAreaElement>('#vote-comment')!;
      comment.value = '   ';
      comment.dispatchEvent(new Event('input'));
      fixture.detectChanges();

      submitButton().click();
      const req = http.expectOne(`${API}/votes`);
      expect(req.request.body).toEqual({ to_user_id: 2, achievement_id: 'pro', points: 1, is_secret: false, comment: undefined });
      req.flush({ vote: {}, credits: 2 });
    });

    it('keeps the selection and shows the server error when the vote fails', () => {
      setup();
      const error = vi.spyOn(notifications, 'error');
      choose('Alice', 'Pro Player');

      submitButton().click();
      http.expectOne(`${API}/votes`).flush({ error: 'Not enough credits' }, { status: 400, statusText: 'Bad Request' });
      fixture.detectChanges();

      expect(error).toHaveBeenCalledWith('Fehler', 'Not enough credits');
      expect(auth.credits()).toBe(3);
      expect(playReviewGiven).not.toHaveBeenCalled();
      expect(submitButton().disabled).toBe(false);
      expect(el.querySelector('.achievement-chip')!.textContent).toContain('Pro Player');
    });

    it('falls back to a generic message when the error has no body', () => {
      setup();
      const error = vi.spyOn(notifications, 'error');
      choose('Alice', 'Pro Player');

      submitButton().click();
      http.expectOne(`${API}/votes`).error(new ProgressEvent('error'));

      expect(error).toHaveBeenCalledWith('Fehler', 'Vote konnte nicht gesendet werden.');
    });
  });
});
