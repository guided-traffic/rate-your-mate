import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { VoteService } from './vote.service';
import { API, makeAchievement, makeUser, makeVote } from '../../testing/fixtures';
import { AchievementLeaderboard, ChampionsResult, Vote } from '../models/vote.model';

describe('VoteService', () => {
  let service: VoteService;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(VoteService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('create posts the vote request unchanged to /votes', () => {
    const request = { to_user_id: 3, achievement_id: 'pro-player', points: 2, is_secret: true, comment: 'gg' };
    let credits: number | undefined;

    service.create(request).subscribe(r => (credits = r.credits));
    const req = http.expectOne(`${API}/votes`);
    expect(req.request.method).toBe('POST');
    expect(req.request.body).toEqual(request);
    req.flush({ vote: makeVote(), credits: 4 });

    expect(credits).toBe(4);
  });

  it.each([
    ['a votes array', { votes: [makeVote({ id: 9 })] }, [9]],
    ['votes: null', { votes: null }, []],
    ['no votes key', {}, []],
  ])('getAll maps %s', (_label, body, ids) => {
    let result: Vote[] | undefined;
    service.getAll().subscribe(v => (result = v));
    http.expectOne({ url: `${API}/votes`, method: 'GET' }).flush(body);
    expect(result?.map(v => v.id)).toEqual(ids);
  });

  it('getTimeline reads the same endpoint as getAll', () => {
    let result: Vote[] | undefined;
    service.getTimeline().subscribe(v => (result = v));
    http.expectOne({ url: `${API}/votes`, method: 'GET' }).flush({ votes: [makeVote({ id: 5 })] });
    expect(result?.[0].id).toBe(5);
  });

  it('getLeaderboard unwraps the leaderboard and defaults to an empty list', () => {
    const entry: AchievementLeaderboard = {
      achievement: makeAchievement(),
      leaders: [{ user: makeUser(), vote_count: 3, rank: 1 }],
    };
    let first: AchievementLeaderboard[] | undefined;
    let second: AchievementLeaderboard[] | undefined;

    service.getLeaderboard().subscribe(l => (first = l));
    http.expectOne(`${API}/leaderboard`).flush({ leaderboard: [entry] });
    service.getLeaderboard().subscribe(l => (second = l));
    http.expectOne(`${API}/leaderboard`).flush({ leaderboard: null });

    expect(first).toEqual([entry]);
    expect(second).toEqual([]);
  });

  it('getChampions unwraps the champions object', () => {
    const champions: ChampionsResult = {
      king: { user: makeUser(), total_score: 12, net_votes: 10, bonus_points: 2, rank: 1 },
      second: null,
      third: null,
    };
    let result: ChampionsResult | undefined;

    service.getChampions().subscribe(c => (result = c));
    http.expectOne(`${API}/champions`).flush({ champions });

    expect(result).toEqual(champions);
  });

  it('toggleInvalidation sends PUT /admin/votes/:id/invalidate', () => {
    let result: unknown;
    service.toggleInvalidation(17).subscribe(r => (result = r));

    const req = http.expectOne(`${API}/admin/votes/17/invalidate`);
    expect(req.request.method).toBe('PUT');
    expect(req.request.body).toEqual({});
    req.flush({ vote_id: 17, is_invalidated: true });

    expect(result).toEqual({ vote_id: 17, is_invalidated: true });
  });
});
