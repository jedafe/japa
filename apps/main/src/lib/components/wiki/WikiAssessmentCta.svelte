<script lang="ts">
	/**
	 * WikiAssessmentCta — readiness-assessment cross-link (§80 Hub UX).
	 * `card` is the hub's full-width banner; `rail` is the compact
	 * green-accent variant pinned to destination sidebars in the mockups.
	 */
	import { ClipboardCheck } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';

	let { variant = 'card' }: { variant?: 'card' | 'rail' } = $props();
</script>

{#if variant === 'rail'}
	<div class="rounded-[var(--radius-card)] border border-[var(--color-success,var(--color-border))]/40 bg-[var(--color-surface)] p-4">
		<div class="flex items-start gap-2.5">
			<span class="grid h-8 w-8 shrink-0 place-items-center rounded-full bg-[var(--color-success,#16a34a)]/10 text-[var(--color-success,#16a34a)]">
				<ClipboardCheck size={16} />
			</span>
			<div class="min-w-0">
				<p class="text-sm font-semibold text-[var(--color-text)]">{t('wiki.new_to_japa', 'New to Japa.to?')}</p>
				<p class="mt-0.5 text-xs text-[var(--color-muted)]">
					{t('wiki.new_to_japa_body', 'Check how ready you are for the move with a free assessment.')}
				</p>
				<a
					href="/tools/readiness"
					class="mt-2 inline-flex items-center rounded-[var(--radius)] bg-[var(--color-success,#16a34a)] px-3 py-1.5 text-xs font-semibold text-white transition-opacity hover:opacity-90"
				>
					{t('wiki.start_assessment', 'Start assessment')}
				</a>
			</div>
		</div>
	</div>
{:else}
	<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-gradient-to-br from-[var(--color-primary)]/8 to-transparent p-5 sm:p-6">
		<div class="flex flex-col items-start gap-3 sm:flex-row sm:items-center sm:justify-between">
			<div class="flex items-start gap-3">
				<span class="grid h-10 w-10 shrink-0 place-items-center rounded-full bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
					<ClipboardCheck size={20} />
				</span>
				<div>
					<p class="font-semibold text-[var(--color-text)]">{t('wiki.new_to_japa', 'New to Japa.to?')}</p>
					<p class="mt-0.5 text-sm text-[var(--color-muted)]">
						{t('wiki.new_to_japa_body', 'Check how ready you are for the move with a free assessment.')}
					</p>
				</div>
			</div>
			<a
				href="/tools/readiness"
				class="inline-flex shrink-0 items-center rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-semibold text-[var(--color-primary-contrast,white)] transition-opacity hover:opacity-90"
			>
				{t('wiki.start_assessment', 'Start assessment')}
			</a>
		</div>
	</div>
{/if}
