<script lang="ts">
	// §14 review content type — product picker + rating + providers repeater.
	// field_values carries {product_slug, product_type_slug, rating, providers[]}
	// through CreateShell → POST /content; the providers repeater auto-populates
	// from GET /products/{slug}/providers on product select.
	import { onMount, untrack } from 'svelte';
	import { api } from '#lib/api/client.js';
	import { t } from '#lib/i18n/index.js';
	import PostEditor, { type EditorMode } from './editors/PostEditor.svelte';

	let {
		initial = null,
		html = '',
		defaultEditor = 'markdown' as EditorMode,
		onvalues = (fv: Record<string, unknown>) => {},
		onhtml = (v: string) => {},
		onedit = () => {}
	}: {
		initial?: Record<string, any> | null;
		html?: string;
		defaultEditor?: EditorMode;
		onvalues?: (fv: Record<string, unknown>) => void;
		onhtml?: (v: string) => void;
		onedit?: () => void;
	} = $props();

	interface ProductType { slug: string; label: string }
	interface Product { id: string; slug: string; name: string }
	interface Provider { provider_id: string; name: string; price_from?: number | null; offer_url?: string }

	let types = $state<ProductType[]>([]);
	// `initial` seeds an edit — capture once; a later prop change must not
	// clobber in-progress edits.
	let typeSlug = $state(untrack(() => initial?.product_type_slug ?? ''));
	let products = $state<Product[]>([]);
	let productSlug = $state(untrack(() => initial?.product_slug ?? ''));
	let productId = $state(untrack(() => initial?.product_id ?? ''));
	let rating = $state<number>(untrack(() => initial?.rating ?? 0));
	let pros = $state<string>(untrack(() => initial?.pros ?? ''));
	let cons = $state<string>(untrack(() => initial?.cons ?? ''));
	let providers = $state<Provider[]>(untrack(() => initial?.providers ?? []));
	let picked = $state<Set<string>>(untrack(() => new Set((initial?.providers ?? []).map((p: Provider) => p.provider_id))));
	// An edit's stored repeater is authoritative until the provider directory
	// successfully loads. A transient picker/API failure must not emit an empty
	// providers array and clobber the saved review in composer state.
	let storedProviders = untrack(() => Array.isArray(initial?.providers) ? [...initial.providers] as Provider[] : []);
	let providerDirectoryLoaded = $state(false);

	async function loadProducts() {
		products = [];
		if (!typeSlug) return;
		const res = await api.get<{ items?: Product[] }>(`/products?type=${encodeURIComponent(typeSlug)}&limit=100`);
		products = res?.data?.items ?? [];
	}

	async function loadProviders(selectAll: boolean): Promise<boolean> {
		providers = [];
		if (!productSlug) return false;
		const res = await api.get<{ items?: Provider[] }>(`/products/${encodeURIComponent(productSlug)}/providers`);
		if (res?.error) return false;
		providers = res?.data?.items ?? [];
		if (selectAll) {
			// New selection: default-check every provider — reviewer prunes to
			// what they evaluated. Edit hydration instead preserves the stored set.
			picked = new Set(providers.map((p) => p.provider_id));
		} else {
			const linked = new Set(providers.map((p) => p.provider_id));
			picked = new Set([...picked].filter((id) => linked.has(id)));
		}
		return true;
	}

	onMount(async () => {
		const res = await api.get<{ items?: { slug: string; label: string }[] }>('/products/types');
		types = res?.data?.items ?? [];
		if (!typeSlug) return;
		await loadProducts();
		// Rows written before product_id became authoritative can heal their
		// immutable key from the slug the first time they are opened for edit.
		if (!productId && productSlug) productId = products.find((p) => p.slug === productSlug)?.id ?? '';
		if (productSlug) providerDirectoryLoaded = await loadProviders(false);
		emit();
	});

	async function pickType() {
		productSlug = '';
		productId = '';
		providers = [];
		storedProviders = [];
		providerDirectoryLoaded = false;
		picked = new Set();
		emit();
		await loadProducts();
		emit();
	}

	async function pickProduct() {
		productId = products.find((p) => p.slug === productSlug)?.id ?? '';
		providers = [];
		storedProviders = [];
		providerDirectoryLoaded = false;
		picked = new Set();
		emit();
		providerDirectoryLoaded = await loadProviders(true);
		emit();
	}

	function toggleProvider(id: string) {
		const next = new Set(picked);
		next.has(id) ? next.delete(id) : next.add(id);
		picked = next;
		onedit();
		emit();
	}

	function emit() {
		const source = providerDirectoryLoaded || providers.length > 0 ? providers : storedProviders;
		onvalues({
			product_type_slug: typeSlug,
			product_id: productId,
			product_slug: productSlug,
			rating,
			pros,
			cons,
			providers: source.filter((p) => picked.has(p.provider_id)),
		});
	}
</script>

<div class="review-form">
	<label class="fld">
		<span>{t('review.product_type', 'Product type')}</span>
		<select bind:value={typeSlug} onchange={() => { onedit(); pickType(); }}>
			<option value="">—</option>
			{#each types as ty (ty.slug)}<option value={ty.slug}>{ty.label}</option>{/each}
		</select>
	</label>

	<label class="fld">
		<span>{t('review.product', 'Product')}</span>
		<select bind:value={productSlug} onchange={() => { onedit(); pickProduct(); }} disabled={!typeSlug}>
			<option value="">—</option>
			{#each products as p (p.slug)}<option value={p.slug}>{p.name}</option>{/each}
		</select>
	</label>

	<label class="fld">
		<span>{t('review.rating', 'Rating')}</span>
		<div class="stars">
			{#each [1, 2, 3, 4, 5] as n}
				<button type="button" class="star" class:on={rating >= n} onclick={() => { rating = n; onedit(); emit(); }}>★</button>
			{/each}
		</div>
	</label>

	<div class="grid gap-3 sm:grid-cols-2">
		<label class="fld">
			<span>{t('review.pros', 'Pros')}</span>
			<textarea rows="3" bind:value={pros} oninput={() => { onedit(); emit(); }}></textarea>
		</label>
		<label class="fld">
			<span>{t('review.cons', 'Cons')}</span>
			<textarea rows="3" bind:value={cons} oninput={() => { onedit(); emit(); }}></textarea>
		</label>
	</div>

	{#if providers.length}
		<fieldset class="fld">
			<legend>{t('review.providers', 'Providers')}</legend>
			{#each providers as p (p.provider_id)}
				<label class="prov">
					<input type="checkbox" checked={picked.has(p.provider_id)} onchange={() => toggleProvider(p.provider_id)} />
					{p.name}
					{#if p.price_from}<span class="price">{p.price_from}</span>{/if}
				</label>
			{/each}
		</fieldset>
	{/if}

	<PostEditor {html} {onedit} {onhtml} defaultMode={defaultEditor} />
</div>

<style>
	.review-form { display: flex; flex-direction: column; gap: 0.75rem; }
	.fld { display: flex; flex-direction: column; gap: 0.25rem; font-size: 0.875rem; }
	.fld > span, legend { font-weight: 600; }
	select, textarea { padding: 0.5rem; border: 1px solid var(--color-border, #e2e8f0); border-radius: 0.5rem; }
	.stars { display: flex; gap: 0.125rem; font-size: 1.5rem; }
	.star { background: none; border: none; cursor: pointer; color: var(--color-muted-foreground, #94a3b8); padding: 0; }
	.star.on { color: #f59e0b; }
	.prov { display: flex; align-items: center; gap: 0.5rem; padding: 0.25rem 0; }
	.price { color: var(--color-muted-foreground, #64748b); }
</style>
