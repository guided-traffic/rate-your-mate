export interface Game {
  app_id: number;
  name: string;
  header_image_url: string;
  capsule_image_url: string;
  playtime_forever: number;
  categories: string[];
  owner_count: number;
  owners: string[];
  is_pinned: boolean;
  // Price information
  is_free: boolean;
  price_cents: number;
  original_cents: number;
  discount_percent: number;
  price_formatted: string;
  // Review information
  review_score: number; // Percentage of positive reviews (0-100), -1 if not enough reviews
  // Custom metadata (manually curated)
  max_players?: number; // Maximum number of players, 0 or undefined if unknown
}

export interface SyncStatus {
  needs_sync: boolean;
  is_syncing: boolean;
  phase: string;
  current_game: string;
  processed: number;
  total: number;
}

/** Games for at least this many players are marked; 0 turns a level off. */
export interface PlayerHighlight {
  primary: number;
  secondary: number;
}

export interface GamesResponse {
  pinned_games: Game[];
  all_games: Game[];
  highlighted_app_ids?: number[] | null; // null or missing if unknown: keep the current highlights
  player_highlight?: PlayerHighlight;
  sync_status?: SyncStatus;
}

/** The part of the games list that is kept in the browser for the next visit. */
export type StoredGames = Pick<GamesResponse, 'pinned_games' | 'highlighted_app_ids' | 'player_highlight'>;

export interface RefreshMyGamesResponse {
  message: string;
  game_count: number;
  next_refresh_at?: string;
  warning?: string;
}

export interface RefreshMyGamesError {
  error: string;
  remaining_seconds?: number;
  cooldown_ends_at?: string;
}
