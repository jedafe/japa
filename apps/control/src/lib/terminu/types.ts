// Ref: .jeos/specs/2026-12-19-control-agent-console.md
// Wire shapes for the Terminu deployment the console talks to browser-direct.
// Field names mirror Terminu's own contracts (.teos/conventions) exactly —
// never renamed, never invented.

export interface TerminuSession {
	id: string;
	name: string;
	target: string;
	cwd: string;
	shell: string;
	// Terminu's attention-state vocabulary (.teos session-state catalog) —
	// NOT a lifecycle enum: starting/working/waiting-for-input/undetectable/
	// detached are live; done/error are terminal.
	state: 'starting' | 'working' | 'waiting-for-input' | 'undetectable' | 'detached' | 'done' | 'error';
	exit_code?: number | null;
	cols: number;
	rows: number;
	created_at: string;
	detached_at?: string | null;
	ended_at?: string | null;
	tool?: string;
	argv?: string[];
}

export interface TerminuProfile {
	id: number;
	name: string;
	tool: string;
	argv: string[];
	env: Record<string, string>;
	cwd: string;
	shell: string;
	resume_cmd?: string[];
	variants?: { name: string; argv: string[] }[];
}

export type InsertOutcome =
	| { outcome: 'applied'; context?: string }
	| { outcome: 'denied'; reason?: string };

// insertDenialText mirrors Terminu's operator-legible denial vocabulary
// (ADR-015) so a denial reads the same here as it does inside Terminu.
export function insertDenialText(reason: string): string {
	switch (reason) {
		case 'opt_in_off':
			return 'insert is disabled on this Terminu deployment';
		case 'unsupported_target':
			return 'insert is not available for this session target';
		case 'alt_screen_active':
			return 'a full-screen application owns the terminal';
		case 'hidden_input':
			return 'input is hidden (password-style prompt)';
		case 'foreground_not_shell':
			return 'the foreground program is not a shell line editor';
		case 'immediate_key_context':
			return 'the foreground reads keys immediately — insertion is unsafe';
		case 'evidence_unavailable':
			return 'the input context could not be determined';
		case 'classification_busy':
			return 'another insert is still being classified';
		case 'payload_empty':
			return 'nothing to insert';
		case 'payload_too_large':
			return 'the text is too long to insert';
		case 'payload_control_bytes':
			return 'the text contains control bytes';
		case 'payload_invalid_utf8':
			return 'the text is not valid UTF-8';
		case 'unknown_session':
			return 'the session is not owned right now — retry in a moment';
		default:
			return 'insertion denied';
	}
}

// LIVE_STATES mirrors Terminu's own web client exactly — the two must
// never drift or the console's attach/respawn decisions lie.
export const TERMINU_LIVE_STATES = new Set(['starting', 'working', 'waiting-for-input', 'undetectable', 'detached']);

export function isTerminuSessionLive(s: TerminuSession): boolean {
	return TERMINU_LIVE_STATES.has(s.state);
}
