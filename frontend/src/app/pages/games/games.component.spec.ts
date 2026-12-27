import type { MockInstance } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { GamesComponent } from './games.component';
import { WebSocketService } from '../../services/websocket.service';
import { AuthService } from '../../services/auth.service';
import { NotificationService } from '../../services/notification.service';
import { storeGames } from '../../services/games-store';
import { API, TOKEN_KEY, jwtExpiringIn, makeCurrentUser, makeGame, makeUser } from '../../../testing/fixtures';
import { Game, GamesResponse } from '../../models/game.model';

describe('GamesComponent', () => {
  let fixture: ComponentFixture<GamesComponent>;
  let el: HTMLElement;
  let http: HttpTestingController;
  let ws: WebSocketService;
  let afterPaint: MockInstance<(cb: () => void) => void>;

  beforeEach(() => {
    localStorage.clear();
    // The sparks have their own spec; with reduced motion they stay inert here.
    vi.stubGlobal('matchMedia', () => ({ matches: true }));
    // The other games wait for the paint of the pinned ones; here it happens at once.
    afterPaint = vi.spyOn(GamesComponent.prototype as unknown as { afterPaint(cb: () => void): void }, 'afterPaint')
      .mockImplementation(cb => cb());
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
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  /** Creates the page, by default with the "all games" section open. */
  function create(showAllGames = true): void {
    fixture = TestBed.createComponent(GamesComponent);
    fixture.componentInstance.showAllGames.set(showAllGames);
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

  describe('all games section', () => {
    const toggle = () => el.querySelector<HTMLButtonElement>('.section-toggle')!;
    const cards = () => Array.from(el.querySelectorAll('.game-card h3')).map(h => h.textContent);

    it('starts closed', () => {
      expect(TestBed.createComponent(GamesComponent).componentInstance.showAllGames()).toBe(false);
    });

    it('opens and closes on click, and leaves the pinned games alone', () => {
      create(false);
      flushUsers();
      flushGames({
        pinned_games: [makeGame({ app_id: 1, name: 'Pinned' })],
        all_games: [makeGame({ app_id: 2, name: 'Other' }), makeGame({ app_id: 3, name: 'Third' })],
      });

      expect(cards()).toEqual(['Pinned']);
      expect(toggle().getAttribute('aria-expanded')).toBe('false');
      expect(toggle().querySelector('.count')!.textContent).toBe('2');

      toggle().click();
      fixture.detectChanges();
      expect(cards()).toEqual(['Pinned', 'Other', 'Third']);
      expect(toggle().getAttribute('aria-expanded')).toBe('true');

      toggle().click();
      fixture.detectChanges();
      expect(cards()).toEqual(['Pinned']);
    });

    it('stays open when the games are reloaded', () => {
      create(false);
      flushUsers();
      flushGames({ all_games: [makeGame({ app_id: 1, name: 'One' })] });
      toggle().click();
      ws.gamesSyncComplete$.next({ message: 'done', total_games: 2 });
      flushGames({ all_games: [makeGame({ app_id: 1, name: 'One' }), makeGame({ app_id: 2, name: 'Two' })] });
      expect(cards()).toEqual(['One', 'Two']);
    });

    it('shows the hint without games, with nothing to open', () => {
      create(false);
      flushUsers();
      flushGames({ all_games: [] });
      expect(el.querySelector('.empty-state')).not.toBeNull();
      expect(toggle().disabled).toBe(true);
    });
  });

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

  describe('pinned games first', () => {
    const names = (section: string) => Array.from(el.querySelectorAll(`${section} h3`)).map(h => h.textContent);

    it('renders them a frame before the other games', () => {
      afterPaint.mockImplementation(() => {});
      create();
      flushUsers();
      flushGames({ pinned_games: [makeGame({ app_id: 1, name: 'Pinned' })], all_games: [makeGame({ app_id: 2, name: 'Other' })] });

      expect(names('.games-section')).toEqual(['Pinned']);
      expect(afterPaint).toHaveBeenCalledTimes(1);
      afterPaint.mock.calls[0][0]();
      fixture.detectChanges();
      expect(names('.games-section')).toEqual(['Pinned', 'Other']);
    });

    it('loads the images of the first screen at once and the rest lazily', () => {
      create();
      flushUsers();
      flushGames({ pinned_games: Array.from({ length: 12 }, (_, i) => makeGame({ app_id: i + 1 })), all_games: [makeGame({ app_id: 99 })] });

      const loading = Array.from(el.querySelectorAll<HTMLImageElement>('.game-image img'))
        .map(i => i.loading ?? i.getAttribute('loading')); // jsdom does not know the property
      expect(loading).toEqual([...Array(9).fill('eager'), ...Array(4).fill('lazy')]);
    });

    describe('from the last visit', () => {
      function createWithStored(): void {
        const token = jwtExpiringIn(3600);
        localStorage.setItem(TOKEN_KEY, token);
        storeGames(token, {
          pinned_games: [makeGame({ app_id: 1, name: 'Old name', max_players: 8 }), makeGame({ app_id: 2, name: 'Unpinned since' })],
          highlighted_app_ids: [1],
          player_highlight: { primary: 8, secondary: 4 },
        });
        create();
      }

      it('shows them before any answer and then replaces them in place', () => {
        createWithStored();
        expect(names('.pinned-section')).toEqual(['Old name', 'Unpinned since']);
        expect(el.querySelector('.pinned-section .highlighted .player-band')!.textContent).toBe('Platz für alle 8');
        expect(el.querySelector('.loading')).not.toBeNull(); // the other games are still on their way
        const card = el.querySelector('.game-card');

        flushUsers();
        flushGames({ pinned_games: [makeGame({ app_id: 1, name: 'New name' })], all_games: [makeGame({ app_id: 3, name: 'Other' })], highlighted_app_ids: [] });

        expect(names('.games-section')).toEqual(['New name', 'Other']);
        expect(el.querySelector('.game-card')).toBe(card);
        expect(el.querySelector('.highlighted')).toBeNull();
        expect(el.querySelector('.loading')).toBeNull();
      });

      it('keeps them on screen when the request fails', () => {
        createWithStored();
        flushUsers();
        http.expectOne(`${API}/games`).flush({}, { status: 500, statusText: 'Server Error' });
        fixture.detectChanges();

        expect(names('.pinned-section')).toHaveLength(2);
        expect(el.querySelector('.error')).not.toBeNull();
      });
    });
  });

  it('shows owner names as soon as the users arrive after the games', () => {
    create();
    flushGames({ all_games: [makeGame({ owners: ['S-ALICE'] })] });
    expect(el.querySelector('.tooltip-owner')!.textContent).toBe('S-ALICE');

    flushUsers();
    fixture.detectChanges();
    expect(el.querySelector('.tooltip-owner')!.textContent).toBe('Alice');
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

  describe('player count band', () => {
    const LEVELS = { primary: 8, secondary: 4 };

    function bands(section = ''): (string | null)[] {
      return Array.from(el.querySelectorAll(`${section} .game-card`)).map(card => {
        const band = card.querySelector('.player-band');
        return band && `${band.classList.contains('primary') ? 'primary' : 'secondary'}: ${band.textContent}`;
      });
    }

    function render(counts: (number | undefined)[], player_highlight?: { primary: number; secondary: number }): void {
      create();
      flushUsers();
      flushGames({ all_games: counts.map((max_players, i) => makeGame({ app_id: i + 1, max_players })), player_highlight });
    }

    it('marks games by the levels of the server', () => {
      render([32, 8, 7, 4, 3, 0, undefined], LEVELS);
      expect(bands()).toEqual([
        'primary: Platz für alle 8', 'primary: Platz für alle 8',
        'secondary: Platz für 7', 'secondary: Platz für 4',
        null, null, null,
      ]);
    });

    it.each([
      ['both levels off', { primary: 0, secondary: 0 }, [null, null]],
      ['only the primary level', { primary: 8, secondary: 0 }, ['primary: Platz für alle 8', null]],
      ['only the secondary level', { primary: 0, secondary: 4 }, ['secondary: Platz für 8', 'secondary: Platz für 4']],
      ['no levels from the server', undefined, [null, null]],
    ])('handles %s', (_, levels, expected) => {
      render([8, 4], levels);
      expect(bands()).toEqual(expected);
    });

    it('marks pinned games and follows changed levels on a quiet reload', () => {
      const games = { pinned_games: [makeGame({ app_id: 1, max_players: 8 })], all_games: [] };
      create();
      flushUsers();
      flushGames({ ...games, player_highlight: LEVELS });
      expect(bands('.pinned-section')).toEqual(['primary: Platz für alle 8']);

      ws.gamesSyncComplete$.next({ message: 'done', total_games: 1 });
      flushGames({ ...games, player_highlight: { primary: 10, secondary: 4 } });
      expect(bands('.pinned-section')).toEqual(['secondary: Platz für 8']);
    });
  });

  describe('highlights', () => {
    const HIGHLIGHT_730 = `${API}/admin/games/730/highlight`;

    function render(admin: boolean, highlighted?: number[] | null): void {
      vi.spyOn(TestBed.inject(AuthService), 'user').mockReturnValue(makeCurrentUser({ is_admin: admin }));
      create();
      flushUsers();
      flushGames({
        pinned_games: [makeGame({ app_id: 730 })],
        all_games: [makeGame({ app_id: 440 }), makeGame({ app_id: 570 })],
        highlighted_app_ids: highlighted,
      });
    }

    /** Per card, in page order (730, 440, 570): is it highlighted, with sparks? */
    function state(): boolean[] {
      return Array.from(el.querySelectorAll('.game-slot')).map(slot => {
        const highlighted = slot.querySelector('.game-card')!.classList.contains('highlighted');
        expect(slot.querySelector('app-spark-border') !== null).toBe(highlighted);
        return highlighted;
      });
    }

    const toggles = () => Array.from(el.querySelectorAll<HTMLButtonElement>('.highlight-toggle'));

    it('shows several highlighted games to players, without a button', () => {
      render(false, [730, 570]);
      expect(state()).toEqual([true, false, true]);
      expect(toggles()).toHaveLength(0);
    });

    it('follows changes pushed by the server', () => {
      render(false, []);
      ws.gamesHighlight$.next({ highlighted_app_ids: [440] });
      fixture.detectChanges();
      expect(state()).toEqual([false, true, false]);

      ws.gamesHighlight$.next({ highlighted_app_ids: [] });
      fixture.detectChanges();
      expect(state()).toEqual([false, false, false]);
    });

    it('keeps the highlights when a reload does not know them', () => {
      render(false, [730]);
      ws.gamesSyncComplete$.next({ message: 'done', total_games: 1 });
      flushGames({ pinned_games: [makeGame({ app_id: 730 })], highlighted_app_ids: null });
      expect(state()).toEqual([true]);
    });

    it('lets an admin switch a highlight on and off without opening the store', () => {
      const open = vi.spyOn(window, 'open').mockReturnValue(null);
      render(true, []);

      for (const on of [true, false]) {
        toggles()[0].click();
        fixture.detectChanges();
        expect(toggles()[0].disabled).toBe(true);

        const req = http.expectOne(HIGHLIGHT_730);
        expect(req.request.method).toBe('PUT');
        expect(req.request.body).toEqual({ highlighted: on });
        req.flush({ highlighted_app_ids: on ? [730] : [] });
        fixture.detectChanges();

        expect(state()).toEqual([on, false, false]);
        expect(toggles()[0].disabled).toBe(false);
        expect(toggles()[0].getAttribute('aria-pressed')).toBe(String(on));
      }
      expect(open).not.toHaveBeenCalled();
    });

    it('reports other errors and keeps the state', () => {
      const error = vi.spyOn(TestBed.inject(NotificationService), 'error');
      render(true, [730]);
      toggles()[0].click();
      http.expectOne(HIGHLIGHT_730).flush({}, { status: 404, statusText: 'Not Found' });
      fixture.detectChanges();

      expect(error).toHaveBeenCalledOnce();
      expect(state()).toEqual([true, false, false]);
      expect(toggles()[0].disabled).toBe(false);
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
