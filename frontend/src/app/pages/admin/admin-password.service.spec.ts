import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Observable } from 'rxjs';
import { ADMIN_PASSWORD_HEADER, AdminPasswordService } from './admin-password.service';
import { SettingsService } from '../../services/settings.service';
import { VoteService } from '../../services/vote.service';
import { GameService } from '../../services/game.service';
import { API } from '../../../testing/fixtures';

describe('AdminPasswordService', () => {
  let http: HttpTestingController;
  let password: AdminPasswordService;
  let settings: SettingsService;
  let votes: VoteService;
  let games: GameService;

  beforeEach(() => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    password = TestBed.inject(AdminPasswordService);
    settings = TestBed.inject(SettingsService);
    votes = TestBed.inject(VoteService);
    games = TestBed.inject(GameService);
    http.expectOne(`${API}/voting-status`).flush({ voting_paused: false, negative_voting_disabled: false });
  });

  afterEach(() => {
    http.verify();
    vi.restoreAllMocks();
  });

  // Every admin endpoint behind the backend's password check.
  const adminCalls: [string, () => Observable<unknown>, string][] = [
    ['getSettings', () => settings.getSettings(), '/admin/settings'],
    ['updateSettings', () => settings.updateSettings({ voting_paused: true }), '/admin/settings'],
    ['resetAllCredits', () => settings.resetAllCredits(), '/admin/credits/reset'],
    ['giveEveryoneCredit', () => settings.giveEveryoneCredit(), '/admin/credits/give'],
    ['deleteAllVotes', () => settings.deleteAllVotes(), '/admin/votes/delete-all'],
    ['getAllUsers', () => settings.getAllUsers(), '/admin/users'],
    ['getBannedUsers', () => settings.getBannedUsers(), '/admin/users/banned'],
    ['kickUser', () => settings.kickUser(7), '/admin/users/7/kick'],
    ['banUser', () => settings.banUser(8, 'x'), '/admin/users/8/ban'],
    ['unbanUser', () => settings.unbanUser('76561198000000001'), '/admin/users/unban/76561198000000001'],
    ['toggleInvalidation', () => votes.toggleInvalidation(3), '/admin/votes/3/invalidate'],
    ['invalidateCache', () => games.invalidateCache(), '/admin/games/invalidate-cache'],
  ];

  it.each(adminCalls)('%s sends the entered password', (_name, call, path) => {
    password.set('s3cret');
    call().subscribe();
    const req = http.expectOne(`${API}${path}`);
    expect(req.request.headers.get(ADMIN_PASSWORD_HEADER)).toBe('s3cret');
    req.flush({});
  });

  it.each(adminCalls)('%s sends no password header before one was entered', (_name, call, path) => {
    call().subscribe();
    const req = http.expectOne(`${API}${path}`);
    expect(req.request.headers.has(ADMIN_PASSWORD_HEADER)).toBe(false);
    req.flush({});
  });

  it('keeps the password out of the gate requests', () => {
    password.set('s3cret');
    settings.checkAdminPasswordRequired().subscribe();
    settings.verifyAdminPassword('s3cret').subscribe();
    for (const path of ['/admin/password-required', '/admin/verify-password']) {
      const req = http.expectOne(`${API}${path}`);
      expect(req.request.headers.has(ADMIN_PASSWORD_HEADER)).toBe(false);
      req.flush({});
    }
  });

  it('forgets the password on clear', () => {
    password.set('s3cret');
    password.clear();
    expect(password.options()).toEqual({});
  });
});
