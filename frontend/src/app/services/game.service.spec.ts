import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { GameService } from './game.service';
import { API, makeGame } from '../../testing/fixtures';
import { GamesResponse } from '../models/game.model';

describe('GameService', () => {
  let service: GameService;
  let http: HttpTestingController;

  beforeEach(() => {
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
