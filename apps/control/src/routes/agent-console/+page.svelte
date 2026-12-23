<script lang="ts">
	// Ref: .jeos/specs/2026-12-19-control-agent-console.md
	// Operator agent console: a live Terminu CLI-agent session embedded
	// beside platform state. State-first dispatch — the platform writes
	// the work as a console_jobs row, the terminal carries only the
	// one-line kickoff, and the agent pulls everything else through its
	// own MCP tools. Context never travels through the PTY.
	import { api, apiList } from '#lib/api.js';
	import { PUBLIC_JC_ADMIN_URL } from '$app/env/public';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import TerminalPane from '#lib/components/console/TerminalPane.svelte';
	import DispatchComposer from '#lib/components/console/DispatchComposer.svelte';
	import type { ConsoleWorkflow } from '#lib/components/console/DispatchComposer.svelte';
	import DispatchDialog from '#lib/components/console/DispatchDialog.svelte';
	import type { ConsoleJob } from '#lib/components/console/DispatchDialog.svelte';
	import JobsPanel from '#lib/components/console/JobsPanel.svelte';
	import {
		listTerminuSessions,
		listTerminuProfiles,
		launchTerminuProfile,
		spawnTerminuShell,
		terminuSessionWSURL
	} from '#lib/terminu/api.js';
	import { isTerminuSessionLive } from '#lib/terminu/types.js';
	import type { TerminuSession, TerminuProfile } from '#lib/terminu/types.js';
	import { Terminal, RefreshCw, Play, ExternalLink, CircleAlert, BellRing } from 'lucide-svelte';

	const adminUrl = PUBLIC_JC_ADMIN_URL ?? '';

	// ── Japa-side config ────────────────────────────────────────────────
	let workflows = $state<ConsoleWorkflow[]>([]);
	let terminuOrigin = $state('');
	let sessionName = $state('publisher');
	let configError = $state('');

	// ── Terminu session state ───────────────────────────────────────────
	let sessions = $state<TerminuSession[]>([]);
	let profiles = $state<TerminuProfile[]>([]);
	let terminuUnreachable = $state('');
	// Network-level failure (fetch status 0) carries a different meaning in
	// this deployment than a dead host: the shell origin sits behind edge
	// auth whose login redirect chain a credentialed cross-origin fetch
	// cannot survive, so an unauthenticated operator sees TypeError, never
	// the 401 the auth-needed banner waits for. The banner must say so.
	let terminuNetworkFailure = $state(false);
	let terminuAuthNeeded = $state(false);
	let selectedSessionId = $state('');
	let launching = $state(false);
	let loadingSessions = $state(false);

	// ── Terminal wiring ─────────────────────────────────────────────────
	let terminalPane = $state<TerminalPane | null>(null);
	let terminalConnected = $state(false);
	let attentionPrompt = $state<{ kind: string; title: string } | null>(null);

	// ── Dispatch flow ───────────────────────────────────────────────────
	let dispatchJob = $state<ConsoleJob | null>(null);
	let jobsPanel = $state<JobsPanel | null>(null);

	// ── Platform pulse ──────────────────────────────────────────────────
	let hitlPending = $state<number | null>(null);
	let inReviewCount = $state<number | null>(null);
	let studioActive = $state<number | null>(null);

	const liveSessions = $derived(sessions.filter((s) => isTerminuSessionLive(s)));
	const selectedSession = $derived(sessions.find((s) => s.id === selectedSessionId) ?? null);
	const wsUrl = $derived(
		terminuOrigin && selectedSessionId ? terminuSessionWSURL(terminuOrigin, selectedSessionId) : ''
	);
	const publisherProfile = $derived(
		profiles.find((p) => p.name.toLowerCase().includes('publisher')) ?? profiles[0] ?? null
	);

	async function loadConfig() {
		const [wfRes, cfgRes] = await Promise.all([
			api<ConsoleWorkflow[]>('/control/console-workflows'),
			api<{ terminu_origin: string; session_name: string }>('/control/console-config')
		]);
		if (wfRes.ok) {
			workflows = Array.isArray(wfRes.data) ? wfRes.data : [];
		} else {
			configError = wfRes.error;
		}
		if (cfgRes.ok) {
			if (cfgRes.data.terminu_origin) terminuOrigin = cfgRes.data.terminu_origin.replace(/\/$/, '');
			if (cfgRes.data.session_name) sessionName = cfgRes.data.session_name;
		} else {
			configError = cfgRes.error;
		}
	}

	async function loadTerminuState(quiet = false) {
		if (!terminuOrigin) return;
		if (!quiet) loadingSessions = true;
		try {
			const [sRes, pRes] = await Promise.all([
				listTerminuSessions(terminuOrigin),
				listTerminuProfiles(terminuOrigin)
			]);
			if (!sRes.ok) {
				if (sRes.status === 401 || sRes.status === 403) {
					terminuAuthNeeded = true;
					terminuUnreachable = '';
					terminuNetworkFailure = false;
				} else {
					terminuUnreachable = sRes.error;
					terminuNetworkFailure = sRes.status === 0;
					terminuAuthNeeded = false;
				}
				return;
			}
			terminuAuthNeeded = false;
			terminuUnreachable = '';
			terminuNetworkFailure = false;
			sessions = Array.isArray(sRes.data) ? sRes.data : [];
			if (pRes.ok) profiles = Array.isArray(pRes.data) ? pRes.data : [];

			// Session selection: configured name first, then the operator's
			// last pick, then the first live session. Persisted choice wins
			// only when the session is still alive.
			if (!sessions.some((s) => s.id === selectedSessionId && isTerminuSessionLive(s))) {
				const remembered = typeof localStorage !== 'undefined' ? localStorage.getItem('console.session_id') : null;
				const named = sessions.find((s) => s.name === sessionName && isTerminuSessionLive(s));
				const rememberedLive = remembered ? sessions.find((s) => s.id === remembered && isTerminuSessionLive(s)) : null;
				const firstLive = liveSessions[0] ?? null;
				selectedSessionId = (named ?? rememberedLive ?? firstLive)?.id ?? '';
			}
		} finally {
			loadingSessions = false;
		}
	}

	function selectSession(id: string) {
		selectedSessionId = id;
		try {
			localStorage.setItem('console.session_id', id);
		} catch {
			/* private mode */
		}
	}

	async function launch(useProfile: boolean) {
		if (!terminuOrigin || launching) return;
		launching = true;
		try {
			const res = useProfile && publisherProfile
				? await launchTerminuProfile(terminuOrigin, publisherProfile.id, { resume: true, name: sessionName })
				: await spawnTerminuShell(terminuOrigin, sessionName);
			const spawned = res.ok ? ((res.data as { session?: TerminuSession })?.session ?? (res.data as unknown as TerminuSession)) : null;
			if (spawned?.id) {
				await loadTerminuState(true);
				selectSession(spawned.id);
			} else if (!res.ok) {
				terminuUnreachable = res.error;
				terminuNetworkFailure = res.status === 0;
			}
		} finally {
			launching = false;
		}
	}

	// ── init ────────────────────────────────────────────────────────────
	$effect(() => {
		loadConfig();
	});
	$effect(() => {
		if (!terminuOrigin) return;
		loadTerminuState();
		const id = setInterval(() => loadTerminuState(true), 30_000);
		return () => clearInterval(id);
	});

	// ── platform pulse: counts from the surfaces the agent writes to.
	// Cross-surface reads degrade gracefully — the strip is informational,
	// never a gate.
	$effect(() => {
		const tick = async () => {
			try {
				const r = await apiList<unknown[]>('/ai/hitl/pending?page=1&limit=1');
				if (r.ok) hitlPending = (r.meta?.total as number) ?? (Array.isArray(r.data) ? r.data.length : 0);
			} catch { /* informational */ }
			try {
				const r = await apiList<unknown[]>('/admin/content?status=in_review&page=1&limit=1');
				if (r.ok) inReviewCount = (r.meta?.total as number) ?? (Array.isArray(r.data) ? r.data.length : 0);
			} catch { /* informational */ }
			try {
				// Studio job statuses are queued|generating|draft_ready|… — there
				// is no "running". Active work = queued + generating.
				const [qr, gr] = await Promise.all([
					apiList<unknown[]>('/admin/studio/jobs?status=queued&page=1&limit=1'),
					apiList<unknown[]>('/admin/studio/jobs?status=generating&page=1&limit=1')
				]);
				if (qr.ok || gr.ok) {
					const total = (r: { ok: boolean; meta?: Record<string, unknown>; data?: unknown[] }) =>
						r.ok ? ((r.meta?.total as number) ?? (Array.isArray(r.data) ? r.data.length : 0)) : 0;
					studioActive = total(qr) + total(gr);
				}
			} catch { /* informational */ }
		};
		tick();
		const id = setInterval(tick, 30_000);
		return () => clearInterval(id);
	});
