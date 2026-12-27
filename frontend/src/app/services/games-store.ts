import { StoredGames } from '../models/game.model';

const GAMES_KEY = 'rym_pinned_games';

/**
 * Keeps the pinned games of the last visit in localStorage, so that the games
 * page can show them before any request is answered.
 *
 * An entry belongs to one login: it carries the signature of that login's token
 * and is ignored for any other. AuthService clears it together with the token.
 */
export function storeGames(token: string, games: StoredGames): void {
  const { pinned_games, highlighted_app_ids, player_highlight } = games;
  try {
    localStorage.setItem(GAMES_KEY, JSON.stringify({
      login: loginOf(token), games: { pinned_games, highlighted_app_ids, player_highlight },
    }));
  } catch {
    clearStoredGames(); // storage full: better nothing than an old list
  }
}

export function readStoredGames(token: string | null): StoredGames | null {
  if (!token) return null;
  try {
    const entry = JSON.parse(localStorage.getItem(GAMES_KEY) ?? 'null');
    return entry?.login === loginOf(token) && Array.isArray(entry.games?.pinned_games) ? entry.games : null;
  } catch {
    return null;
  }
}

export function clearStoredGames(): void {
  localStorage.removeItem(GAMES_KEY);
}

function loginOf(token: string): string {
  return token.slice(token.lastIndexOf('.') + 1);
}
