import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { GameService } from './game.service';
import { API, TOKEN_KEY, makeGame } from '../../testing/fixtures';
import { GamesResponse } from '../models/game.model';

describe('GameService', () => {
  let service: GameService;
  let http: HttpTestingController;

  beforeEach(() => {
    localStorage.clear();
    window.earlyGames = undefined;
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(GameService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  describe('image URL resolution', () => {
    function load(body: Partial<GamesResponse>): GamesResponse {
      let result: GamesResponse | undefined;
      service.getMultiplayerGames().subscribe(r => (result = r));
      const req = http.expectOne(`${API}/games`);
      expect(req.request.method).toBe('GET');
      req.flush(body);
      return result!;
    }

    it('prefixes relative image paths with the backend origin (without /api/v1)', () => {
      const result = load({
        pinned_games: [makeGame({ header_image_url: '/api/v1/images/730/header.jpg', capsule_image_url: '/img/c.jpg' })],
        all_games: [makeGame({ app_id: 570, header_image_url: '/api/v1/images/570/header.jpg' })],
      });

      expect(result.pinned_games[0].header_image_url).toBe('http://localhost:8080/api/v1/images/730/header.jpg');
      expect(result.pinned_games[0].capsule_image_url).toBe('http://localhost:8080/img/c.jpg');
      expect(result.all_games[0].header_image_url).toBe('http://localhost:8080/api/v1/images/570/header.jpg');
    });

    it('keeps absolute http and https URLs and empty values unchanged', () => {
      const result = load({
        all_games: [
          makeGame({ header_image_url: 'https://cdn.example/h.jpg', capsule_image_url: 'http://cdn.example/c.jpg' }),
          makeGame({ app_id: 2, header_image_url: '', capsule_image_url: '' }),
        ],
      });

      expect(result.all_games[0].header_image_url).toBe('https://cdn.example/h.jpg');
      expect(result.all_games[0].capsule_image_url).toBe('http://cdn.example/c.jpg');
      expect(result.all_games[1].header_image_url).toBe('');
      expect(result.all_games[1].capsule_image_url).toBe('');
    });

    it('defaults missing game lists to empty arrays and keeps other fields', () => {
      const syncStatus = { needs_sync: true, is_syncing: false, phase: '', current_game: '', processed: 0, total: 0 };
      const result = load({ pinned_games: null as never, sync_status: syncStatus });

      expect(result.pinned_games).toEqual([]);
      expect(result.all_games).toEqual([]);
      expect(result.sync_status).toEqual(syncStatus);
    });

    it('applies the same resolution to POST /games/refresh', () => {
      let result: GamesResponse | undefined;
      service.refreshGames().subscribe(r => (result = r));
      const req = http.expectOne(`${API}/games/refresh`);
      expect(req.request.method).toBe('POST');
      req.flush({ all_games: [makeGame({ header_image_url: '/x.jpg' })] });

      expect(result!.all_games[0].header_image_url).toBe('http://localhost:8080/x.jpg');
      expect(result!.pinned_games).toEqual([]);
    });
  });

  describe('early request of index.html', () => {
    const early = (token: string, games: Partial<GamesResponse> | null) =>
      (window.earlyGames = { token, response: Promise.resolve(games as GamesResponse | null) });

    async function load(): Promise<GamesResponse[]> {
      const results: GamesResponse[] = [];
      service.getMultiplayerGames().subscribe(r => results.push(r));
      await Promise.resolve();
      await Promise.resolve();
      return results;
    }

    it('answers the first call, and only that one', async () => {
      localStorage.setItem(TOKEN_KEY, 'a.b.c');
      early('a.b.c', { pinned_games: [makeGame({ header_image_url: '/x.jpg' })] });

      const [result] = await load();
      expect(result.pinned_games[0].header_image_url).toBe('http://localhost:8080/x.jpg');
      http.expectNone(`${API}/games`);

      await load();
      http.expectOne(`${API}/games`).flush({});
    });

    it('is replaced by a normal request when it failed', async () => {
      localStorage.setItem(TOKEN_KEY, 'a.b.c');
      early('a.b.c', null);

      const results = await load();
      http.expectOne(`${API}/games`).flush({ all_games: [makeGame()] });
      expect(results[0].all_games).toHaveLength(1);
    });

    it('is ignored when it was sent for another login', async () => {
      localStorage.setItem(TOKEN_KEY, 'a.b.c');
      early('x.y.z', { pinned_games: [makeGame()] });

      const results = await load();
      http.expectOne(`${API}/games`).flush({});
      expect(results[0].pinned_games).toEqual([]);
    });
  });

  describe('stored games', () => {
    it('keeps the pinned games of the last answer for the next visit', () => {
      localStorage.setItem(TOKEN_KEY, 'a.b.c');
      expect(service.getStoredGames()).toBeNull();

      service.getMultiplayerGames().subscribe();
      http.expectOne(`${API}/games`).flush({ pinned_games: [makeGame({ app_id: 7 })] });
      expect(service.getStoredGames()!.pinned_games.map(g => g.app_id)).toEqual([7]);
    });

    it.each([['a logout', null], ['a login of somebody else', 'x.y.z']])('stores nothing that arrives after %s', (_, token) => {
      localStorage.setItem(TOKEN_KEY, 'a.b.c');
      service.getMultiplayerGames().subscribe();
      localStorage.clear();
      if (token) localStorage.setItem(TOKEN_KEY, token);

      http.expectOne(`${API}/games`).flush({ pinned_games: [makeGame()] });
      expect(Object.keys(localStorage)).toEqual(token ? [TOKEN_KEY] : []);
    });
  });

  it.each([
    ['startBackgroundSync', 'POST', '/games/sync'],
    ['invalidateCache', 'POST', '/admin/games/invalidate-cache'],
    ['refreshMyGames', 'POST', '/games/refresh-my-games'],
    ['getSyncStatus', 'GET', '/games/sync/status'],
  ] as const)('%s sends %s %s', (method, verb, path) => {
    let result: unknown;
    (service[method]() as import('rxjs').Observable<unknown>).subscribe(r => (result = r));
    const req = http.expectOne(`${API}${path}`);
    expect(req.request.method).toBe(verb);
    if (verb === 'POST') {
      expect(req.request.body).toEqual({});
    }
    req.flush({ message: 'ok' });
    expect(result).toEqual({ message: 'ok' });
  });
});
