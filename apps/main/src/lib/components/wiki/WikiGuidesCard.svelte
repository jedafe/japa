<script lang="ts">
	/**
	 * WikiGuidesCard — step-by-step-guides rail card extracted from
	 * WikiSidebar (§80 Hub UX mobile rail rescue). Self-hides when empty.
	 */
	import { ArrowRight, BookOpen } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import type { GuideListItem } from '#lib/types/content.js';

	let {
		spaceSlug,
		spaceName,
		guides = []
	}: {
		spaceSlug: string;
		spaceName: string;
		guides?: GuideListItem[];
	} = $props();
</script>

{#if guides.length > 0}
	<section class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<h2 class="mb-1.5 flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
			<BookOpen size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{t('wiki.step_by_step_guides', 'Step-by-step guides')}
		</h2>
		<p class="mb-2 text-xs leading-relaxed text-[var(--color-muted)]">
			{t('wiki.step_by_step_guides_body', 'Practical playbooks for what to do next in {name}.', { name: spaceName })}
		</p>
		<ul class="divide-y divide-[var(--color-border)]">
			{#each guides as guide (guide.id)}
				<li>
					<a href="/guide/{encodeURIComponent(guide.slug)}" class="group block py-2.5">
						<span class="line-clamp-2 text-sm font-medium text-[var(--color-text)] transition-colors group-hover:text-[var(--color-primary-text)]">{guide.title}</span>
						<span class="mt-1 flex items-center gap-2 text-xs text-[var(--color-muted)]">
							{#if guide.read_time_minutes}<span>{t('wiki.read_time', '{min} min read', { min: String(guide.read_time_minutes) })}</span>{/if}
						</span>
					</a>
				</li>
			{/each}
		</ul>
		<a href="/wiki/{encodeURIComponent(spaceSlug)}/guides" class="mt-2 inline-flex items-center gap-1 text-sm font-medium text-[var(--color-primary-text)] hover:underline">
			{t('wiki.view_all_guides', 'View all guides')}
			<ArrowRight class="rtl:-scale-x-100" size={14} aria-hidden="true" />
		</a>
	</section>
{/if}
