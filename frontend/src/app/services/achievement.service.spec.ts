import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { AchievementService } from './achievement.service';
import { API, makeAchievement } from '../../testing/fixtures';
import { Achievement } from '../models/achievement.model';

describe('AchievementService', () => {
  let service: AchievementService;
  let http: HttpTestingController;

  const positive = makeAchievement({ id: 'pro', description: 'Plays like a pro' });
  const negative = makeAchievement({ id: 'rager', description: 'Rage quits', is_positive: false });

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(AchievementService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('has an empty cache before anything was loaded', () => {
    expect(service.getCached('pro')).toBeUndefined();
    expect(service.getDescription('pro')).toBe('');
  });

  it('getAll fills the cache from GET /achievements', () => {
    service.getAll().subscribe();
    const req = http.expectOne(`${API}/achievements`);
    expect(req.request.method).toBe('GET');
    req.flush({ achievements: [positive, negative], positive: [positive], negative: [negative] });

    expect(service.getCached('rager')).toEqual(negative);
    expect(service.getDescription('pro')).toBe('Plays like a pro');
    expect(service.getDescription('unknown')).toBe('');
  });

  it('fetches once and serves later callers (e.g. /rate after app start) from the shared response', () => {
    const body = { achievements: [positive, negative], positive: [positive], negative: [negative] };
    const results: unknown[] = [];

    service.loadCache().subscribe(r => results.push(r));
    service.getAll().subscribe(r => results.push(r)); // while the first request is in flight
    http.expectOne(`${API}/achievements`).flush(body);
    service.getAll().subscribe(r => results.push(r)); // after it completed

    http.expectNone(`${API}/achievements`);
    expect(results).toEqual([body, body, body]);
  });

  it('retries on the next call after a failed load', () => {
    let failed = false;
    service.getAll().subscribe({ error: () => (failed = true) });
    http.expectOne(`${API}/achievements`).flush({}, { status: 500, statusText: 'Server Error' });
    expect(failed).toBe(true);

    service.getAll().subscribe();
    http.expectOne(`${API}/achievements`).flush({ achievements: [negative], positive: [], negative: [negative] });
    expect(service.getDescription('rager')).toBe('Rage quits');
  });

  it('loadCache fills the cache once subscribed', () => {
    service.loadCache().subscribe();
    http.expectOne(`${API}/achievements`).flush({ achievements: [negative], positive: [], negative: [negative] });

    expect(service.getDescription('rager')).toBe('Rage quits');
  });

  it('getById unwraps the achievement from GET /achievements/:id', () => {
    let result: Achievement | undefined;
    service.getById('pro').subscribe(a => (result = a));
    http.expectOne(`${API}/achievements/pro`).flush({ achievement: positive });

    expect(result).toEqual(positive);
  });
});
