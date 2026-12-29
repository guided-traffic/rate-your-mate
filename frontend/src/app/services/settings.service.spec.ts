import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { SettingsService } from './settings.service';
import { API } from '../../testing/fixtures';
import { Settings } from '../models/settings.model';

describe('SettingsService', () => {
  let service: SettingsService;
  let http: HttpTestingController;

  const settings: Settings = {
    credit_interval_minutes: 10,
    credit_max: 10,
    voting_paused: true,
    vote_visibility_mode: 'user_choice',
    min_votes_for_ranking: 10,
    negative_voting_disabled: true,
    countdown_target: '2026-12-24T18:00:00Z',
  };

  beforeEach(() => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    service = TestBed.inject(SettingsService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    http.verify();
    vi.restoreAllMocks();
  });

  function flushVotingStatus(body: object): void {
    const req = http.expectOne(`${API}/voting-status`);
    expect(req.request.method).toBe('GET');
    req.flush(body);
  }

  describe('voting status on startup', () => {
    it('loads GET /voting-status into the global signals', () => {
      flushVotingStatus({
        voting_paused: true, negative_voting_disabled: true, negative_vote_max_points: 2, negative_vote_cost: 4,
        countdown_target: '2026-12-24T18:00:00Z',
      });

      expect(service.negativeVoteMaxPoints()).toBe(2);
      expect(service.negativeVoteCost()).toBe(4);
      expect(service.votingPaused()).toBe(true);
      expect(service.negativeVotingDisabled()).toBe(true);
      expect(service.countdownTarget()).toBe('2026-12-24T18:00:00Z');
      expect(service.currentSettings()).toBeNull();
    });

    it.each([null, '', undefined])('maps countdown_target %s to null', target => {
      flushVotingStatus({ voting_paused: false, negative_voting_disabled: false, countdown_target: target });
      expect(service.countdownTarget()).toBeNull();
    });

    it('keeps the defaults when the request fails', () => {
      http.expectOne(`${API}/voting-status`).flush({}, { status: 500, statusText: 'Server Error' });

      expect(service.votingPaused()).toBe(false);
      expect(service.negativeVotingDisabled()).toBe(false);
      expect(service.negativeVoteMaxPoints()).toBe(1);
      expect(service.negativeVoteCost()).toBe(3);
      expect(service.countdownTarget()).toBeNull();
    });
  });

  describe('admin settings', () => {
    beforeEach(() => flushVotingStatus({ voting_paused: false, negative_voting_disabled: false }));

    it('getSettings stores the settings and syncs the global signals', () => {
      service.getSettings().subscribe();
      http.expectOne({ url: `${API}/admin/settings`, method: 'GET' }).flush(settings);

      expect(service.currentSettings()).toEqual(settings);
      expect(service.votingPaused()).toBe(true);
      expect(service.negativeVotingDisabled()).toBe(true);
      expect(service.countdownTarget()).toBe('2026-12-24T18:00:00Z');
    });

    it('updateSettings sends PUT with the request and applies the returned settings', () => {
      service.updateSettings({ voting_paused: false, countdown_target: '' }).subscribe();
      const req = http.expectOne(`${API}/admin/settings`);
      expect(req.request.method).toBe('PUT');
      expect(req.request.body).toEqual({ voting_paused: false, countdown_target: '' });
      req.flush({ ...settings, voting_paused: false, countdown_target: null });

      expect(service.votingPaused()).toBe(false);
      expect(service.countdownTarget()).toBeNull();
      expect(service.currentSettings()?.voting_paused).toBe(false);
    });
  });

  describe('applySettingsUpdate', () => {
    beforeEach(() => flushVotingStatus({ voting_paused: true, negative_voting_disabled: true, countdown_target: '2026-12-24T18:00:00Z' }));

    it('only changes the fields that are present', () => {
      service.applySettingsUpdate({ voting_paused: false });

      expect(service.votingPaused()).toBe(false);
      expect(service.negativeVotingDisabled()).toBe(true);
      expect(service.countdownTarget()).toBe('2026-12-24T18:00:00Z');
    });

    it('clears the countdown for an empty or null target', () => {
      service.applySettingsUpdate({ countdown_target: '' });
      expect(service.countdownTarget()).toBeNull();

      service.applySettingsUpdate({ countdown_target: '2027-01-01T00:00:00Z' });
      service.applySettingsUpdate({ countdown_target: null });
      expect(service.countdownTarget()).toBeNull();
    });

    it('does not create admin settings that were never loaded', () => {
      service.applySettingsUpdate({ credit_max: 5 });
      expect(service.currentSettings()).toBeNull();
    });

    it('merges into loaded admin settings', () => {
      service.getSettings().subscribe();
      http.expectOne(`${API}/admin/settings`).flush(settings);

      service.applySettingsUpdate({ credit_max: 5, vote_visibility_mode: 'all_secret' });

      expect(service.currentSettings()).toEqual({ ...settings, credit_max: 5, vote_visibility_mode: 'all_secret' });
    });
  });

  describe('voting window', () => {
    const start = '2026-12-28T09:00:00+01:00';
    const end = '2026-12-29T02:00:00+01:00';
    const at = (time: string) => vi.setSystemTime(new Date(time));

    beforeEach(() => vi.useFakeTimers());
    afterEach(() => vi.useRealTimers());

    it('does not limit voting without a window', () => {
      flushVotingStatus({ voting_paused: false, negative_voting_disabled: false });
      expect(service.votingWindow()).toBeNull();
      expect(service.outsideVotingWindow()).toBe(false);
      expect(service.votingClosed()).toBe(false);
      expect(service.votingWindowText()).toBe('');
    });

    it('opens at the start and closes at the end without a reload', () => {
      at('2026-12-28T08:59:00+01:00');
      flushVotingStatus({ voting_paused: false, negative_voting_disabled: false, voting_start: start, voting_end: end });
      expect(service.votingClosed()).toBe(true);

      vi.advanceTimersByTime(60_000);
      expect(service.votingClosed()).toBe(false);

      vi.advanceTimersByTime(17 * 3600_000 - 1);
      expect(service.votingClosed()).toBe(false);
      vi.advanceTimersByTime(1);
      expect(service.votingClosed()).toBe(true);
    });

    it('waits for a start further away than setTimeout can count', () => {
      at('2026-10-01T09:00:00+01:00');
      flushVotingStatus({ voting_paused: false, negative_voting_disabled: false, voting_start: start, voting_end: end });

      vi.advanceTimersByTime(87 * 24 * 3600_000);
      expect(service.outsideVotingWindow()).toBe(true);
      vi.advanceTimersByTime(24 * 3600_000);
      expect(service.outsideVotingWindow()).toBe(false);
    });

    it('follows WebSocket updates; an update without the window keeps it', () => {
      at('2026-12-29T10:00:00+01:00');
      flushVotingStatus({ voting_paused: false, negative_voting_disabled: false });

      service.applySettingsUpdate({ voting_start: start, voting_end: end });
      expect(service.outsideVotingWindow()).toBe(true);
      service.applySettingsUpdate({ voting_paused: false });
      expect(service.outsideVotingWindow()).toBe(true);
      service.applySettingsUpdate({ voting_start: null, voting_end: null });
      expect(service.outsideVotingWindow()).toBe(false);
    });

    it('is closed while paused inside the window', () => {
      at('2026-12-28T12:00:00+01:00');
      flushVotingStatus({ voting_paused: true, negative_voting_disabled: false, voting_start: start, voting_end: end });
      expect(service.outsideVotingWindow()).toBe(false);
      expect(service.votingClosed()).toBe(true);
    });
  });

  describe('endpoints', () => {
    beforeEach(() => flushVotingStatus({ voting_paused: false, negative_voting_disabled: false }));

    it.each([
      ['getPublicCountdown', [], 'GET', '/countdown', null],
      ['checkAdminPasswordRequired', [], 'GET', '/admin/password-required', null],
      ['verifyAdminPassword', ['s3cret'], 'POST', '/admin/verify-password', { password: 's3cret' }],
      ['resetAllCredits', [], 'POST', '/admin/credits/reset', {}],
      ['giveEveryoneCredit', [], 'POST', '/admin/credits/give', {}],
      ['deleteAllVotes', [], 'POST', '/admin/votes/delete-all', {}],
      ['getAllUsers', [], 'GET', '/admin/users', null],
      ['getBannedUsers', [], 'GET', '/admin/users/banned', null],
      ['kickUser', [7, 'afk'], 'POST', '/admin/users/7/kick', { reason: 'afk' }],
      ['banUser', [8, 'cheating'], 'POST', '/admin/users/8/ban', { reason: 'cheating' }],
      ['banUser', [8], 'POST', '/admin/users/8/ban', { reason: undefined }],
      ['unbanUser', ['76561198000000001'], 'POST', '/admin/users/unban/76561198000000001', {}],
    ] as const)('%s(%j) sends %s %s', (method, args, verb, path, body) => {
      let result: unknown;
      const call = service[method] as (...a: unknown[]) => import('rxjs').Observable<unknown>;
      call.apply(service, [...args]).subscribe(r => (result = r));

      const req = http.expectOne(`${API}${path}`);
      expect(req.request.method).toBe(verb);
      expect(req.request.body).toEqual(body);
      req.flush({ ok: true });
      expect(result).toEqual({ ok: true });
    });
  });
});
