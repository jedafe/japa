<script lang="ts">
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { t } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { MailX, CheckCircle2, AlertCircle } from 'lucide-svelte';
	import { enhance } from '$app/forms';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	let unsubResult = $state<{ ok?: boolean; error?: string; scope?: string; fullyUnsubscribed?: boolean } | null>(null);
	let submitting = $state(false);

	// Auto-submit if token is present in the URL (one-click unsubscribe).
	let autoSubmitted = $state(false);
</script>

<SeoHead title={t('newsletter.unsubscribe_title', 'Unsubscribe — {site}')} robots="noindex" description={t('newsletter.unsubscribe_description', 'Unsubscribe from {site} emails.')} />

<div class="mx-auto flex min-h-[60vh] max-w-md flex-col items-center justify-center px-4">
	{#if unsubResult?.ok}
		<div class="text-center">
			<CheckCircle2 size={48} class="mx-auto text-green-500" />
			<h1 class="mt-4 text-lg font-semibold text-[var(--color-text)]">
				{t('newsletter.unsubscribed', 'You have been unsubscribed')}
			</h1>
			<p class="mt-2 text-sm text-[var(--color-muted)]">
				{#if unsubResult.fullyUnsubscribed === false && unsubResult.scope === 'digest'}
					{t('newsletter.unsubscribed_digest_body', 'You will no longer receive the weekly digest. You are still subscribed to newsletter campaigns — manage this anytime in your email preferences.')}
				{:else if unsubResult.fullyUnsubscribed === false && unsubResult.scope === 'campaign'}
					{t('newsletter.unsubscribed_campaign_body', 'You will no longer receive newsletter campaigns. You are still subscribed to the weekly digest — manage this anytime in your email preferences.')}
				{:else}
					{t('newsletter.unsubscribed_body', 'You will no longer receive emails from us. You can resubscribe at any time.')}
				{/if}
			</p>
			<a href="/" class="mt-4 inline-block text-sm text-[var(--color-primary-text)] hover:underline">
				{t('common.back_home', 'Back to home')}
			</a>
		</div>
	{:else if data.token && !autoSubmitted}
		<!-- One-click unsubscribe with token -->
		<div class="w-full text-center">
			<MailX size={48} class="mx-auto text-[var(--color-muted)]" />
			<h1 class="mt-4 text-lg font-semibold text-[var(--color-text)]">
				{t('newsletter.confirm_unsubscribe', 'Confirm unsubscribe')}
			</h1>
			<p class="mt-2 text-sm text-[var(--color-muted)]">
				{t('newsletter.confirm_unsubscribe_body', 'Click below to stop receiving our newsletter.')}
			</p>
			<form
				method="POST"
				action="?/unsubscribe"
				use:enhance={() => {
					autoSubmitted = true;
					submitting = true;
					return async ({ result: actionResult }) => {
						submitting = false;
						if (actionResult.type === 'success') {
							unsubResult = actionResult.data as { ok?: boolean; error?: string };
						}
					};
				}}
				class="mt-4"
			>
				<input type="hidden" name="token" value={data.token} />
				<button
					type="submit"
					disabled={submitting}
					class="w-full rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2.5 text-sm font-medium text-white transition-colors hover:opacity-90 disabled:opacity-50"
				>
					{submitting ? t('common.submitting', 'Submitting…') : t('newsletter.unsubscribe_btn', 'Unsubscribe me')}
				</button>
			</form>
		</div>
	{:else if !data.authed}
		<!-- Tokenless unsubscribe requires sign-in (audit NL-03) -->
		<div class="w-full text-center">
			<MailX size={48} class="mx-auto text-[var(--color-muted)]" />
			<h1 class="mt-4 text-lg font-semibold text-[var(--color-text)]">
				{t('newsletter.unsubscribe', 'Unsubscribe')}
			</h1>
			<p class="mt-2 text-sm text-[var(--color-muted)]">
				{t('newsletter.unsubscribe_signin', 'Sign in to unsubscribe, or use the unsubscribe link in any of our emails.')}
			</p>
			<a href="/login" class="mt-4 inline-block text-sm text-[var(--color-primary-text)] hover:underline">
				{t('common.sign_in', 'Sign in')}
			</a>
		</div>
	{:else}
		<!-- Manual unsubscribe by email (authenticated — own address only) -->
		<div class="w-full text-center">
			<MailX size={48} class="mx-auto text-[var(--color-muted)]" />
			<h1 class="mt-4 text-lg font-semibold text-[var(--color-text)]">
				{t('newsletter.unsubscribe', 'Unsubscribe')}
			</h1>
			<p class="mt-2 text-sm text-[var(--color-muted)]">
				{t('newsletter.unsubscribe_body', 'Enter your email to unsubscribe from our newsletter.')}
			</p>
			{#if unsubResult?.error}
				<div class="mt-3 flex items-center justify-center gap-2 text-sm text-red-500">
					<AlertCircle size={16} /> {unsubResult?.error}
				</div>
			{/if}
			<form
				method="POST"
				action="?/unsubscribe"
				use:enhance={() => {
					submitting = true;
					return async ({ result: actionResult }) => {
						submitting = false;
						if (actionResult.type === 'success') {
							unsubResult = actionResult.data as { ok?: boolean; error?: string };
						}
					};
				}}
				class="mt-4 space-y-3"
			>
				<input
					type="email"
					name="email"
					value={data.email}
					placeholder={t('newsletter.email_placeholder', 'Your email')}
					required
					class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2.5 text-sm text-[var(--color-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary)]"
				/>
				<button
					type="submit"
					disabled={submitting}
					class="w-full rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2.5 text-sm font-medium text-white transition-colors hover:opacity-90 disabled:opacity-50"
				>
					{submitting ? t('common.submitting', 'Submitting…') : t('newsletter.unsubscribe_btn', 'Unsubscribe me')}
				</button>
			</form>
		</div>
	{/if}
</div>
