<script lang="ts">
	/**
	 * Reusable hover chip for users, spaces, organizations, and sources.
	 * Wraps a bits-ui LinkPreview (hover card primitive) and fetches
	 * the public entity detail on first open so follower/member counts and
	 * descriptions are available without over-fetching in the feed list.
	 */
	import { LinkPreview } from 'bits-ui';
	import { onMount, type Snippet } from 'svelte';
	import { Calendar, Globe, MapPin } from 'lucide-svelte';
	import VerifiedBadge from '#lib/components/ui/VerifiedBadge.svelte';
	import { t, i18n } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';
	import { safeHttpUrl } from '#lib/utils/safeUrl.js';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import FollowButton from '#lib/components/ui/FollowButton.svelte';
	import { touchSessionActive } from '#lib/stores/inputMode.svelte.js';
	import type { FollowableType } from '#lib/api/hub.js';

	interface Props {
		type: 'user' | 'space' | 'organization' | 'source';
		id: string;
		slug?: string | null;
		name: string;
		avatar?: string | null;
		/** Optional override for the LinkPreview.Trigger class. When set, variant defaults are skipped. */
		class?: string;
		/** Initial description/bio from the feed row; may be overwritten by fetched detail. */
		description?: string | null;
		/** Initial count from the feed row (followers for users/orgs; members for spaces). */
		count?: number;
		/** Viewer already follows this entity. */
		isFollowing?: boolean;
		/** Visual treatment: 'chip' (compact pill) or 'row' (source row with large avatar). */
		variant?: 'chip' | 'row';
		/** Secondary line shown under the name when variant='row'. Accepts a
		 *  string or a Snippet (e.g. to inline a badge beside an org name). */
		secondary?: string | Snippet;
		/** Optional custom trigger content. When provided, the default chip/row markup is skipped. */
		trigger?: Snippet;
		/** When set, trigger click opens this external URL in a new tab instead
		 *  of navigating to the internal entity page (hover card still works). */
		externalHref?: string;
		/** §07 verification state already known by the caller — rendered inline
		 *  on the default trigger and seeds the hover card until the detail
		 *  fetch resolves. Only meaningful for 'user'/'organization'/'space' chips. */
		verified?: boolean;
		verificationType?: string | null;
	}

	let {
		type,
		id,
		slug,
		name,
		avatar,
		class: classProp,
		description,
		count,
		isFollowing = false,
		variant = 'chip',
		secondary,
		trigger,
		externalHref,
		verified = false,
		verificationType = null
	}: Props = $props();

	// Progressive enhancement: SSR and the first client render emit a plain
	// anchor (keyboard/touch accessible, crawlable). On hover-capable
	// devices the chip upgrades to a Bits UI LinkPreview during idle time —
	// touch devices never pay the per-instance hover-card hydration cost.
	//
	// The media query alone is not sufficient gating: Samsung/OnePlus
	// devices report a phantom virtual mouse as the primary pointer and
	// iPadOS reports hover/fine for "desktop-class browsing", so millions
	// of touch-primary devices pass `(hover: hover) and (pointer: fine)`.
	// On those devices the hover card can open mid-gesture and swallow
	// taps. `touchSessionActive()` flips true on the first real touch
	// input, which both blocks the pending upgrade and reactively reverts
	// already-upgraded chips back to plain anchors.
	let mediaHoverable = $state(false);
	const hoverable = $derived(mediaHoverable && !touchSessionActive());
	onMount(() => {
		if (!window.matchMedia('(hover: hover) and (pointer: fine)').matches) return;
		const ric = (window as { requestIdleCallback?: typeof window.requestIdleCallback })
			.requestIdleCallback;
		if (typeof ric === 'function') {
			const id = ric(() => (mediaHoverable = true), { timeout: 1500 });
			return () => window.cancelIdleCallback?.(id);
		}
		const t = setTimeout(() => (mediaHoverable = true), 800);
		return () => clearTimeout(t);
	});

	let open = $state(false);
	let loading = $state(false);
	let fetched = $state(false);
	// svelte-ignore state_referenced_locally
	let detailDescription = $state<string | null | undefined>(description);
	// svelte-ignore state_referenced_locally
	let detailCount = $state<number | undefined>(count);
	let detailName = $state<string | undefined>(undefined);
	let detailAvatar = $state<string | undefined>(undefined);
	let detailLocation = $state<string | undefined>(undefined);
	let detailWebsite = $state<string | undefined>(undefined);
	let detailCreatedAt = $state<string | undefined>(undefined);
	// svelte-ignore state_referenced_locally
	let detailVerified = $state<boolean | undefined>(verified || undefined);
	// svelte-ignore state_referenced_locally
	let detailVerificationType = $state<string | undefined>(verificationType ?? undefined);
	// Badge artwork scope — §07 badges on user, organization, and space
	// (001236) entities; 'source' never carries one (scope unused there).
	const badgeScope = $derived(type === 'organization' ? 'organization' : type === 'space' ? 'space' : 'user');
	let detailFollowingCount = $state<number | undefined>(undefined);
	let detailPostsCount = $state<number | undefined>(undefined);
	let detailUsername = $state<string | undefined>(undefined);
	// Viewer-scoped follow state. Hydrated from the entity detail payload
	// (spaces/sources expose is_following) or the follow-status endpoint
	// (users/orgs detail payloads omit it). Lives on the chip — which stays
	// mounted — so the state survives the LinkPreview content unmount that
	// happens every time the card closes.
	let followingState = $state<boolean | undefined>(undefined);
	const authed = $derived(!!page.data.isAuthed);
	// The logged-in viewer's user id (root layout key — page.data.user can be
	// overridden by page loads, viewerId cannot). User chips for the viewer
	// themselves get no Follow button.
	const isSelf = $derived(
		type === 'user' && !!page.data.viewerId && id === page.data.viewerId
	);

	const joinedDate = $derived(
		detailCreatedAt
			? new Date(detailCreatedAt).toLocaleDateString(i18n.locale, { month: 'short', year: 'numeric' })
			: null
	);
	const websiteHref = $derived(
		detailWebsite
			? detailWebsite.startsWith('http')
				? detailWebsite
				: `https://${detailWebsite}`
			: undefined
	);
	const websiteHostname = $derived(
		websiteHref
			? (() => {
					try {
						return new URL(websiteHref).hostname;
					} catch {
						return detailWebsite ?? '';
					}
				})()
			: null
	);
	const avatarSrc = $derived(detailAvatar ?? avatar ?? undefined);
	const displayName = $derived(detailName ?? name);
	const handle = $derived(
		type === 'user' ? (detailUsername ?? slug ?? '') : (slug ?? '')
	);
	const stats = $derived(
		type === 'user'
			? [
					{ label: t('entity.stat_following', 'following'), value: detailFollowingCount },
					{ label: t('entity.stat_followers', 'followers'), value: detailCount },
					{ label: t('entity.stat_posts', 'posts'), value: detailPostsCount }
				]
			: type === 'space'
				? [
						{ label: t('entity.stat_members', 'members'), value: detailCount },
						{ label: t('entity.stat_posts', 'posts'), value: detailPostsCount }
					]
				: [
						{ label: t('entity.stat_followers', 'followers'), value: detailCount },
						{ label: t('entity.stat_posts', 'posts'), value: detailPostsCount }
					]
	);
	const visibleStats = $derived(stats.filter((s) => s.value != null));

	const href = $derived(
		slug
			? type === 'user'
				? `/u/${handle}`
				: type === 'space'
					? `/spaces/${slug}`
					: type === 'organization'
						? `/org/${slug}`
						: `/sources/${slug}`
			: ''
	);
	// safeHttpUrl returns '' (not undefined) for missing/unsafe input, and
	// '' is not nullish — `extHref ?? href` would otherwise collapse to ''
	// for every chip without an external URL, rendering a dead href=""
	// anchor on the touch/SSR path. Normalize to undefined so the internal
	// entity href always wins when no external URL is set.
	const extHref = $derived(safeHttpUrl(externalHref) || undefined);
	const followType: FollowableType = $derived(
		type === 'user'
			? 'user'
			: type === 'space'
				? 'space'
				: type === 'organization'
					? 'organization'
					: 'source'
	);

	function pick(obj: Record<string, unknown>, ...keys: string[]) {
		for (const key of keys) {
			const v = obj[key];
			if (v != null) return v;
		}
		return undefined;
	}
	function pickString(obj: Record<string, unknown>, ...keys: string[]) {
		const v = pick(obj, ...keys);
		return typeof v === 'string' && v ? v : undefined;
	}
	function pickNumber(obj: Record<string, unknown>, ...keys: string[]) {
		const v = pick(obj, ...keys);
		return typeof v === 'number' ? v : undefined;
	}
	function pickBool(obj: Record<string, unknown>, ...keys: string[]) {
		const v = pick(obj, ...keys);
		return typeof v === 'boolean' ? v : undefined;
	}

	const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

	async function loadDetail() {
		if (fetched || loading) return;
		if (!slug) return;
		loading = true;
		const path =
		type === 'user'
			? `/users/${slug}`
			: type === 'space'
				? `/spaces/${slug}`
				: type === 'organization'
					? `/organizations/${slug}`
					: `/sources/${slug}`;
		const res = await api.get<Record<string, unknown>>(path);
		if (!res.error && res.data && typeof res.data === 'object') {
			const d = res.data;
			// Unwrap nested entity payloads (d.space, d.organization, d.user, d.source, d.profile).
			const entity = (d.source && typeof d.source === 'object'
				? d.source
				: d.space && typeof d.space === 'object'
					? d.space
					: d.organization && typeof d.organization === 'object'
						? d.organization
						: d.user && typeof d.user === 'object'
							? d.user
							: d) as Record<string, unknown>;
			const profile = (entity.profile && typeof entity.profile === 'object'
				? entity.profile
				: entity) as Record<string, unknown>;

			const displayName =
				pickString(entity, 'name', 'display_name', 'title') ??
				pickString(profile, 'display_name', 'name');
			if (displayName) detailName = displayName;
			const username = pickString(entity, 'username') ?? pickString(profile, 'username');
			if (username) detailUsername = username;
			const avatarUrl =
				pickString(entity, 'avatar_url', 'logo_url', 'logo', 'image_url') ??
				pickString(profile, 'avatar_url', 'image_url');
			if (avatarUrl) detailAvatar = avatarUrl;
			const desc =
				pickString(profile, 'bio', 'description', 'tagline') ??
				pickString(entity, 'bio', 'description', 'tagline');
			if (desc) detailDescription = desc;
			const c =
				pickNumber(entity, 'follower_count', 'member_count', 'followers', 'members') ??
				pickNumber(profile, 'follower_count', 'member_count');
			if (c != null) detailCount = c;
			const loc =
				pickString(entity, 'location', 'country', 'city') ??
				pickString(profile, 'location', 'country', 'city');
			if (loc) detailLocation = loc;
			const site =
				pickString(entity, 'website', 'website_url', 'url') ??
				pickString(profile, 'website', 'website_url', 'url');
			if (site) detailWebsite = site;
			const created =
				pickString(entity, 'created_at', 'createdAt') ??
				pickString(profile, 'created_at', 'createdAt');
			if (created) detailCreatedAt = created;
			const verified =
				pickBool(entity, 'verified', 'is_verified') ??
				pickBool(profile, 'verified', 'is_verified');
			if (verified != null) detailVerified = verified;
			const vtype =
				pickString(entity, 'verification_type') ??
				pickString(profile, 'verification_type');
			if (vtype) detailVerificationType = vtype;
			const following =
				pickNumber(entity, 'following_count', 'following', 'follows_count') ??
				pickNumber(profile, 'following_count', 'following', 'follows_count');
			if (following != null) detailFollowingCount = following;
			const posts =
				pickNumber(entity, 'post_count', 'posts_count', 'content_count', 'posts') ??
				pickNumber(profile, 'post_count', 'posts_count', 'content_count', 'posts');
			if (posts != null) detailPostsCount = posts;

			// Viewer-scoped follow flag. Spaces return it at the data level
			// (d.is_following alongside d.space); sources embed it in the
			// source object itself.
			const isFol =
				pickBool(d, 'is_following', 'following', 'viewer_following') ??
				pickBool(entity, 'is_following', 'following', 'viewer_following') ??
				pickBool(profile, 'is_following', 'following', 'viewer_following');
			if (isFol != null) followingState = isFol;
		}

		// Users and orgs don't embed a viewer-scoped flag in the detail
		// payload — resolve it via the authenticated follow-status endpoint
		// (GET /users/{id}/follow-status?entity_type=). Guests can't follow,
		// so the request is skipped for them.
		if (followingState == null && authed && !isSelf && UUID_RE.test(id)) {
			const status = await api.get<{ following?: boolean }>(
				`/users/${id}/follow-status?entity_type=${followType}`
			);
			if (!status.error && status.data && typeof status.data.following === 'boolean') {
				followingState = status.data.following;
			}
		}
		fetched = true;
		loading = false;
	}

	function onOpenChange(next: boolean) {
		open = next;
		if (next) loadDetail();
	}

	function onTriggerClick(e: MouseEvent) {
		e.stopPropagation();
		if (extHref) {
			window.open(extHref, '_blank', 'noopener,noreferrer');
			return;
		}
		if (href) goto(href);
	}

	// Plain-anchor clicks (touch sessions, pre-upgrade, no-JS hydration
	// fallback): the chip often sits inside a clickable card, so bubbling
	// must stop here — but stopping propagation also hides the click from
	// SvelteKit's container-level router interception, which would turn
	// every chip tap into a full page reload. Intercept unmodified clicks
	// for client-side navigation instead; modified clicks (open-in-new-tab)
	// and external targets keep their native behavior.
	function onPlainAnchorClick(e: MouseEvent) {
		e.stopPropagation();
		if (extHref) return;
		if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
		e.preventDefault();
		if (href) goto(href);
	}

	const triggerClass = $derived(
		classProp ??
			(variant === 'row'
				? 'inline-flex w-fit min-w-0 max-w-full items-center gap-3 text-start'
				: 'inline-flex max-w-full items-center gap-1.5 rounded-full bg-[var(--color-surface-subtle)] px-2 py-1 text-xs font-medium text-[var(--color-text-subtle)] transition-colors hover:bg-[var(--color-surface)] hover:text-[var(--color-text)]')
	);
