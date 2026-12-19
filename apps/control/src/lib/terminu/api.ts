// Ref: .jeos/specs/2026-12-19-control-agent-console.md
// REST client for the Terminu deployment. Auth is the operator's own
// Terminu session cookie — same-site subdomains (control.japa.to →
// shell.japa.to) carry SameSite=Lax cookies on credentialed fetches, so
// there is no token bridging anywhere in this design. A 401 means the
// operator simply is not logged into the Terminu deployment and the UI
// must say so honestly with a link, never paper over it.

import type { TerminuProfile, TerminuSession } from './types';

export type TerminuResult<T> =
	| { ok: true; data: T }
	| { ok: false; status: number; error: string };

async function terminuFetch<T>(
	origin: string,
	path: string,
	opts: { method?: string; body?: unknown } = {}
): Promise<TerminuResult<T>> {
	try {
		const res = await fetch(`${origin}${path}`, {
			method: opts.method ?? 'GET',
			credentials: 'include',
			headers: opts.body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
			body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined
		});
		if (!res.ok) {
			let message = `HTTP ${res.status}`;
			try {
				const body = await res.json();
				if (body?.error?.message) message = body.error.message;
				else if (body?.message) message = body.message;
			} catch {
				/* non-JSON error body */
			}
			return { ok: false, status: res.status, error: message };
		}
		if (res.status === 204) return { ok: true, data: undefined as T };
		// Terminu envelopes every success response uniformly: {"data": ...}
		// — unwrap here so callers see the payload, never the envelope.
		const body = await res.json();
		const payload = body && typeof body === 'object' && 'data' in body ? (body as { data: T }).data : (body as T);
		return { ok: true, data: payload };
	} catch (e) {
		return {
			ok: false,
			status: 0,
			error: e instanceof Error ? e.message : 'network error — the Terminu deployment is unreachable'
		};
	}
}

export function listTerminuSessions(origin: string) {
	return terminuFetch<TerminuSession[]>(origin, '/api/sessions');
}

export function getTerminuSession(origin: string, id: string) {
	return terminuFetch<TerminuSession>(origin, `/api/sessions/${encodeURIComponent(id)}`);
}

export function listTerminuProfiles(origin: string) {
	return terminuFetch<TerminuProfile[]>(origin, '/api/agents/profiles');
}

export interface LaunchOptions {
	resume?: boolean;
	name?: string;
	cwd?: string;
	cols?: number;
	rows?: number;
}

// launchTerminuProfile spawns a session from a launch profile — the only
// argv/env-carrying spawn path Terminu exposes; POST /api/sessions refuses
// argv/env by design so the console never attempts it. The response wraps
// the session record: {session, profile_id, argv}.
export function launchTerminuProfile(origin: string, profileId: number, opts: LaunchOptions = {}) {
	return terminuFetch<{ session: TerminuSession; profile_id: number; argv: string[] }>(origin, '/api/agents/launch', {
		method: 'POST',
		body: { profile_id: profileId, resume: opts.resume ?? true, name: opts.name, cwd: opts.cwd, cols: opts.cols, rows: opts.rows }
	});
}

// spawnTerminuShell is the fallback spawn for when no launch profile is
// configured — a bare named shell the operator starts the agent in by hand.
export function spawnTerminuShell(origin: string, name: string, cwd?: string) {
	return terminuFetch<TerminuSession>(origin, '/api/sessions', {
		method: 'POST',
		body: { target: 'local', name, cwd }
	});
}

export function deleteTerminuSession(origin: string, id: string) {
	return terminuFetch<{ deleted: boolean }>(origin, `/api/sessions/${encodeURIComponent(id)}`, {
		method: 'DELETE'
	});
}

// wsURL converts the Terminu HTTP origin to the websocket URL for a session
// attach — the frame protocol itself lives in session-client.ts.
export function terminuSessionWSURL(origin: string, sessionId: string): string {
	const wsOrigin = origin.replace(/^http/, 'ws');
	return `${wsOrigin}/ws/session/${encodeURIComponent(sessionId)}`;
}
