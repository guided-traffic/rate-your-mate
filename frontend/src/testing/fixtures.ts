// Shared builders for unit tests. Not imported by application code.
import { CurrentUser, User } from '../app/models/user.model';
import { Achievement } from '../app/models/achievement.model';
import { Game } from '../app/models/game.model';
import { Vote } from '../app/models/vote.model';

export const API = 'http://localhost:8080/api/v1';
export const TOKEN_KEY = 'lan_party_token';

function base64UrlEncode(value: string): string {
  // UTF-8 encode, then base64url without padding (as real JWTs are).
  const bytes = new TextEncoder().encode(value);
  let binary = '';
  bytes.forEach(b => (binary += String.fromCharCode(b)));
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

/** Builds an unsigned JWT whose payload is the given object. */
export function makeJwt(payload: Record<string, unknown>): string {
  const header = base64UrlEncode(JSON.stringify({ alg: 'HS256', typ: 'JWT' }));
  return `${header}.${base64UrlEncode(JSON.stringify(payload))}.signature`;
}

/** A JWT that expires `secondsFromNow` seconds after the current (possibly faked) time. */
export function jwtExpiringIn(secondsFromNow: number, extra: Record<string, unknown> = {}): string {
  return makeJwt({ uid: 1, exp: Math.floor(Date.now() / 1000) + secondsFromNow, ...extra });
}

export function makeUser(overrides: Partial<User> = {}): User {
  const id = overrides.id ?? 2;
  return {
    id,
    steam_id: `7656119800000000${id}`,
    username: `player${id}`,
    avatar_url: `https://avatars.example/${id}_full.jpg`,
    avatar_small: `https://avatars.example/${id}.jpg`,
    profile_url: `https://steamcommunity.com/profiles/${id}`,
    ...overrides,
  };
}

export function makeCurrentUser(overrides: Partial<CurrentUser> = {}): CurrentUser {
  return {
    ...makeUser({ id: 1, username: 'me' }),
    credits: 3,
    seconds_until_credit: 120,
    credit_interval_seconds: 600,
    credit_max: 10,
    is_admin: false,
    ...overrides,
  };
}

export function makeAchievement(overrides: Partial<Achievement> = {}): Achievement {
  return {
    id: 'pro-player',
    name: 'Pro Player',
    description: 'Plays like a pro',
    image_url: '/achievements/pro-player.webp',
    is_positive: true,
    ...overrides,
  };
}

export function makeGame(overrides: Partial<Game> = {}): Game {
  return {
    app_id: 730,
    name: 'Counter-Strike 2',
    header_image_url: 'https://cdn.example/730/header.jpg',
    capsule_image_url: 'https://cdn.example/730/capsule.jpg',
    playtime_forever: 0,
    categories: ['Multi-player'],
    owner_count: 1,
    owners: [],
    is_pinned: false,
    is_free: false,
    price_cents: 1499,
    original_cents: 1499,
    discount_percent: 0,
    price_formatted: '14,99€',
    review_score: 90,
    ...overrides,
  };
}

export function makeVote(overrides: Partial<Vote> = {}): Vote {
  const achievement = overrides.achievement ?? makeAchievement();
  return {
    id: 1,
    from_user: makeUser({ id: 2 }),
    to_user: makeUser({ id: 3 }),
    achievement_id: achievement.id,
    achievement,
    points: 1,
    is_secret: false,
    is_invalidated: false,
    created_at: '2026-12-01T12:00:00Z',
    ...overrides,
  };
}
