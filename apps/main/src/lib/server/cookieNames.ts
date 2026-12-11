// Ref: japaconnect-engineering/sections/02-authentication-sessions.md
// (environment-scoped cookie names amendment, 2026-12-11).
// Single derivation point for first-party auth cookie names — consumed by
// both auth.js (cookie writes/reads) and api.js (forwarding extraction),
// which cannot import each other without a cycle.
import { PUBLIC_JC_COOKIE_PREFIX } from '$app/env/public';

/**
 * Environment cookie-name prefix: the backend mints auth cookies as
 * `<prefix>_token` / `<prefix>_refresh`, where the prefix isolates
 * environments that share a cookie domain (staging and production both live
 * under .japa.to). Defaults to the historical `jc` — production behavior is
 * unchanged with zero configuration.
 */
const COOKIE_PREFIX = PUBLIC_JC_COOKIE_PREFIX || 'jc';

/** Access token cookie name — read by hooks.server.ts to resolve the session. */
export const SESSION_COOKIE = `${COOKIE_PREFIX}_token`;
/** Refresh token cookie name — set by the backend, forwarded by the SSR proxy. */
export const REFRESH_COOKIE = `${COOKIE_PREFIX}_refresh`;
