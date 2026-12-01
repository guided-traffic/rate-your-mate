import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { PlayerRanking, RankingService } from './ranking.service';
import { API, makeUser } from '../../testing/fixtures';

describe('RankingService', () => {
  let service: RankingService;
  let http: HttpTestingController;

  const myRank: PlayerRanking = { user: makeUser({ id: 1 }), total_score: 8, net_votes: 6, bonus_points: 2, rank: 3 };

  beforeEach(() => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(RankingService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    http.verify();
    vi.restoreAllMocks();
  });

  it('starts inactive with 10 votes missing until ranking', () => {
    expect(service.isRankingActive()).toBe(false);
    expect(service.rank()).toBeNull();
    expect(service.rankDisplay()).toBeNull();
    expect(service.votesUntilRanking()).toBe(10);
  });

  it('loadMyRanking maps GET /ranking/me into the signals', () => {
    service.loadMyRanking();
    expect(service.isLoading()).toBe(true);

    http.expectOne({ url: `${API}/ranking/me`, method: 'GET' }).flush({
      rank: myRank, total_votes: 25, min_votes_for_ranking: 20, ranking_active: true,
    });

    expect(service.isLoading()).toBe(false);
    expect(service.rank()).toEqual(myRank);
    expect(service.rankDisplay()).toBe(3);
    expect(service.votesUntilRanking()).toBe(0);
  });

  it('shows no rank while the ranking is inactive, even if a rank is returned', () => {
    service.loadMyRanking();
    http.expectOne(`${API}/ranking/me`).flush({
      rank: myRank, total_votes: 4, min_votes_for_ranking: 10, ranking_active: false,
    });

    expect(service.rankDisplay()).toBeNull();
    expect(service.votesUntilRanking()).toBe(6);
  });

  it('shows no rank when the ranking is active but the user has none', () => {
    service.loadMyRanking();
    http.expectOne(`${API}/ranking/me`).flush({
      rank: null, total_votes: 30, min_votes_for_ranking: 10, ranking_active: true,
    });

    expect(service.rankDisplay()).toBeNull();
  });

  it('clears the loading flag and keeps previous data when loading fails', () => {
    service.loadMyRanking();
    http.expectOne(`${API}/ranking/me`).flush({
      rank: myRank, total_votes: 25, min_votes_for_ranking: 20, ranking_active: true,
    });

    service.refresh();
    http.expectOne(`${API}/ranking/me`).flush({}, { status: 500, statusText: 'Server Error' });

    expect(service.isLoading()).toBe(false);
    expect(service.rankDisplay()).toBe(3);
  });

  it('loadGlobalRanking resolves with the response and updates the vote counters', async () => {
    const promise = service.loadGlobalRanking();
    const body = { rankings: [myRank], total_votes: 3, min_votes_for_ranking: 5, ranking_active: false };
    http.expectOne({ url: `${API}/ranking`, method: 'GET' }).flush(body);

    await expect(promise).resolves.toEqual(body);
    expect(service.votesUntilRanking()).toBe(2);
    expect(service.isRankingActive()).toBe(false);
  });

  it('loadGlobalRanking rejects when the request fails', async () => {
    const promise = service.loadGlobalRanking();
    http.expectOne(`${API}/ranking`).flush({}, { status: 503, statusText: 'Unavailable' });

    await expect(promise).rejects.toMatchObject({ status: 503 });
  });
});
