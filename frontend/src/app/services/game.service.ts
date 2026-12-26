import { Injectable, inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { Observable, map } from 'rxjs';
import { environment } from '../../environments/environment';
import { GamesResponse, Game, SyncStatus, RefreshMyGamesResponse } from '../models/game.model';
import { GamesHighlightPayload } from '../models/websocket.model';
import { AdminPasswordService } from '../pages/admin/admin-password.service';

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
    return this.http.get<GamesResponse>(`${environment.apiUrl}/games`).pipe(
      map(response => this.resolveImageUrls(response))
    );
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
      `${environment.apiUrl}/admin/games/${appId}/highlight`, { highlighted }, this.adminPassword.options());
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
