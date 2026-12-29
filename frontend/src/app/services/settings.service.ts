import { Injectable, signal, computed, inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { Observable, tap } from 'rxjs';
import { environment } from '../../environments/environment';
import { Settings, UpdateSettingsRequest, CreditActionResponse } from '../models/settings.model';
import { AdminPasswordService } from '../pages/admin/admin-password.service';

export interface VotingStatusResponse {
  voting_paused: boolean;
  negative_voting_disabled: boolean;
  negative_vote_max_points: number;
  negative_vote_cost: number; // credits per point
  countdown_target?: string | null; // RFC3339 formatted time, null if not set
  voting_start?: string | null; // RFC3339, null if voting is not limited to a time window
  voting_end?: string | null;
}

export interface AdminPasswordRequiredResponse {
  password_required: boolean;
}

export interface VerifyAdminPasswordResponse {
  valid: boolean;
  password_required: boolean;
  error?: string;
}

export interface AdminUserInfo {
  id: number;
  steam_id: string;
  username: string;
  avatar_small: string;
  created_at: string;
}

export interface BannedUser {
  id: number;
  steam_id: string;
  username: string;
  reason: string;
  banned_by: string;
  banned_at: string;
}

export interface KickBanResponse {
  message: string;
  username: string;
}

/** Voting is possible from start (inclusive) to end (exclusive), as RFC3339. */
export interface VotingWindow {
  start: string;
  end: string;
}

/** Longest delay setTimeout can handle; a longer one fires at once. */
const MAX_TIMEOUT_MS = 2 ** 31 - 1;

@Injectable({
  providedIn: 'root'
})
export class SettingsService {
  // Adds the admin password (when one was entered) to admin requests
  private adminPassword = inject(AdminPasswordService);

  private settings = signal<Settings | null>(null);
  readonly currentSettings = this.settings.asReadonly();

  // Global voting paused state (can be set via WebSocket before admin loads settings)
  private votingPausedSignal = signal(false);
  readonly votingPaused = this.votingPausedSignal.asReadonly();

  // Global negative voting disabled state
  private negativeVotingDisabledSignal = signal(false);
  readonly negativeVotingDisabled = this.negativeVotingDisabledSignal.asReadonly();

  // Limits of negative votes, fixed by the deployment. The initial values are
  // the backend defaults.
  private negativeVoteMaxPointsSignal = signal(1);
  readonly negativeVoteMaxPoints = this.negativeVoteMaxPointsSignal.asReadonly();
  private negativeVoteCostSignal = signal(3);
  readonly negativeVoteCost = this.negativeVoteCostSignal.asReadonly();

  // Countdown target (RFC3339 formatted time, null if not set)
  private countdownTargetSignal = signal<string | null>(null);
  readonly countdownTarget = this.countdownTargetSignal.asReadonly();

  // Voting time of the LAN party, null if voting is always possible
  private votingWindowSignal = signal<VotingWindow | null>(null);
  readonly votingWindow = this.votingWindowSignal.asReadonly();
  private votingWindowTimer?: ReturnType<typeof setTimeout>;
  // Updated whenever the window changes, opens or closes
  private votingWindowNow = signal(Date.now());

  readonly outsideVotingWindow = computed(() => {
    const window = this.votingWindowSignal();
    if (!window) return false;
    const now = this.votingWindowNow();
    return now < Date.parse(window.start) || now >= Date.parse(window.end);
  });

  /** Nobody can vote, and no credits are earned. */
  readonly votingClosed = computed(() => this.votingPausedSignal() || this.outsideVotingWindow());

  /** The voting time for display, e.g. "28.12.2026, 09:00 bis 29.12.2026, 02:00 Uhr". */
  readonly votingWindowText = computed(() => {
    const window = this.votingWindowSignal();
    if (!window) return '';
    const format = (time: string) => new Date(time).toLocaleString('de-DE', {
      day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit',
    });
    return `${format(window.start)} bis ${format(window.end)} Uhr`;
  });

  constructor(private http: HttpClient) {
    // Load voting status on service init
    this.loadVotingStatus();
  }

  // Load voting status (accessible to all authenticated users)
  loadVotingStatus(): void {
    this.http.get<VotingStatusResponse>(`${environment.apiUrl}/voting-status`).subscribe({
      next: (response) => {
        this.votingPausedSignal.set(response.voting_paused);
        this.negativeVotingDisabledSignal.set(response.negative_voting_disabled);
        this.negativeVoteMaxPointsSignal.set(response.negative_vote_max_points ?? 1);
        this.negativeVoteCostSignal.set(response.negative_vote_cost ?? 3);
        this.countdownTargetSignal.set(response.countdown_target || null);
        this.setVotingWindow(response.voting_start, response.voting_end);
      },
      error: (err) => {
        console.error('Failed to load voting status:', err);
      }
    });
  }

  // Load countdown for public access (no auth required) - returns Observable
  getPublicCountdown(): Observable<{ countdown_target?: string | null }> {
    return this.http.get<{ countdown_target?: string | null }>(`${environment.apiUrl}/countdown`);
  }

  // Check if admin password is required
  checkAdminPasswordRequired(): Observable<AdminPasswordRequiredResponse> {
    return this.http.get<AdminPasswordRequiredResponse>(`${environment.apiUrl}/admin/password-required`);
  }

  // Verify admin password
  verifyAdminPassword(password: string): Observable<VerifyAdminPasswordResponse> {
    return this.http.post<VerifyAdminPasswordResponse>(`${environment.apiUrl}/admin/verify-password`, { password });
  }

  getSettings(): Observable<Settings> {
    return this.http.get<Settings>(`${environment.apiUrl}/admin/settings`, this.adminPassword.options()).pipe(
      tap(settings => {
        this.settings.set(settings);
        this.votingPausedSignal.set(settings.voting_paused);
        this.negativeVotingDisabledSignal.set(settings.negative_voting_disabled);
        this.countdownTargetSignal.set(settings.countdown_target || null);
        this.setVotingWindow(settings.voting_start, settings.voting_end);
      })
    );
  }

  updateSettings(request: UpdateSettingsRequest): Observable<Settings> {
    return this.http.put<Settings>(`${environment.apiUrl}/admin/settings`, request, this.adminPassword.options()).pipe(
      tap(settings => {
        this.settings.set(settings);
        this.votingPausedSignal.set(settings.voting_paused);
        this.negativeVotingDisabledSignal.set(settings.negative_voting_disabled);
        this.countdownTargetSignal.set(settings.countdown_target || null);
        this.setVotingWindow(settings.voting_start, settings.voting_end);
      })
    );
  }

  resetAllCredits(): Observable<CreditActionResponse> {
    return this.http.post<CreditActionResponse>(`${environment.apiUrl}/admin/credits/reset`, {}, this.adminPassword.options());
  }

  giveEveryoneCredit(): Observable<CreditActionResponse> {
    return this.http.post<CreditActionResponse>(`${environment.apiUrl}/admin/credits/give`, {}, this.adminPassword.options());
  }

  deleteAllVotes(): Observable<{ message: string; votes_deleted: number }> {
    return this.http.post<{ message: string; votes_deleted: number }>(`${environment.apiUrl}/admin/votes/delete-all`, {}, this.adminPassword.options());
  }

  // User management
  getAllUsers(): Observable<{ users: AdminUserInfo[] }> {
    return this.http.get<{ users: AdminUserInfo[] }>(`${environment.apiUrl}/admin/users`, this.adminPassword.options());
  }

  getBannedUsers(): Observable<{ banned_users: BannedUser[] }> {
    return this.http.get<{ banned_users: BannedUser[] }>(`${environment.apiUrl}/admin/users/banned`, this.adminPassword.options());
  }

  kickUser(userId: number, reason?: string): Observable<KickBanResponse> {
    return this.http.post<KickBanResponse>(`${environment.apiUrl}/admin/users/${userId}/kick`, { reason }, this.adminPassword.options());
  }

  banUser(userId: number, reason?: string): Observable<KickBanResponse> {
    return this.http.post<KickBanResponse>(`${environment.apiUrl}/admin/users/${userId}/ban`, { reason }, this.adminPassword.options());
  }

  unbanUser(steamId: string): Observable<KickBanResponse> {
    return this.http.post<KickBanResponse>(`${environment.apiUrl}/admin/users/unban/${steamId}`, {}, this.adminPassword.options());
  }

  private setVotingWindow(start?: string | null, end?: string | null): void {
    this.votingWindowSignal.set(start && end ? { start, end } : null);
    this.watchVotingWindow();
  }

  // Re-evaluates outsideVotingWindow now and when the window opens or closes
  private watchVotingWindow(): void {
    clearTimeout(this.votingWindowTimer);
    const now = Date.now();
    this.votingWindowNow.set(now);
    const window = this.votingWindowSignal();
    if (!window) return;
    const next = [Date.parse(window.start), Date.parse(window.end)].find(time => time > now);
    if (next !== undefined) {
      this.votingWindowTimer = setTimeout(() => this.watchVotingWindow(), Math.min(next - now, MAX_TIMEOUT_MS));
    }
  }

  // Called by WebSocket service when settings are updated
  applySettingsUpdate(settings: Partial<Settings>): void {
    if (settings.voting_paused !== undefined) {
      this.votingPausedSignal.set(settings.voting_paused);
    }
    if (settings.negative_voting_disabled !== undefined) {
      this.negativeVotingDisabledSignal.set(settings.negative_voting_disabled);
    }
    if (settings.countdown_target !== undefined) {
      this.countdownTargetSignal.set(settings.countdown_target || null);
    }
    if (settings.voting_start !== undefined && settings.voting_end !== undefined) {
      this.setVotingWindow(settings.voting_start, settings.voting_end);
    }
    const current = this.settings();
    if (current) {
      this.settings.set({ ...current, ...settings });
    }
  }
}