</script>

<PageHeader title="Agent Console" description="CLI-agent publishing session — state-first dispatch into a live Terminu terminal" />

{#if configError}
	<div class="banner error"><CircleAlert size={15} /> console configuration failed to load: {configError}</div>
{/if}

{#if terminuAuthNeeded}
	<div class="banner warn">
		<CircleAlert size={15} />
		<div>
			You are not logged into the Terminu deployment.
			<a href={terminuOrigin} target="_blank" rel="noopener">Open {terminuOrigin} <ExternalLink size={12} /></a>
			and log in — the console uses your own Terminu session cookie, there is nothing else to configure.
		</div>
	</div>
{:else if terminuUnreachable}
	{#if terminuNetworkFailure}
		<div class="banner error">
			<CircleAlert size={15} />
			<div>
				Terminu did not answer ({terminuUnreachable}). In this deployment the shell origin sits behind
				edge login — if you have not signed in there, the login redirect surfaces as this network
				error rather than a 401.
				<a href={terminuOrigin} target="_blank" rel="noopener">Open {terminuOrigin} <ExternalLink size={12} /></a>
				and sign in, then reload — otherwise the Terminu host itself is unreachable.
			</div>
		</div>
	{:else}
		<div class="banner error"><CircleAlert size={15} /> Terminu unreachable: {terminuUnreachable}</div>
	{/if}
{/if}

<div class="session-bar">
	<Terminal size={15} />
	{#if liveSessions.length > 0}
		<select class="input" value={selectedSessionId} onchange={(e) => selectSession(e.currentTarget.value)}>
			{#each liveSessions as s (s.id)}
				<option value={s.id}>{s.name || s.id.slice(0, 8)}{s.tool ? ` (${s.tool})` : ''} — {s.state}</option>
			{/each}
		</select>
		{#if selectedSession}
			<span class="session-meta mono">{selectedSession.cwd || ''}</span>
		{/if}
	{:else if !loadingSessions}
		<span class="no-session">no live session</span>
	{/if}

	{#if attentionPrompt}
		<span class="attention-chip" title={attentionPrompt.title}>
			<BellRing size={13} /> needs you: {attentionPrompt.title}
		</span>
	{/if}

	<button type="button" class="ctl-btn" title="Refresh sessions" onclick={() => loadTerminuState()}>
		<RefreshCw size={13} />
	</button>
	<span class="spacer"></span>

	{#if publisherProfile}
		<button type="button" class="ctl-btn primary" disabled={launching} onclick={() => launch(true)} title="Launch the {publisherProfile.name} profile (resume)">
			<Play size={13} /> {liveSessions.length > 0 ? 'Respawn' : 'Launch'} {publisherProfile.tool || 'agent'}
		</button>
	{/if}
	<button type="button" class="ctl-btn" disabled={launching} onclick={() => launch(false)} title="Spawn a bare shell named {sessionName} — start the agent in it by hand">
		<Play size={13} /> bare shell
	</button>
</div>

<div class="console-grid">
	<div class="terminal-cell">
		{#if wsUrl}
			<TerminalPane
				bind:this={terminalPane}
				{wsUrl}
				sessionId={selectedSessionId}
				onconnectionchange={(c) => (terminalConnected = c)}
				onprompt={(p) => (attentionPrompt = p)}
			/>
		{:else}
			<div class="terminal-empty">
				<Terminal size={32} />
				<p>No session attached. Launch the publisher profile or pick a live session above.</p>
			</div>
		{/if}
	</div>

	<div class="side-cell">
		<div class="card">
			<DispatchComposer
				{workflows}
				onprepared={(job) => {
					jobsPanel?.refresh();
					dispatchJob = job;
				}}
			/>
		</div>

		<div class="card pulse">
			<h3 class="pulse-title">Platform pulse</h3>
			<div class="pulse-row">
				<a class="pulse-item" href={adminUrl ? `${adminUrl}/agent` : undefined} target="_blank" rel="noopener">
					<span class="pulse-count">{hitlPending ?? '—'}</span>
					<span class="pulse-label">HITL pending</span>
				</a>
				<a class="pulse-item" href={adminUrl ? `${adminUrl}/content` : undefined} target="_blank" rel="noopener">
					<span class="pulse-count">{inReviewCount ?? '—'}</span>
					<span class="pulse-label">in review</span>
				</a>
				<a class="pulse-item" href={adminUrl ? `${adminUrl}/studio` : undefined} target="_blank" rel="noopener">
					<span class="pulse-count">{studioActive ?? '—'}</span>
					<span class="pulse-label">studio jobs</span>
				</a>
			</div>
		</div>
	</div>
</div>

<div class="card jobs-card">
	<JobsPanel
		bind:this={jobsPanel}
		ondispatch={(job) => (dispatchJob = job)}
	/>
</div>

{#if dispatchJob}
	<DispatchDialog
		job={dispatchJob}
		{terminalConnected}
		sessionLabel={selectedSession ? `${selectedSession.name || selectedSession.id}` : ''}
		insertText={(payload) => terminalPane?.insertText(payload) ?? Promise.resolve({ outcome: 'denied' as const, reason: 'evidence_unavailable' })}
		sendKeys={(bytes) => terminalPane?.sendKeys(bytes)}
		onclose={() => (dispatchJob = null)}
		onsettled={() => jobsPanel?.refresh()}
	/>
{/if}

<style>
	.banner {
		display: flex;
		align-items: flex-start;
		gap: 0.5rem;
		font-size: 0.82rem;
		border-radius: 0.5rem;
		padding: 0.6rem 0.8rem;
		margin-bottom: 0.75rem;
	}
	.banner a {
		color: inherit;
		text-decoration: underline;
		display: inline-flex;
		align-items: center;
		gap: 0.2rem;
	}
	.banner.warn {
		background: color-mix(in srgb, var(--color-warning, #d29922) 12%, transparent);
		border: 1px solid color-mix(in srgb, var(--color-warning, #d29922) 40%, transparent);
	}
	.banner.error {
		background: color-mix(in srgb, var(--color-danger, #f85149) 12%, transparent);
		border: 1px solid color-mix(in srgb, var(--color-danger, #f85149) 40%, transparent);
		color: var(--color-danger, #f85149);
	}
	.session-bar {
		display: flex;
		align-items: center;
		gap: 0.6rem;
		padding: 0.5rem 0.2rem;
		flex-wrap: wrap;
	}
	.input {
		font-size: 0.8rem;
		background: var(--color-background, #0d1117);
		color: var(--color-foreground, #e6edf3);
		border: 1px solid var(--color-border, #30363d);
		border-radius: 0.4rem;
		padding: 0.35rem 0.55rem;
		max-width: 22rem;
	}
	.session-meta {
		font-size: 0.72rem;
		color: var(--color-muted-foreground, #8b949e);
	}
	.mono {
		font-family: ui-monospace, monospace;
	}
	.no-session {
		font-size: 0.8rem;
		color: var(--color-muted-foreground, #8b949e);
	}
	.attention-chip {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
		font-size: 0.72rem;
		padding: 0.2rem 0.55rem;
		border-radius: 9999px;
		background: color-mix(in srgb, var(--color-warning, #d29922) 15%, transparent);
		border: 1px solid color-mix(in srgb, var(--color-warning, #d29922) 45%, transparent);
		color: var(--color-warning, #d29922);
		max-width: 20rem;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.spacer {
		flex: 1;
	}
	.ctl-btn {
		display: inline-flex;
		align-items: center;
		gap: 0.35rem;
		font-size: 0.78rem;
		font-weight: 500;
		border-radius: 0.4rem;
		padding: 0.35rem 0.7rem;
		cursor: pointer;
		border: 1px solid var(--color-border, #30363d);
		background: none;
		color: var(--color-foreground, #e6edf3);
	}
	.ctl-btn.primary {
		background: var(--color-primary, #1f6feb);
		border-color: transparent;
		color: #fff;
	}
	.ctl-btn:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.console-grid {
		display: grid;
		grid-template-columns: minmax(0, 3fr) minmax(18rem, 2fr);
		gap: 0.75rem;
		margin-top: 0.5rem;
	}
	@media (max-width: 1100px) {
		.console-grid {
			grid-template-columns: 1fr;
		}
	}
	.terminal-cell {
		height: 32rem;
		min-height: 20rem;
	}
	.terminal-empty {
		height: 100%;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 0.75rem;
		color: var(--color-muted-foreground, #8b949e);
		background: #0d1117;
		border: 1px solid var(--color-border, #30363d);
		border-radius: 0.5rem;
		font-size: 0.85rem;
		text-align: center;
		padding: 1rem;
	}
	.side-cell {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
		min-width: 0;
	}
	.card {
		background: var(--color-card, #161b22);
		border: 1px solid var(--color-border, #30363d);
		border-radius: 0.6rem;
		padding: 0.8rem 0.9rem;
	}
	.pulse-title {
		font-size: 0.78rem;
		font-weight: 600;
		margin: 0 0 0.5rem;
		color: var(--color-muted-foreground, #8b949e);
	}
	.pulse-row {
		display: flex;
		gap: 0.5rem;
	}
	.pulse-item {
		flex: 1;
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 0.1rem;
		padding: 0.45rem 0.3rem;
		border-radius: 0.45rem;
		background: var(--color-background, #0d1117);
		text-decoration: none;
		border: 1px solid transparent;
	}
	.pulse-item:hover {
		border-color: var(--color-border, #30363d);
	}
	.pulse-count {
		font-size: 1.15rem;
		font-weight: 700;
		font-family: ui-monospace, monospace;
		color: var(--color-foreground, #e6edf3);
	}
	.pulse-label {
		font-size: 0.68rem;
		color: var(--color-muted-foreground, #8b949e);
	}
	.jobs-card {
		margin-top: 0.75rem;
	}
</style>
