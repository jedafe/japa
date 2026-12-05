<script lang="ts">
	// Ref: japaconnect-engineering/sections/80-destination-wiki.md
	// Route-level right-sidebar bundle for wiki pages (registered via
	// SetSidebar — renders above the global widget rail, ADR-058):
	//   On this page → Quick Facts → Need Help? → Guides → Related →
	//   Popular Places → readiness assessment.
	// The card bodies live in extracted components shared with
	// WikiMobileRail — the shell hides this rail below 1280px and the
	// inline copies take over (§80 Hub UX mobile rail rescue).
	import { ArrowRight, HelpCircle, List } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import WikiQuickFacts from './WikiQuickFacts.svelte';
	import WikiGuidesCard from './WikiGuidesCard.svelte';
	import WikiRelatedCard from './WikiRelatedCard.svelte';
	import WikiPopularPlacesCard from './WikiPopularPlacesCard.svelte';
	import WikiAssessmentCta from './WikiAssessmentCta.svelte';
	import type { WikiPageIndex } from '#lib/types/index.js';
	import type { GuideListItem } from '#lib/types/content.js';

	let {
		spaceSlug,
		spaceName,
		spaceId = '',
		spaceLevel = '',
		pages = [],
		guides = [],
		currentPageSlug = '',
		toc = [],
		wikiOnly = false
	}: {
		spaceSlug: string;
		spaceName: string;
		spaceId?: string;
		spaceLevel?: string;
		pages?: WikiPageIndex[];
		/** §80 guide-library blend — small SSR sample of destination guides. */
		guides?: GuideListItem[];
		/** Exclude this page from the related list (detail view). */
		currentPageSlug?: string;
		/** §80 Wiki Topic Pages — ON THIS PAGE anchors: the page's
		 *  fields.sections[] plus rollup/directory panels. Rendered when
		 *  the page has ≥2 sections. */
		toc?: Array<{ id: string; label: string }>;
		/** §80 attractions: wiki-only spaces have no community surface —
		 *  hides the "Need Help? / Join Community" block (the /spaces
		 *  route redirects to the wiki anyway). */
		wikiOnly?: boolean;
	} = $props();
</script>

{#if toc.length > 0}
	<!-- §80 Wiki Topic Pages — ON THIS PAGE anchor list: the page's
	     field-table sections plus rollup/directory panels. -->
	<nav
		class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4"
		aria-label={t('wiki.on_this_page', 'On this page')}
	>
		<h2 class="mb-2 flex items-center gap-2 text-xs font-semibold uppercase tracking-wide text-[var(--color-muted)]">
			<List size={14} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{t('wiki.on_this_page', 'On this page')}
		</h2>
		<ul class="space-y-1.5">
			{#each toc as item (item.id)}
				<li>
					<a
						href="#{item.id}"
						class="block truncate text-sm text-[var(--color-text)] transition-colors hover:text-[var(--color-primary-text)]"
					>
						{item.label}
					</a>
				</li>
			{/each}
		</ul>
	</nav>
{/if}

{#if spaceId}
	<WikiQuickFacts entityType="space" entityId={spaceId} />
{/if}

<!-- Need Help? — routes readers to the destination's community space.
     Hidden for wiki-only spaces (§80 attractions) — they have no community. -->
{#if !wikiOnly}
	<section class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<h2 class="mb-1.5 flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
			<HelpCircle size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{t('wiki.need_help', 'Need Help?')}
		</h2>
		<p class="mb-3 text-xs leading-relaxed text-[var(--color-muted)]">
			{t('wiki.need_help_body', 'Ask questions, get advice, and connect with people already in {name}.', { name: spaceName })}
		</p>
		<a
			href="/spaces/{encodeURIComponent(spaceSlug)}"
			class="inline-flex w-full items-center justify-center gap-1.5 rounded-[var(--radius)] bg-[var(--color-success)] px-3 py-2 text-sm font-medium text-white transition-opacity hover:opacity-90"
		>
			{t('wiki.join_community', 'Join Community')}
			<ArrowRight class="rtl:-scale-x-100" size={14} aria-hidden="true" />
		</a>
	</section>
{/if}

<WikiGuidesCard {spaceSlug} {spaceName} {guides} />
<WikiRelatedCard {spaceSlug} {pages} {currentPageSlug} />
<WikiPopularPlacesCard {spaceSlug} {spaceLevel} />
<WikiAssessmentCta variant="rail" />
