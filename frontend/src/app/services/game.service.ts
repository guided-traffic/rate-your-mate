import { Injectable, inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { Observable, from, map, of, switchMap, tap } from 'rxjs';
import { environment } from '../../environments/environment';
import { GamesResponse, Game, StoredGames, SyncStatus, RefreshMyGamesResponse } from '../models/game.model';
import { GamesHighlightPayload } from '../models/websocket.model';
import { AdminPasswordService } from '../pages/admin/admin-password.service';
import { readStoredGames, storeGames } from './games-store';

const TOKEN_KEY = 'lan_party_token';

declare global {
  interface Window {
    /** The games request index.html sends while the app is still loading; null if it failed. */
    earlyGames?: { token: string; response: Promise<GamesResponse | null> };
  }
}

@Injectable({
  providedIn: 'root'
})
export class GameService {
  private readonly apiBase: string;
  private adminPassword = inject(AdminPasswordService);

  constructor(private http: HttpClient) {
    // Extract base URL (e.g., 'http://localhost:8080' from 'http://localhost:8080/api/v1')
    this.apiBase = environment.apiUrl.replace(/\/api\/v1$/, '');
  }

  getMultiplayerGames(): Observable<GamesResponse> {
    const token = localStorage.getItem(TOKEN_KEY);
    return this.requestGames(token).pipe(
      map(response => this.resolveImageUrls(response)),
      tap(response => {
        // The user may have logged out while the request was running
        if (token && token === localStorage.getItem(TOKEN_KEY)) {
          storeGames(token, response);
        }
      })
    );
  }

  /** The pinned games of this login's last visit, or null. */
  getStoredGames(): StoredGames | null {
    return readStoredGames(localStorage.getItem(TOKEN_KEY));
  }

  private requestGames(token: string | null): Observable<GamesResponse> {
    const request = this.http.get<GamesResponse>(`${environment.apiUrl}/games`);
    const early = window.earlyGames;
    window.earlyGames = undefined; // answers the first call only, later ones want fresh data
    if (!early || early.token !== token) {
      return request;
    }
    return from(early.response).pipe(switchMap(response => response ? of(response) : request));
  }

  refreshGames(): Observable<GamesResponse> {
    return this.http.post<GamesResponse>(`${environment.apiUrl}/games/refresh`, {}).pipe(
      map(response => this.resolveImageUrls(response))
    );
  }

  /**
   * Starts a background sync for game data
   * Progress updates are sent via WebSocket
   */
  startBackgroundSync(): Observable<{ message: string }> {
    return this.http.post<{ message: string }>(`${environment.apiUrl}/games/sync`, {});
  }

  /**
   * Gets the current sync status
   */
  getSyncStatus(): Observable<SyncStatus> {
    return this.http.get<SyncStatus>(`${environment.apiUrl}/games/sync/status`);
  }

  /**
   * Invalidates the database cache (admin only)
   * Forces re-fetch of all game data from Steam on next request
   */
  invalidateCache(): Observable<{ message: string }> {
    return this.http.post<{ message: string }>(`${environment.apiUrl}/admin/games/invalidate-cache`, {}, this.adminPassword.options());
  }

  /**
   * Highlights a game for all players or removes its highlight (admin only).
   * Returns all highlighted games.
   */
  setHighlight(appId: number, highlighted: boolean): Observable<GamesHighlightPayload> {
    return this.http.put<GamesHighlightPayload>(
      `${environment.apiUrl}/admin/games/${appId}/highlight`, { highlighted });
  }

  /**
   * Refresh the current user's game library from Steam
   * Can only be called every 5 minutes
   */
  refreshMyGames(): Observable<RefreshMyGamesResponse> {
    return this.http.post<RefreshMyGamesResponse>(`${environment.apiUrl}/games/refresh-my-games`, {});
  }

  /**
   * Resolves relative image URLs to full URLs
   */
  private resolveImageUrls(response: GamesResponse): GamesResponse {
    const resolveUrl = (url: string | undefined): string | undefined => {
      if (!url) return url;
      // If it's already an absolute URL, keep it
      if (url.startsWith('http://') || url.startsWith('https://')) {
        return url;
      }
      // Otherwise, prepend the API base
      return `${this.apiBase}${url}`;
    };

    const resolveGame = (game: Game): Game => ({
      ...game,
      header_image_url: resolveUrl(game.header_image_url) || game.header_image_url,
      capsule_image_url: resolveUrl(game.capsule_image_url) || game.capsule_image_url
    });

    return {
      ...response,
      pinned_games: response.pinned_games?.map(resolveGame) || [],
      all_games: response.all_games?.map(resolveGame) || []
    };
  }
}