</script>

{#snippet defaultTrigger()}
	{#if variant === 'row'}
		{#if avatar}
			<img src={remoteImageUrl(avatar)} alt="" class="h-10 w-10 shrink-0 rounded-full object-cover" />
		{:else}
			<span class="grid h-10 w-10 shrink-0 place-items-center rounded-full bg-[var(--color-primary)] text-sm font-semibold text-[var(--color-primary-contrast)]">
				{name.slice(0, 2).toUpperCase()}
			</span>
		{/if}
		<div class="min-w-0 w-full">
			<p class="flex items-center gap-1 truncate text-sm font-semibold text-[var(--color-text)]">
				<span class="truncate">{name}</span>
				<VerifiedBadge verified={detailVerified ?? verified} type={detailVerificationType ?? verificationType} scope={badgeScope} size={14} />
			</p>
			{#if typeof secondary === 'string' && secondary}
				<p class="truncate text-xs text-[var(--color-muted)]">{secondary}</p>
			{:else if secondary && typeof secondary !== 'string'}
				<div class="truncate text-xs text-[var(--color-muted)]">{@render secondary()}</div>
			{/if}
		</div>
	{:else}
		{#if avatar}
			<img src={remoteImageUrl(avatar)} alt="" class="h-4 w-4 shrink-0 rounded-full object-cover" />
		{:else}
			<span class="grid h-4 w-4 shrink-0 place-items-center rounded-full bg-[var(--color-primary)] text-[8px] font-semibold text-[var(--color-primary-contrast)]">
				{name.slice(0, 1).toUpperCase()}
			</span>
		{/if}
		<span class="truncate">{name}</span>
		<VerifiedBadge verified={detailVerified ?? verified} type={detailVerificationType ?? verificationType} scope={badgeScope} size={12} />
	{/if}
{/snippet}

{#if slug && !hoverable}
	<a
		href={extHref ?? href}
		class={triggerClass}
		aria-label={name}
		target={extHref ? '_blank' : undefined}
		rel={extHref ? 'noopener noreferrer' : undefined}
		onclick={onPlainAnchorClick}
	>
		{#if trigger}
			{@render trigger()}
		{:else}
			{@render defaultTrigger()}
		{/if}
	</a>
{:else if slug}
	<LinkPreview.Root {open} onOpenChange={onOpenChange} openDelay={350} closeDelay={200}>
		<LinkPreview.Trigger class={triggerClass} onclick={onTriggerClick} aria-label={name}>
			{#if trigger}
				{@render trigger()}
			{:else}
				{@render defaultTrigger()}
			{/if}
		</LinkPreview.Trigger>
		<LinkPreview.Portal>
			<LinkPreview.Content
				side="bottom"
				align="start"
				sideOffset={8}
				class="z-50 w-80 rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 shadow-lg"
			>
			<div class="flex items-start gap-3">
				<div class="flex min-w-0 flex-1 items-center gap-3">
					{#if avatarSrc}
						<img src={remoteImageUrl(avatarSrc)} alt="" class="h-12 w-12 shrink-0 rounded-full object-cover" />
					{:else}
						<span class="grid h-12 w-12 shrink-0 place-items-center rounded-full bg-[var(--color-primary)] text-sm font-semibold text-[var(--color-primary-contrast)]">
							{displayName.slice(0, 2).toUpperCase()}
						</span>
					{/if}
					<div class="min-w-0">
						<div class="flex items-center gap-1">
							<p class="truncate text-sm font-semibold text-[var(--color-text)]">{displayName}</p>
							<VerifiedBadge verified={detailVerified} type={detailVerificationType} scope={badgeScope} size={14} />
						</div>
						<p class="truncate text-xs text-[var(--color-muted)]">{handle ? (type === 'user' ? `@${handle}` : handle) : ''}</p>
					</div>
				</div>
				<!-- Keyed on the resolved state: FollowButton only reads
				     initiallyFollowing at mount, so re-keying re-initializes it
				     once the detail/follow-status fetch resolves or the parent
				     prop updates, and keeps the state across LinkPreview content
				     unmounts between opens. -->
				{#if !isSelf}
					{#key followingState ?? isFollowing}
						<FollowButton
							entityType={followType}
							entityId={id}
							entitySlug={followType === 'space' || followType === 'source' ? slug : undefined}
							initiallyFollowing={followingState ?? isFollowing}
							onChange={(v) => (followingState = v)}
							compact
						/>
					{/key}
				{/if}
			</div>

			{#if detailDescription}
				<p class="mt-3 line-clamp-3 text-xs text-[var(--color-text-subtle)]">{detailDescription}</p>
			{/if}

			{#if visibleStats.length > 0 || detailLocation || websiteHostname || joinedDate}
				<div class="mt-4 flex flex-col gap-2">
					{#if visibleStats.length > 0}
						<div class="flex items-center gap-4 text-xs text-[var(--color-muted)]">
							{#each visibleStats as stat (stat.label)}
								<span class="flex items-baseline gap-1">
									<span class="font-semibold text-[var(--color-text)]">{stat.value?.toLocaleString()}</span>
									{stat.label}
								</span>
							{/each}
						</div>
					{/if}
					{#if detailLocation || websiteHostname || joinedDate}
						<div class="flex flex-wrap gap-x-3 gap-y-1 text-xs text-[var(--color-muted)]">
							{#if detailLocation}
								<span class="inline-flex items-center gap-1">
									<MapPin size={12} />
									{detailLocation}
								</span>
							{/if}
							{#if websiteHref && websiteHostname}
								<a
									href={websiteHref}
									target="_blank"
									rel="noopener noreferrer"
									class="inline-flex max-w-[10rem] items-center gap-1 truncate hover:text-[var(--color-primary-text)]"
									onclick={(e) => e.stopPropagation()}
								>
									<Globe size={12} />
									{websiteHostname}
								</a>
							{/if}
							{#if joinedDate}
								<span class="inline-flex items-center gap-1">
									<Calendar size={12} />
									{t('entity.joined', 'Joined {date}', { date: joinedDate })}
								</span>
							{/if}
						</div>
					{/if}
				</div>
			{/if}

			<button
				type="button"
				class="mt-4 w-full rounded-[var(--radius)] bg-[var(--color-surface-subtle)] px-3 py-1.5 text-xs font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-border)]"
				onclick={(e) => {
					e.stopPropagation();
					goto(href);
				}}
			>
				{type === 'space' ? t('entity.view_space', 'View space') : t('entity.view_profile', 'View profile')}
			</button>
			</LinkPreview.Content>
		</LinkPreview.Portal>
	</LinkPreview.Root>
{:else}
	<span class={triggerClass}>
		{#if trigger}
			{@render trigger()}
		{:else}
			{@render defaultTrigger()}
		{/if}
	</span>
{/if}
