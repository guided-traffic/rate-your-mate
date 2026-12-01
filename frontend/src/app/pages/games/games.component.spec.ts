import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { GamesComponent } from './games.component';
import { WebSocketService } from '../../services/websocket.service';
import { API, makeGame, makeUser } from '../../../testing/fixtures';
import { Game, GamesResponse } from '../../models/game.model';

describe('GamesComponent', () => {
  let fixture: ComponentFixture<GamesComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;
  let ws: WebSocketService;

  beforeEach(() => {
    localStorage.clear();
    vi.spyOn(console, 'log').mockImplementation(() => {});
    vi.spyOn(console, 'error').mockImplementation(() => {});
    TestBed.configureTestingModule({
      imports: [GamesComponent],
      providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])],
    });
    http = TestBed.inject(HttpTestingController);
    ws = TestBed.inject(WebSocketService);
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  function create(): void {
    fixture = TestBed.createComponent(GamesComponent);
    el = fixture.nativeElement;
    fixture.detectChanges();
  }

  function flushUsers(users = [makeUser({ id: 2, username: 'Alice', steam_id: 'S-ALICE' })]): void {
    http.expectOne(`${API}/users`).flush({ users });
  }

  function flushGames(body: Partial<GamesResponse>): void {
    http.expectOne({ url: `${API}/games`, method: 'GET' }).flush(body);
    fixture.detectChanges();
  }

  /** Renders the given games in the "all games" section and returns their cards. */
  function renderAll(games: Game[]): HTMLElement[] {
    create();
    flushUsers();
    flushGames({ all_games: games, pinned_games: [] });
    return Array.from(el.querySelectorAll<HTMLElement>('.game-card'));
  }

  describe('review score', () => {
    it.each([-1, -100])('is hidden when review_score is %i (not enough reviews)', score => {
      const [card] = renderAll([makeGame({ review_score: score })]);
      expect(card.querySelector('.review-score')).toBeNull();
    });

    it.each([
      [100, 'positive'],
      [85, 'positive'],
      [84, 'mixed'],
      [70, 'mixed'],
      [69, 'negative'],
      [0, 'negative'],
    ])('shows %i%% with class %s', (score, expected) => {
      const [card] = renderAll([makeGame({ review_score: score })]);
      const badge = card.querySelector('.review-score')!;

      expect(badge.querySelector('.score')!.textContent).toBe(`${score}%`);
      const classes = ['positive', 'mixed', 'negative'].filter(c => badge.classList.contains(c));
      expect(classes).toEqual([expected]);
    });

    it('applies the same rules to pinned games', () => {
      create();
      flushUsers();
      flushGames({
        pinned_games: [makeGame({ app_id: 1, review_score: 72 }), makeGame({ app_id: 2, review_score: -1 })],
        all_games: [],
      });

      const pinned = el.querySelectorAll('.pinned-section .game-card');
      expect(pinned).toHaveLength(2);
      expect(pinned[0].querySelector('.review-score')!.classList).toContain('mixed');
      expect(pinned[1].querySelector('.review-score')).toBeNull();
    });
  });

  describe('price badge', () => {
    it.each([
      [999, '€'],
      [1000, '€€'],
      [1999, '€€'],
      [2000, '€€€'],
    ])('shows tier for %i cents as %s', (cents, tier) => {
      const [card] = renderAll([makeGame({ price_cents: cents, price_formatted: 'x' })]);
      expect(card.querySelector('.price-tier')!.textContent).toBe(tier);
    });

    it('shows no tier for free games', () => {
      const [card] = renderAll([makeGame({ is_free: true, price_cents: 0, price_formatted: 'Free' })]);
      const badge = card.querySelector('.price-badge')!;

      expect(badge.classList).toContain('free');
      expect(badge.querySelector('.price-tier')).toBeNull();
      expect(badge.querySelector('.price')!.textContent).toBe('Free');
    });

    it('shows the discount tag only for discounted games', () => {
      const [discounted, regular] = renderAll([
        makeGame({ app_id: 1, discount_percent: 40 }),
        makeGame({ app_id: 2, discount_percent: 0 }),
      ]);

      expect(discounted.querySelector('.discount-tag')!.textContent).toBe('-40%');
      expect(discounted.querySelector('.price-badge')!.classList).toContain('discount');
      expect(regular.querySelector('.discount-tag')).toBeNull();
    });

    it('is hidden without a formatted price', () => {
      const [card] = renderAll([makeGame({ price_formatted: '' })]);
      expect(card.querySelector('.price-badge')).toBeNull();
    });
  });

  it('resolves owner Steam IDs to usernames and falls back to the ID', () => {
    const [card] = renderAll([makeGame({ owners: ['S-ALICE', 'S-UNKNOWN'], owner_count: 2 })]);

    const owners = Array.from(card.querySelectorAll('.tooltip-owner')).map(o => o.textContent);
    expect(owners).toEqual(['Alice', 'S-UNKNOWN']);
  });

  it('shows only multiplayer categories', () => {
    const [card] = renderAll([
      makeGame({ categories: ['Single-player', 'Online Co-op', 'Steam Achievements', 'LAN PvP', 'PvP'] }),
    ]);

    const tags = Array.from(card.querySelectorAll('.category-tag')).map(t => t.textContent);
    expect(tags).toEqual(['Online Co-op', 'LAN PvP', 'PvP']);
  });

  it('highlights the owner badge from 3 owners on', () => {
    const [two, three] = renderAll([
      makeGame({ app_id: 1, owner_count: 2 }),
      makeGame({ app_id: 2, owner_count: 3 }),
    ]);

    expect(two.querySelector('.owner-badge')!.classList).not.toContain('highlight');
    expect(three.querySelector('.owner-badge')!.classList).toContain('highlight');
    expect(three.querySelector('.owner-badge')!.textContent!.trim()).toBe('3x');
  });

  it('opens the Steam store page when a card is clicked', () => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null);
    const [card] = renderAll([makeGame({ app_id: 1086940 })]);

    card.click();

    expect(open).toHaveBeenCalledWith('https://store.steampowered.com/app/1086940', '_blank');
  });

  it('shows the empty state when no games exist', () => {
    renderAll([]);
    expect(el.querySelector('.empty-state')).not.toBeNull();
    expect(el.querySelector('.pinned-section')).toBeNull();
  });

  it('shows an error with a retry button that reloads the games', () => {
    create();
    flushUsers();
    http.expectOne(`${API}/games`).flush({}, { status: 500, statusText: 'Server Error' });
    fixture.detectChanges();

    expect(el.querySelector('.error p')!.textContent).toBe('Fehler beim Laden der Spiele. Bitte versuche es erneut.');

    el.querySelector<HTMLButtonElement>('.error button')!.click();
    fixture.detectChanges();
    expect(el.querySelector('.loading')).not.toBeNull();

    flushGames({ all_games: [makeGame()] });
    expect(el.querySelector('.error')).toBeNull();
    expect(el.querySelectorAll('.game-card')).toHaveLength(1);
  });

  describe('background sync', () => {
    it('starts a background sync when the server reports needs_sync', () => {
      create();
      flushUsers();
      flushGames({ all_games: [], sync_status: { needs_sync: true, is_syncing: false, phase: '', current_game: '', processed: 0, total: 0 } });

      const req = http.expectOne(`${API}/games/sync`);
      expect(req.request.method).toBe('POST');
      // 409 means a sync is already running and must be tolerated.
      req.flush({ error: 'already running' }, { status: 409, statusText: 'Conflict' });
    });

    it('shows the progress banner for a running sync without starting another', () => {
      create();
      flushUsers();
      flushGames({
        all_games: [],
        sync_status: { needs_sync: true, is_syncing: true, phase: 'fetching_categories', current_game: 'Dota 2', processed: 3, total: 8 },
      });

      http.expectNone(`${API}/games/sync`);
      expect(el.querySelector('.sync-text')!.textContent!.trim()).toBe('Aktualisiere Spieldetails...');
      expect(el.querySelector('.progress-text')!.textContent).toBe('3/8 (38%)');
      expect(el.querySelector('.current-game')!.textContent).toBe('Dota 2');
    });

    it('follows WebSocket progress and reloads quietly when the sync completes', () => {
      create();
      flushUsers();
      flushGames({ all_games: [makeGame({ app_id: 1 })] });

      ws.gamesSyncProgress$.next({ phase: 'fetching_users', current_game: '', processed_count: 1, total_count: 4, percentage: 25 });
      fixture.detectChanges();
      expect(el.querySelector('.sync-text')!.textContent!.trim()).toBe('Lade Spielerbibliotheken...');
      expect(el.querySelector('.progress-text')!.textContent).toBe('1/4 (25%)');

      ws.gamesSyncComplete$.next({ message: 'done', total_games: 2 });
      fixture.detectChanges();
      expect(el.querySelector('.sync-banner')).toBeNull();

      http.expectOne(`${API}/games`).flush({ all_games: [makeGame({ app_id: 1 }), makeGame({ app_id: 2 })] });
      fixture.detectChanges();
      // A quiet reload never shows the loading spinner.
      expect(el.querySelector('.loading')).toBeNull();
      expect(el.querySelectorAll('.game-card')).toHaveLength(2);
    });

    it('stops listening to WebSocket events after destroy', () => {
      create();
      flushUsers();
      flushGames({ all_games: [] });
      fixture.destroy();

      ws.gamesSyncComplete$.next({ message: 'done', total_games: 0 });
      http.expectNone(`${API}/games`);
    });
  });

  describe('refresh my games', () => {
    function button(): HTMLButtonElement {
      return el.querySelector<HTMLButtonElement>('.refresh-my-games-btn')!;
    }

    beforeEach(() => {
      vi.useFakeTimers();
      create();
      flushUsers();
      flushGames({ all_games: [] });
    });

    it('posts the refresh, reloads the games and starts a 5 minute cooldown', () => {
      expect(button().disabled).toBe(false);
      button().click();
      fixture.detectChanges();

      expect(button().disabled).toBe(true);
      expect(button().textContent).toContain('Aktualisiere...');
      const req = http.expectOne(`${API}/games/refresh-my-games`);
      expect(req.request.method).toBe('POST');
      req.flush({ message: 'ok', game_count: 12 });
      http.expectOne(`${API}/games`).flush({ all_games: [] });
      fixture.detectChanges();

      expect(button().disabled).toBe(true);
      expect(button().textContent).toContain('5:00');
      expect(button().title).toBe('Bitte warte noch 5:00');

      vi.advanceTimersByTime(1000);
      fixture.detectChanges();
      expect(button().textContent).toContain('4:59');

      vi.advanceTimersByTime(299_000);
      fixture.detectChanges();
      expect(button().disabled).toBe(false);
      expect(button().title).toBe('Aktualisiere deine Steam-Spielebibliothek');
    });

    it('uses the remaining cooldown from a 429 response', () => {
      button().click();
      http.expectOne(`${API}/games/refresh-my-games`).flush(
        { error: 'cooldown', remaining_seconds: 90 },
        { status: 429, statusText: 'Too Many Requests' },
      );
      fixture.detectChanges();

      expect(button().textContent).toContain('1:30');
      vi.advanceTimersByTime(25_000);
      fixture.detectChanges();
      expect(button().textContent).toContain('1:05');
    });

    it('re-enables the button after other errors without a cooldown', () => {
      button().click();
      http.expectOne(`${API}/games/refresh-my-games`).flush({}, { status: 500, statusText: 'Server Error' });
      fixture.detectChanges();

      expect(button().disabled).toBe(false);
      http.expectNone(`${API}/games`);
    });
  });

  it.each([
    [0, '0:00'],
    [9, '0:09'],
    [60, '1:00'],
    [605, '10:05'],
  ])('formatCooldown(%i) is %s', (seconds, text) => {
    create();
    flushUsers();
    flushGames({});
    expect(fixture.componentInstance.formatCooldown(seconds)).toBe(text);
  });
});
