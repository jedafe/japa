<script lang="ts">
	import { untrack } from 'svelte';
	import { api } from '#lib/api/client.js';
	import { t, i18n } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { ExternalLink, Timer } from 'lucide-svelte';
	import VerifiedBadge from '#lib/components/ui/VerifiedBadge.svelte';
	import BodyField from '#lib/components/ui/BodyField.svelte';
	import type { CredentialCommunityNote, CredentialPathwayWithAi } from '#lib/types/index.js';

	/**
	 * CredentialPathwayDetailPanel — the full detail surface for one
	 * credential pathway: description, recognition steps, official links,
	 * freshness, community notes, and the note form (§94).
	 *
	 * Shared by the inline expansion on /tools/credential-checker and the
	 * deep-link detail page /tools/credential-checker/[id]
	 * (guide-tool-binding.md — the editorial CTA resolves there). State is
	 * internal so both hosts mount it as-is; collapsing/re-expanding
	 * remounts and resets the form.
	 *
	 * Ref: japaconnect-engineering/sections/94-credential-checker.md
	 */
	let {
		pathway,
		notes = [],
		authed
	}: {
		pathway: CredentialPathwayWithAi;
		notes?: CredentialCommunityNote[];
		authed: boolean;
	} = $props();

	// Notes arrive moderated (published) — submissions land pending and do
	// not join the visible list until review, so a successful submit only
	// flips the pending notice. The prop never changes during a mounted
	// lifetime (both hosts remount the panel per expansion), so the state
	// copy only tracks published-note appends.
	let detailNotes = $state<CredentialCommunityNote[]>(untrack(() => notes));

	let noteText = $state('');
	let submittingNote = $state(false);
	let noteError = $state('');
	let notePending = $state(false);

	function fmtDate(iso: string): string {
		try {
			return new Date(iso).toLocaleDateString(i18n.locale, {
				year: 'numeric',
				month: 'short',
				day: 'numeric'
			});
		} catch {
			return iso;
		}
	}

	async function submitNote() {
		if (!noteText.trim() || !authed) return;
		submittingNote = true;
		noteError = '';
		const res = await api.post<CredentialCommunityNote>(
			`/credentials/${pathway.id}/notes`,
			{ note: noteText.trim() }
		);
		submittingNote = false;
		if (!res.error && res.data) {
			// Notes are created with status 'pending' and must pass moderation
			// before they appear publicly — don't append to the visible list.
			if (res.data.status === 'published') {
				detailNotes = [...detailNotes, res.data];
			} else {
				notePending = true;
			}
			noteText = '';
		} else {
			noteError =
				res.error?.message ||
				t('credential_checker.note_failed', 'Could not submit your note. Please try again.');
		}
	}
</script>

