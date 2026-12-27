import { clearStoredGames, readStoredGames, storeGames } from './games-store';
import { jwtExpiringIn, makeGame } from '../../testing/fixtures';
import { GamesResponse } from '../models/game.model';

describe('games store', () => {
  // Same payload, other signature: a second login
  const token = jwtExpiringIn(3600);
  const otherToken = token.replace(/signature$/, 'other');
  const response: GamesResponse = {
    pinned_games: [makeGame({ app_id: 1 })],
    all_games: [makeGame({ app_id: 2 })],
    highlighted_app_ids: [1],
    player_highlight: { primary: 8, secondary: 4 },
  };

  beforeEach(() => localStorage.clear());
  afterEach(() => {
    vi.restoreAllMocks();
    localStorage.clear();
  });

  it('returns the pinned part of the list to the same login', () => {
    storeGames(token, response);
    expect(readStoredGames(token)).toEqual({
      pinned_games: response.pinned_games,
      highlighted_app_ids: [1],
      player_highlight: { primary: 8, secondary: 4 },
    });
  });

  it('returns nothing to another login, without a login and after clearing', () => {
    storeGames(token, response);
    expect(readStoredGames(otherToken)).toBeNull();
    expect(readStoredGames(null)).toBeNull();

    clearStoredGames();
    expect(readStoredGames(token)).toBeNull();
  });

  it('does not keep the token itself', () => {
    storeGames(token, response);
    expect(JSON.stringify({ ...localStorage })).not.toContain(token);
  });

  it.each(['{broken', 'null', '{}', '{"login":"signature","games":{"pinned_games":"x"}}'])('ignores the unusable entry %s', entry => {
    storeGames(token, response);
    localStorage.setItem(Object.keys(localStorage)[0], entry);
    expect(readStoredGames(token)).toBeNull();
  });

  it('drops the old list when the new one cannot be stored', () => {
    storeGames(token, response);
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError');
    });
    storeGames(token, response);
    expect(readStoredGames(token)).toBeNull();
  });
});