<!-- Description -->
{#if pathway.pathway_description}
	<div>
		<h4 class="mb-1 text-xs font-semibold uppercase tracking-wide text-[var(--color-muted)]">
			{t('credential_checker.description', 'Pathway description')}
		</h4>
		<p class="text-sm leading-relaxed text-[var(--color-text)]">
			{pathway.pathway_description}
		</p>
	</div>
{/if}

<!-- Recognition steps (structured pathway_steps) -->
{#if pathway.pathway_steps?.length}
	<div>
		<h4 class="mb-2 text-xs font-semibold uppercase tracking-wide text-[var(--color-muted)]">
			{t('credential_checker.steps', 'Steps')}
		</h4>
		<div class="space-y-3">
			{#each pathway.pathway_steps as step (step.step)}
				<div class="flex gap-3">
					<div class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-[var(--color-primary)]/10 text-xs font-semibold text-[var(--color-primary-text)]">
						{step.step}
					</div>
					<div>
						<div class="text-sm font-medium text-[var(--color-text)]">{step.title}</div>
						{#if step.detail}
							<div class="mt-0.5 text-xs text-[var(--color-muted)]">{step.detail}</div>
						{/if}
						{#if step.duration}
							<div class="mt-0.5 flex items-center gap-1 text-xs text-[var(--color-muted)]"><Timer size={11} class="rtl:-scale-x-100" />{step.duration}</div>
						{/if}
					</div>
				</div>
			{/each}
		</div>
	</div>
{/if}

<!-- Links -->
<div class="flex flex-wrap gap-3">
	{#if pathway.official_application_url}
		<a
			href={pathway.official_application_url}
			target="_blank"
			rel="noopener noreferrer"
			class="inline-flex items-center gap-1.5 text-sm text-[var(--color-primary-text)] hover:underline"
		>
			<ExternalLink class="rtl:-scale-x-100" size={14} />
			{t('credential_checker.official_application', 'Official application')}
		</a>
	{/if}
	{#if pathway.regulatory_body_url}
		<a
			href={pathway.regulatory_body_url}
			target="_blank"
			rel="noopener noreferrer"
			class="inline-flex items-center gap-1.5 text-sm text-[var(--color-primary-text)] hover:underline"
		>
			<ExternalLink class="rtl:-scale-x-100" size={14} />
			{t('credential_checker.regulatory_body', 'Regulatory body')}
		</a>
	{/if}
	<!-- §94 editorial cross-link — the in-depth guide that
	     claims this pathway (guide_slug on the detail DTO). -->
	{#if pathway.guide_slug}
		<a
			href="/guide/{pathway.guide_slug}"
			class="inline-flex items-center gap-1.5 text-sm text-[var(--color-primary-text)] hover:underline"
		>
			<ExternalLink class="rtl:-scale-x-100" size={14} />
			{t('credential_checker.read_guide', 'Read the in-depth guide')}
		</a>
	{/if}
</div>

{#if pathway.source_url_last_checked}
	<p class="text-xs text-[var(--color-muted)]">
		{t('credential_checker.last_checked', 'Last checked:')} {fmtDate(pathway.source_url_last_checked)}
	</p>
{/if}

<!-- Community notes -->
<div class="pt-2">
	<h4 class="mb-3 text-xs font-semibold uppercase tracking-wide text-[var(--color-muted)]">
		{t('credential_checker.community_notes', 'Community notes')}
	</h4>

	{#if detailNotes.length > 0}
		<div class="mb-4 space-y-2">
			{#each detailNotes as note (note.id)}
				<div class="rounded-[var(--radius)] bg-[var(--color-surface-subtle)] p-3">
					<p class="text-sm text-[var(--color-text)]">{note.note}</p>
					<div class="mt-2 flex items-center gap-2 text-xs text-[var(--color-muted)]">
						{#if note.user_name}
							<span class="flex items-center gap-1"><span class="truncate">{note.user_name}</span><VerifiedBadge verified={note.user_verified} type={note.user_verification_type} size={12} /></span>
						{/if}
						<span>· {fmtDate(note.created_at)}</span>
					</div>
				</div>
			{/each}
		</div>
	{:else}
		<p class="mb-4 text-sm text-[var(--color-muted)]">
			{t('credential_checker.no_notes', 'No community notes yet. Be the first to share your experience.')}
		</p>
	{/if}

	<!-- Note submission -->
	{#if authed}
		{#if notePending}
			<p class="mb-3 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-3 py-2 text-xs text-[var(--color-muted)]">
				{t(
					'credential_checker.note_pending',
					'Thanks — your note is pending review and will appear once approved.'
				)}
			</p>
		{/if}
		<div class="space-y-2">
			<BodyField
				id="cc-note"
				label={t('credential_checker.note', 'Note')}
				body={noteText}
				onBody={(v) => (noteText = v)}
				rows={3}
				maxlength={1000}
				placeholder={t(
					'credential_checker.note_placeholder',
					'Share your experience with this credential pathway…'
				)}
			/>
			<button
				type="button"
				onclick={submitNote}
				disabled={!noteText.trim() || submittingNote}
				class="rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-1.5 text-sm font-medium text-[var(--color-primary-contrast)] transition-colors hover:bg-[var(--color-primary-hover)] disabled:opacity-50"
			>
				{submittingNote
					? t('common.submitting', 'Submitting…')
					: t('credential_checker.submit_note', 'Submit note')}
			</button>
			{#if noteError}
				<p class="text-xs text-[var(--color-danger)]">{noteError}</p>
			{/if}
		</div>
	{:else}
		<a
			href="/login?redirect={encodeURIComponent(page.url.pathname)}"
			class="mb-3 inline-block rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-3 py-2 text-xs text-[var(--color-primary-text)] underline"
		>
			{t('credential_checker.notes_signin', 'Sign in to share your experience.')}
		</a>
	{/if}
</div>
