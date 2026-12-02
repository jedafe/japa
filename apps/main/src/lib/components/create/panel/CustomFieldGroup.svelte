<script lang="ts">
	import type { CustomFieldDef, GeoCountry, MediaAsset } from '#lib/types/index.js';
	import Autocomplete from '../Autocomplete.svelte';
	import type { AutocompleteItem } from '../Autocomplete.svelte';
	import { MultiAutocomplete } from '@japaconnect/ui';
	import MediaLibraryModal from '#lib/components/media/MediaLibraryModal.svelte';
	import { ImagePlus, X } from 'lucide-svelte';
	import { staticAutocompleteFetcher } from '#lib/autocomplete.js';
	import { api } from '#lib/api/client.js';
	import { listCountries } from '#lib/api/geo.js';
	import { listCurrencies } from '#lib/api/hub.js';
	import { isoToLocalDateTime } from '#lib/utils/datetime.js';
	import { page } from '$app/state';
	import { currencyName, currencySymbol, type CurrencyInfo } from '#lib/utils/currency.js';
	import { t } from '#lib/i18n/index.js';
	import { customFieldOptionSource as optionSource, tagSlugify } from '../customFieldSources.js';

	interface Props {
		fields: CustomFieldDef[];
		values: Record<string, unknown>;
		onvalues: (v: Record<string, unknown>) => void;
		onedit: () => void;
		/** §58 — the host entity's resolved country currency (e.g. the wiki
		 *  page's space currency); denomination fallback for
		 *  currency/price_range fields with no options.currency_code. */
		contextCurrencyCode?: string;
		/** content.max_tags — enforced when a sourced repeater is the
		 *  canonical tag editor (§06/§14). */
		maxTagItems?: number;
	}

	let { fields, values, onvalues, onedit, contextCurrencyCode = '', maxTagItems }: Props = $props();

	function setField(key: string, val: unknown) {
		onvalues({ ...values, [key]: val });
		onedit();
	}

	// §80 Wiki-Only Attractions — image_single/image_multi/media fields
	// pick platform media (library, upload, stock) via the shared media
	// modal. Stored values carry {id, url?, alt?} — id+alt are what the
	// backend's parseMediaFieldRefs reads; url rides along so the editor
	// can thumbnail both pre-existing resolved values and fresh picks.
	interface MediaRef {
		id: string;
		url?: string;
		alt?: string;
	}
	const MEDIA_FIELD_TYPES = new Set(['image_single', 'image_multi', 'media']);
	let mediaPickerKey = $state<string | null>(null);

	function mediaItemsOf(field: CustomFieldDef): MediaRef[] {
		let probe: unknown = values[field.key];
		if (probe === null || probe === undefined || probe === '') return [];
		// Unwrap the {"value": …} envelope some writes produce.
		if (typeof probe === 'object' && !Array.isArray(probe) && 'value' in probe) {
			probe = (probe as Record<string, unknown>).value;
		}
		const toRef = (el: unknown): MediaRef | null => {
			if (typeof el === 'string' && el) return { id: el };
			if (el && typeof el === 'object' && !Array.isArray(el)) {
				const o = el as Record<string, unknown>;
				if (typeof o.id !== 'string' || o.id === '') return null;
				return {
					id: o.id,
					url: typeof o.url === 'string' ? o.url : undefined,
					alt: typeof o.alt === 'string' ? o.alt : undefined
				};
			}
			return null;
		};
		if (Array.isArray(probe)) return probe.map(toRef).filter((x): x is MediaRef => x !== null);
		const one = toRef(probe);
		return one ? [one] : [];
	}

	function mediaAddItem(field: CustomFieldDef, asset: MediaAsset) {
		const item: MediaRef = { id: asset.id };
		if (asset.url) item.url = asset.url;
		if (asset.alt_text) item.alt = asset.alt_text;
		if (field.field_type === 'image_single') {
			setField(field.key, item);
			return;
		}
		setField(field.key, [...mediaItemsOf(field), item]);
	}

	function mediaRemoveItem(field: CustomFieldDef, idx: number) {
		if (field.field_type === 'image_single') {
			setField(field.key, '');
			return;
		}
		const arr = mediaItemsOf(field);
		arr.splice(idx, 1);
		setField(field.key, arr);
	}

	// Repeater helpers — add/remove/move items. Plain repeaters store
	// string[]; when options.item_fields is set (§06) each row is an object
	// with one entry per declared sub-key (e.g. {name, link}).
	interface RepeaterItemField {
		key: string;
		label: string;
		type?: string;
		full?: boolean;
		parts?: string[];
	}
	function repeaterItemFields(field: CustomFieldDef): RepeaterItemField[] {
		const opts = field.options;
		if (opts && !Array.isArray(opts) && Array.isArray((opts as { item_fields?: unknown }).item_fields)) {
			return (opts as { item_fields: RepeaterItemField[] }).item_fields;
		}
		return [];
	}
	// options.item_label gives structured items an ordinal header ("Step 3");
	// without it the card falls back to a bare "#3".
	function repeaterItemLabel(field: CustomFieldDef, idx: number): string {
		const opts = field.options;
		const lbl =
			opts && !Array.isArray(opts) ? (opts as { item_label?: string }).item_label?.trim() : undefined;
		return lbl ? `${lbl} ${idx + 1}` : `#${idx + 1}`;
	}
	function repeaterInputType(sf: RepeaterItemField): string {
		// Sub-fields carry a semantic type (number/url/date/email/tel) that maps
		// onto native input types; anything else stays text.
		return sf.type === 'number' || sf.type === 'url' || sf.type === 'date' || sf.type === 'email' || sf.type === 'tel'
			? sf.type
			: 'text';
	}
	// New-item seeds are type-aware: nested repeaters start as [] so the
	// sub-list editor renders immediately; everything else starts ''.
	function repeaterAdd(key: string, itemFields: RepeaterItemField[] = []) {
		const arr = Array.isArray(values[key]) ? [...(values[key] as unknown[])] : [];
		arr.push(
			itemFields.length
				? Object.fromEntries(itemFields.map((f) => [f.key, f.type === 'repeater' ? [] : '']))
				: ''
		);
		setField(key, arr);
	}
	function repeaterSetItem(key: string, idx: number, sf: RepeaterItemField, val: string) {
		const arr = Array.isArray(values[key]) ? [...(values[key] as unknown[])] : [];
		const cur = typeof arr[idx] === 'object' && arr[idx] !== null ? (arr[idx] as Record<string, unknown>) : {};
		// number-typed sub-fields store a real number so the public rendering
		// (e.g. "30 days") and HowTo JSON-LD see the same shape the API emits.
		arr[idx] = { ...cur, [sf.key]: sf.type === 'number' && val !== '' ? Number(val) : val };
		setField(key, arr);
	}
	// Nested repeater (type:'repeater' sub-field) — item[subKey] is a
	// string[]. A stored string upgrades to a one-element list on first edit
	// so rows seeded before the field became a repeater stay editable.
	function repeaterSubList(item: unknown, subKey: string): string[] {
		if (typeof item !== 'object' || item === null) return [];
		const v = (item as Record<string, unknown>)[subKey];
		if (Array.isArray(v)) return v.map((s) => String(s ?? ''));
		return typeof v === 'string' && v ? [v] : [];
	}
	function repeaterSubWrite(key: string, idx: number, subKey: string, list: string[]) {
		const arr = Array.isArray(values[key]) ? [...(values[key] as unknown[])] : [];
		const cur = typeof arr[idx] === 'object' && arr[idx] !== null ? (arr[idx] as Record<string, unknown>) : {};
		arr[idx] = { ...cur, [subKey]: list };
		setField(key, arr);
	}
	function repeaterSubSet(key: string, idx: number, subKey: string, sIdx: number, val: string) {
		const item = Array.isArray(values[key]) ? (values[key] as unknown[])[idx] : undefined;
		const list = repeaterSubList(item, subKey);
		list[sIdx] = val;
		repeaterSubWrite(key, idx, subKey, list);
	}
	function repeaterSubAdd(key: string, idx: number, subKey: string) {
		const item = Array.isArray(values[key]) ? (values[key] as unknown[])[idx] : undefined;
		repeaterSubWrite(key, idx, subKey, [...repeaterSubList(item, subKey), '']);
	}
	function repeaterSubRemove(key: string, idx: number, subKey: string, sIdx: number) {
		const item = Array.isArray(values[key]) ? (values[key] as unknown[])[idx] : undefined;
		const list = repeaterSubList(item, subKey);
		list.splice(sIdx, 1);
		repeaterSubWrite(key, idx, subKey, list);
	}
	// Min/max sub-field (type:'minmax') — item[sf.key] is {min,max,currency?};
	// options.parts declares the inputs (default min+max, fee adds currency).
	// Parts stay strings so mid-typing decimals ("2.") isn't clobbered.
	function repeaterMinMaxParts(sf: RepeaterItemField): string[] {
		return Array.isArray(sf.parts) && sf.parts.length ? sf.parts : ['min', 'max'];
	}
	function repeaterMinMax(item: unknown, sf: RepeaterItemField): Record<string, string> {
		const v =
			typeof item === 'object' && item !== null ? (item as Record<string, unknown>)[sf.key] : undefined;
		const parts = repeaterMinMaxParts(sf);
		const out: Record<string, string> = {};
		if (v !== null && v !== undefined && typeof v !== 'object') {
			// Legacy scalar (a string like "₦5,000–₦20,000" or a number like 10
			// from rows seeded before the field became a minmax) seeds the min
			// input so the existing value stays visible and editable — it
			// round-trips as a {min}-only range that renders identically.
			for (const p of parts) out[p] = p === 'min' || !parts.includes('min') && p === parts[0] ? String(v) : '';
			return out;
		}
		const o = v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
		for (const p of parts) {
			const pv = o[p];
			out[p] = pv === null || pv === undefined ? '' : String(pv);
		}
		return out;
	}
	function repeaterSetMinMax(key: string, idx: number, sf: RepeaterItemField, part: string, raw: string) {
		const arr = Array.isArray(values[key]) ? [...(values[key] as unknown[])] : [];
		const cur = typeof arr[idx] === 'object' && arr[idx] !== null ? (arr[idx] as Record<string, unknown>) : {};
		const mm = repeaterMinMax(cur, sf);
		mm[part] = raw;
		const out: Record<string, string> = {};
		for (const p of Object.keys(mm)) {
			if (mm[p].trim() !== '') out[p] = mm[p].trim();
		}
		arr[idx] = { ...cur, [sf.key]: Object.keys(out).length ? out : '' };
		setField(key, arr);
	}
	function repeaterMinMaxPlaceholder(part: string): string {
		if (part === 'min') return t('wiki.price_min', 'Min');
		if (part === 'max') return t('wiki.price_max', 'Max');
		return part.replaceAll('_', ' ').replace(/^./, (c) => c.toUpperCase());
	}
	// Minmax 'currency' part — managed-currency autocomplete. Dropdown rows
	// show "Nigerian Naira (₦)"; the stored value is the ISO code and the
	// selected chip renders the symbol.
	function minmaxCurrencyItems(q: string): AutocompleteItem[] {
		const items = (walletCurrencies ?? []).map((c): AutocompleteItem => ({
			id: c.code,
			label: c.name ? `${c.name}${c.symbol ? ` (${c.symbol})` : ''}` : c.code,
			sublabel: c.code
		}));
		const query = q.toLowerCase().trim();
		return query
			? items.filter((i) => i.label.toLowerCase().includes(query) || i.id.toLowerCase().includes(query))
			: items;
	}
	function minmaxCurrencyChip(mm: Record<string, string>): string | null {
		const code = mm['currency']?.trim();
		if (!code) return null;
		// Managed symbol first, then Intl's narrow symbol, then the raw code —
		// a legacy stored symbol ("₦") falls through to itself via the catch.
		return currencySymbol(code, walletCurrencies) || code;
	}
	function repeaterRemove(key: string, idx: number) {
		const arr = Array.isArray(values[key]) ? [...(values[key] as string[])] : [];
		arr.splice(idx, 1);
		setField(key, arr);
	}
	function repeaterSet(key: string, idx: number, val: string) {
		const arr = Array.isArray(values[key]) ? [...(values[key] as string[])] : [];
		arr[idx] = val;
		setField(key, arr);
	}

	// The three bounds a price_range value carries — typed tuple so part is
	// 'min'|'avg'|'max' in the template.
	const PRICE_PARTS = ['min', 'avg', 'max'] as const;

	// §80 Wiki Topic Pages — price_parts: one input per declared
	// options.parts column, emitting the canonical {parts: {...}} shape
	// normalizePriceParts expects. Draft strings ride alongside `values`
	// like the price_range seeds.
	interface PricePartCol {
		key: string;
		label: string;
		kind?: string;
	}
	function pricePartsCols(field: CustomFieldDef): PricePartCol[] {
		const o = field.options;
		if (o && !Array.isArray(o) && Array.isArray((o as { parts?: unknown }).parts)) {
			return ((o as { parts: unknown[] }).parts).filter(
				(p): p is PricePartCol =>
					p !== null && typeof p === 'object' && typeof (p as PricePartCol).key === 'string'
			);
		}
		return [];
	}
	const partsSeeds = $derived.by(() => {
		const out: Record<string, Record<string, string>> = {};
		for (const f of fields) {
			if (f.field_type !== 'price_parts') continue;
			const v = values[f.key];
			const stored =
				v && typeof v === 'object' && !Array.isArray(v)
					? (((v as Record<string, unknown>).parts ?? v) as Record<string, unknown>)
					: {};
			const seeds: Record<string, string> = {};
			for (const col of pricePartsCols(f)) {
				const pv = stored[col.key];
				seeds[col.key] = pv === null || pv === undefined ? '' : String(pv);
			}
			out[f.key] = seeds;
		}
		return out;
	});
	let partsEdits = $state<Record<string, Record<string, string>>>({});

	function partDraft(field: CustomFieldDef, key: string): string {
		return partsEdits[field.key]?.[key] ?? partsSeeds[field.key]?.[key] ?? '';
	}

	// Emits {parts: {key: raw}} — numeric strings coerce server-side; all
	// cleared collapses to '' (the shared "no value" convention).
	function setPartDraft(field: CustomFieldDef, key: string, raw: string) {
		const cur: Record<string, string> = {
			...(partsSeeds[field.key] ?? {}),
			...(partsEdits[field.key] ?? {})
		};
		cur[key] = raw;
		partsEdits = { ...partsEdits, [field.key]: cur };
		const out: Record<string, unknown> = {};
		for (const col of pricePartsCols(field)) {
			const v = cur[col.key] ?? '';
			if (v !== '') out[col.key] = v;
		}
		setField(field.key, Object.keys(out).length > 0 ? { parts: out } : '');
	}

	// §06/§80 price_range — three bound inputs (min / avg / max) emitting one
	// structured {min?, avg?, max?} value. Raw-string drafts ride alongside
	// `values` so partial keystrokes ("2.") aren't clobbered by the
	// round-trip through the parent; seeds re-derive whenever the stored
	// object changes (post-submit refetch, dialog reseed).
	const priceSeeds = $derived.by(() => {
		const out: Record<string, Record<'min' | 'avg' | 'max', string>> = {};
		for (const f of fields) {
			if (f.field_type !== 'price_range') continue;
			const v = values[f.key];
			const o =
				v && typeof v === 'object' && !Array.isArray(v)
					? (v as Record<string, unknown>)
					: {};
			out[f.key] = {
				min: typeof o.min === 'number' && Number.isFinite(o.min) ? String(o.min) : '',
				avg: typeof o.avg === 'number' && Number.isFinite(o.avg) ? String(o.avg) : '',
				max: typeof o.max === 'number' && Number.isFinite(o.max) ? String(o.max) : ''
			};
		}
		return out;
	});
	let priceEdits = $state<Record<string, Record<'min' | 'avg' | 'max', string>>>({});

	function pricePart(field: CustomFieldDef, part: 'min' | 'avg' | 'max'): string {
		return priceEdits[field.key]?.[part] ?? priceSeeds[field.key]?.[part] ?? '';
	}

	// Emits the structured object the backend normalizePriceRange expects;
	// all three cleared collapses to '' (the shared "no value" convention).
	function setPricePart(field: CustomFieldDef, part: 'min' | 'avg' | 'max', raw: string) {
		const cur: Record<'min' | 'avg' | 'max', string> = {
			...(priceSeeds[field.key] ?? { min: '', avg: '', max: '' }),
			...(priceEdits[field.key] ?? {})
		};
		cur[part] = raw;
		priceEdits = { ...priceEdits, [field.key]: cur };
		const out: Record<string, number> = {};
		for (const p of ['min', 'avg', 'max'] as const) {
			const n = Number(cur[p]);
			if (cur[p] !== '' && Number.isFinite(n)) out[p] = n;
		}
		setField(field.key, Object.keys(out).length > 0 ? out : '');
	}

	// Multiselect helpers — toggle a value in/out of the array. Stored
	// values may arrive bare ([…]) or wrapped ({"values":[…]}) depending
	// on the writer — unwrap before checking.
	function multiselectValues(key: string): string[] {
		let v: unknown = values[key];
		if (v !== null && typeof v === 'object' && !Array.isArray(v)) {
			const o = v as Record<string, unknown>;
			v = 'values' in o ? o.values : 'value' in o ? o.value : v;
		}
		return Array.isArray(v) ? (v as string[]) : [];
	}
	function multiselectToggle(key: string, opt: string) {
		const arr = [...multiselectValues(key)];
		const i = arr.indexOf(opt);
		if (i >= 0) arr.splice(i, 1);
		else arr.push(opt);
		setField(key, arr);
	}
	function multiselectChecked(key: string, opt: string): boolean {
		return multiselectValues(key).includes(opt);
	}

	const label = (f: CustomFieldDef) => f.label + (f.is_required ? ' *' : '');

	// §06 'suggest' fields: type-ahead over the field's options list; the
	// Autocomplete's allowFreeText mode also accepts a typed value that is
	// not in the list.
	// options may be an array (select/suggest/multiselect) or an object
	// config (repeater item_fields, number min/max) — optionList normalizes.
	function optionList(field: CustomFieldDef): (string | { value: string; label: string })[] {
		return Array.isArray(field.options) ? field.options : [];
	}

	// §06/§58 'currency'/'price_range' fields are denominated by the field's
	// {currency_code} option, else the host entity's resolved country
	// currency — show the managed symbol/code as an adornment so the
	// amount's denomination is visible in the input.
	const layoutCurrencies = $derived(page.data.currencies as CurrencyInfo[] | undefined);
	function fieldCurrencySymbol(field: CustomFieldDef): string {
		if (field.field_type !== 'currency' && field.field_type !== 'price_range' && field.field_type !== 'price_parts') return '';
		const o = field.options;
		const code =
			o && !Array.isArray(o) && typeof (o as { currency_code?: unknown }).currency_code === 'string'
				? ((o as { currency_code: string }).currency_code)
				: contextCurrencyCode;
		return code ? currencySymbol(code, layoutCurrencies) || code : '';
	}

	let geoCountries = $state<GeoCountry[] | null>(null);
	$effect(() => {
		if (
			geoCountries === null &&
			fields.some((f) => (f.field_type === 'suggest' || f.field_type === 'repeater') && optionSource(f) === 'geo_countries')
		) {
			geoCountries = [];
			listCountries()
				.then((c) => (geoCountries = c))
				.catch(() => (geoCountries = []));
		}
	});

	// §109/§94 — 'suggest' fields can also source the tool catalogs:
	// {"source":"eca_providers"} pulls GET /eca/providers (public) and
	// {"source":"credential_professions"} pulls /credentials/professions.
	// Both store the row slug (matching the ?provider=/?profession= filter
	// convention). A flagged-off tool's endpoint 404s — the field degrades
	// to an empty suggest the way a missing country list would.
	type SlugOption = { slug: string; name: string };
	type TagOption = { slug: string; name: string };
	let ecaProviders = $state<SlugOption[] | null>(null);
	$effect(() => {
		if (
			ecaProviders === null &&
			fields.some((f) => f.field_type === 'suggest' && optionSource(f) === 'eca_providers')
		) {
			ecaProviders = [];
			api.get<SlugOption[]>('/eca/providers')
				.then((r) => (ecaProviders = r.data ?? []))
				.catch(() => (ecaProviders = []));
		}
	});
	let credentialProfessions = $state<SlugOption[] | null>(null);
	$effect(() => {
		if (
			credentialProfessions === null &&
			fields.some((f) => f.field_type === 'suggest' && optionSource(f) === 'credential_professions')
		) {
			credentialProfessions = [];
			api.get<SlugOption[]>('/credentials/professions')
				.then((r) => (credentialProfessions = r.data ?? []))
				.catch(() => (credentialProfessions = []));
		}
	});

	// Tags are server-searched because the directory can be large. The initial
	// page seeds chip labels for restored drafts; query results are merged into
	// the same cache as the user searches.
	let tagOptions = $state<TagOption[] | null>(null);
	$effect(() => {
		if (
			tagOptions === null &&
			fields.some((f) => (f.field_type === 'suggest' || f.field_type === 'repeater') && optionSource(f) === 'tags')
		) {
			tagOptions = [];
			api.get<TagOption[]>('/tags?page_size=100&sort=name')
				.then((r) => (tagOptions = r.data ?? []))
				.catch(() => (tagOptions = []));
		}
	});

	function rememberTags(rows: TagOption[]) {
		const bySlug = new Map((tagOptions ?? []).map((tag) => [tag.slug, tag]));
		for (const row of rows) bySlug.set(row.slug, row);
		tagOptions = [...bySlug.values()];
	}

	function addTagOption(query: string): Promise<AutocompleteItem | null> {
		const slug = tagSlugify(query);
		if (!slug) return Promise.resolve(null);
		const existing = (tagOptions ?? []).find((tag) => tag.slug === slug);
		const name = existing?.name ?? query.trim();
		if (!existing) rememberTags([{ slug, name }]);
		return Promise.resolve({ id: slug, label: name, sublabel: `#${slug}` });
	}

	// Managed currency list (Control → Currencies). Fetched lazily when a
	// field declares options {"source":"wallet_currencies"} OR a repeater
	// item_field uses minmax with a 'currency' part — select fields and the
	// minmax autocomplete store the currency code (e.g. "USD") as the value.
	let walletCurrencies = $state<{ code: string; name: string; symbol: string }[] | null>(null);
	$effect(() => {
		if (
			walletCurrencies === null &&
			fields.some(
				(f) =>
					optionSource(f) === 'wallet_currencies' ||
					(f.field_type === 'repeater' &&
						repeaterItemFields(f).some(
							(sf) => sf.type === 'minmax' && repeaterMinMaxParts(sf).includes('currency')
						))
			)
		) {
			walletCurrencies = [];
			listCurrencies()
				.then((r) => (walletCurrencies = r.data ?? []))
				.catch(() => (walletCurrencies = []));
		}
	});

	function currencyItems(q: string): AutocompleteItem[] {
		const items = (walletCurrencies ?? []).map((c): AutocompleteItem => ({
			id: c.code,
			label: c.name ? `${c.code} — ${c.name}` : c.code,
			sublabel: c.symbol
		}));
		const query = q.toLowerCase().trim();
		return query
			? items.filter((i) => i.label.toLowerCase().includes(query) || i.id.toLowerCase().includes(query))
			: items;
	}

	function suggestItems(field: CustomFieldDef, q: string): Promise<AutocompleteItem[]> {
		if (optionSource(field) === 'geo_countries') {
			const items = (geoCountries ?? []).map((c): AutocompleteItem => ({
				id: c.geo_code,
				label: c.name,
				sublabel: c.geo_code
			}));
			const query = q.toLowerCase().trim();
			return Promise.resolve(
				query ? items.filter((i) => i.label.toLowerCase().includes(query) || i.id.toLowerCase() === query) : items
			);
		}
		if (optionSource(field) === 'wallet_currencies') {
			return Promise.resolve(currencyItems(q));
		}
		if (optionSource(field) === 'tags') {
			return api
				.get<TagOption[]>(`/tags?q=${encodeURIComponent(q)}&page_size=20&sort=name`)
				.then((r) => {
					const rows = r.data ?? [];
					rememberTags(rows);
					return rows.map((tag): AutocompleteItem => ({
						id: tag.slug,
						label: tag.name,
						sublabel: `#${tag.slug}`
					}));
				})
				.catch(() => []);
		}
		if (optionSource(field) === 'eca_providers' || optionSource(field) === 'credential_professions') {
			const rows = optionSource(field) === 'eca_providers' ? ecaProviders : credentialProfessions;
			const items = (rows ?? []).map((p): AutocompleteItem => ({
				id: p.slug,
				label: p.name,
				sublabel: p.slug
			}));
			const query = q.toLowerCase().trim();
			return Promise.resolve(
				query ? items.filter((i) => i.label.toLowerCase().includes(query) || i.id.toLowerCase() === query) : items
			);
		}
		const items = optionList(field).map((o): AutocompleteItem => {
			const opt = typeof o === 'object' ? o : { value: o, label: o };
			return { id: opt.value || opt.label, label: opt.label || opt.value };
		});
		const query = q.toLowerCase().trim();
		return Promise.resolve(query ? items.filter((i) => i.label.toLowerCase().includes(query)) : items);
	}

	// Managed suggest sources store the canonical id (geo_code / currency
	// code), not the label — the chip must re-resolve it or the field would
	// show raw codes. Free-form sources store labels already; fall back to
	// the raw value when the list hasn't loaded or the code is unknown.
	function suggestLabel(field: CustomFieldDef, val: string): string {
		if (!val) return '';
		if (optionSource(field) === 'geo_countries') {
			return geoCountries?.find((c) => c.geo_code === val)?.name ?? val;
		}
		if (optionSource(field) === 'wallet_currencies') {
			return currencyName(val, walletCurrencies) || val;
		}
		if (optionSource(field) === 'tags') {
			return tagOptions?.find((tag) => tag.slug === val)?.name ?? val;
		}
		if (optionSource(field) === 'eca_providers' || optionSource(field) === 'credential_professions') {
			const rows = optionSource(field) === 'eca_providers' ? ecaProviders : credentialProfessions;
			return rows?.find((p) => p.slug === val)?.name ?? val;
		}
		return val;
	}

	function sourceLabels(field: CustomFieldDef): Record<string, string> {
		if (optionSource(field) === 'geo_countries') {
			return Object.fromEntries((geoCountries ?? []).map((c) => [c.geo_code, c.name]));
		}
		if (optionSource(field) === 'tags') {
			return Object.fromEntries((tagOptions ?? []).map((tag) => [tag.slug, tag.name]));
		}
		if (optionSource(field) === 'wallet_currencies') {
			return Object.fromEntries((walletCurrencies ?? []).map((c) => [c.code, c.name ? `${c.code} — ${c.name}` : c.code]));
		}
		if (optionSource(field) === 'eca_providers' || optionSource(field) === 'credential_professions') {
			const rows = optionSource(field) === 'eca_providers' ? ecaProviders : credentialProfessions;
			return Object.fromEntries((rows ?? []).map((row) => [row.slug, row.name]));
		}
		return {};
	}

	function repeaterStrings(key: string): string[] {
		const value = values[key];
		return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : [];
	}

	// 'select' fields render via the shared Autocomplete too — a closed
	// list, so free text stays off. Stored values remain the option `value`
	// (item.id), matching what the native <select> used to save.
	function selectItems(field: CustomFieldDef): AutocompleteItem[] {
		return optionList(field).map((o): AutocompleteItem => {
			const opt = typeof o === 'object' ? o : { value: o, label: o };
			return { id: opt.value || opt.label, label: opt.label || opt.value };
		});
	}
	function selectFetcher(field: CustomFieldDef) {
		if (optionSource(field) === 'wallet_currencies') {
			return (q = '') => Promise.resolve(currencyItems(q));
		}
		return staticAutocompleteFetcher(selectItems(field));
	}
	// Stored select values may arrive bare ("museum") or wrapped
	// ({"value":"museum"}) depending on the writer — unwrap to the scalar
	// option value so the chip seeds correctly.
	function selectValue(key: string): string | null {
		let v: unknown = values[key];
		if (v !== null && typeof v === 'object' && !Array.isArray(v) && 'value' in v) {
			v = (v as Record<string, unknown>).value;
		}
		return typeof v === 'string' && v ? v : null;
	}
	// Resolve a stored option value back to its label for the chip; falls
	// back to the raw value for legacy data saved before {value,label}.
	function selectLabel(field: CustomFieldDef, val: unknown): string | null {
		if (typeof val !== 'string' || !val) return null;
		if (optionSource(field) === 'wallet_currencies') {
			const c = (walletCurrencies ?? []).find((c) => c.code === val);
			return c ? (c.name ? `${c.code} — ${c.name}` : c.code) : val;
		}
		const opt = optionList(field).find((o) => (typeof o === 'object' ? o.value : o) === val);
		return opt ? (typeof opt === 'object' ? opt.label : opt) : val;
	}

	// Field types that should always span the full width of the grid,
	// regardless of how many columns are available. These are complex or
	// tall inputs that don't work well side-by-side.
	const FULL_WIDTH_TYPES = new Set([
		'textarea',
		'rich_text',
		'repeater',
		'multiselect',
		'price_range',
		'price_parts',
		'group',
		'image_single',
		'image_multi',
		'media'
	]);

	function isFullWidth(field: CustomFieldDef): boolean {
		return FULL_WIDTH_TYPES.has(field.field_type);
	}
</script>

<div class="cf-grid">
{#each fields as field (field.id)}
	<div class="cf-field" class:cf-field-full={isFullWidth(field)}>
		{#if field.field_type === 'boolean'}
			<label class="cf-checkbox">
				<input
					type="checkbox"
					checked={values[field.key] === true}
					onchange={(e) => setField(field.key, e.currentTarget.checked)}
				/>
				<span>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</span>
			</label>
		{:else if field.field_type === 'select'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<Autocomplete
				id={field.key}
				placeholder={field.placeholder ?? field.label}
				emptyMessage={t('common.no_results', 'No results found')}
				fetcher={selectFetcher(field)}
				initialFetcher={selectFetcher(field)}
				selectedId={selectValue(field.key)}
				selectedLabel={selectLabel(field, selectValue(field.key))}
				onSelect={(item) => setField(field.key, item.id)}
				onClear={() => setField(field.key, '')}
			/>
		{:else if field.field_type === 'suggest'}
			<!-- Managed sources (geo_countries, tags, wallet_currencies) store
			     the canonical item.id (geo_code / tag slug / currency code) —
			     storing the label would break downstream lookups. Option-list
			     suggests keep the label, which is their value. -->
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<Autocomplete
				id={field.key}
				placeholder={field.placeholder ?? field.label}
				emptyMessage={t('common.no_results', 'No results found')}
				fetcher={(q) => suggestItems(field, q)}
				initialFetcher={() => suggestItems(field, '')}
				selectedId={typeof values[field.key] === 'string' && values[field.key] ? (values[field.key] as string) : null}
				selectedLabel={typeof values[field.key] === 'string' ? suggestLabel(field, values[field.key] as string) : null}
				onSelect={(item) => setField(field.key, optionSource(field) ? item.id : item.label)}
				onClear={() => setField(field.key, '')}
				allowFreeText={optionSource(field) === null}
			/>
		{:else if field.field_type === 'multiselect'}
			<span class="cf-label">{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</span>
			<div class="cf-multiselect">
			{#each optionList(field) as opt (typeof opt === 'object' ? opt.value : opt)}
				{@const optValue = typeof opt === 'object' ? opt.value : opt}
				{@const optLabel = typeof opt === 'object' ? opt.label : opt}
				<label class="cf-checkbox">
					<input
						type="checkbox"
						checked={multiselectChecked(field.key, optValue)}
						onchange={() => multiselectToggle(field.key, optValue)}
					/>
					<span>{optLabel}</span>
				</label>
			{/each}
			</div>
		{:else if field.field_type === 'price_range'}
			<!-- §80 Itemized Pricing — one field, three bounds; emits the
			     {min?,avg?,max?} object normalizePriceRange expects. -->
			{@const curSym = fieldCurrencySymbol(field)}
			<span class="cf-label">{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}{#if curSym} <span class="cf-price-currency">({curSym})</span>{/if}</span>
			<div class="cf-price-range">
				{#each PRICE_PARTS as part}
					<label class="cf-price-bound">
						<span class="cf-price-bound-label">{t(`wiki.price_${part}`, part.toUpperCase())}</span>
						<input
							type="number"
							class="cf-input"
							step="any"
							value={pricePart(field, part)}
							oninput={(e) => setPricePart(field, part, e.currentTarget.value)}
						/>
					</label>
				{/each}
			</div>
		{:else if field.field_type === 'price_parts'}
			<!-- §80 Wiki Topic Pages — one field is one heterogeneous table row;
			     one input per declared options.parts column. -->
			{@const cols = pricePartsCols(field)}
			{@const curSym = fieldCurrencySymbol(field)}
			<span class="cf-label">{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}{#if curSym} <span class="cf-price-currency">({curSym})</span>{/if}</span>
			<div class="cf-price-range">
				{#each cols as col (col.key)}
					<label class="cf-price-bound">
						<span class="cf-price-bound-label">{col.label || col.key}</span>
						<input
							type={col.kind === 'text' ? 'text' : 'number'}
							class="cf-input"
							step="any"
							min={col.kind === 'text' ? undefined : '0'}
							value={partDraft(field, col.key)}
							oninput={(e) => setPartDraft(field, col.key, e.currentTarget.value)}
						/>
					</label>
				{/each}
			</div>
		{:else if field.field_type === 'number' || field.field_type === 'currency' || field.field_type === 'percentage' || field.field_type === 'rating'}
			{@const curSym = fieldCurrencySymbol(field)}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<div class="cf-money-wrap" class:cf-money-active={curSym}>
				<input
					id={field.key}
					type="number"
					class="cf-input"
					placeholder={field.placeholder ?? ''}
					value={values[field.key] ?? ''}
					step={field.field_type === 'rating' ? '1' : 'any'}
					min={field.field_type === 'rating' ? '1' : undefined}
					max={field.field_type === 'rating' ? '5' : undefined}
					oninput={(e) => setField(field.key, e.currentTarget.valueAsNumber)}
				/>
				{#if curSym}<span class="cf-money-symbol">{curSym}</span>{/if}
			</div>
		{:else if field.field_type === 'date'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="date"
				class="cf-input"
				value={values[field.key] ?? ''}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{:else if field.field_type === 'datetime'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="datetime-local"
				class="cf-input"
				value={isoToLocalDateTime(typeof values[field.key] === 'string' ? (values[field.key] as string) : null) ?? ''}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{:else if field.field_type === 'time'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="time"
				class="cf-input"
				value={values[field.key] ?? ''}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{:else if field.field_type === 'duration'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="text"
				class="cf-input"
				placeholder={t('create.custom_fields.duration_placeholder', 'e.g. 2 weeks, 3 months, 30 days')}
				value={values[field.key] ?? ''}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{:else if field.field_type === 'textarea'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<textarea
				id={field.key}
				class="cf-input cf-textarea"
				rows="3"
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			>{values[field.key] ?? ''}</textarea>
		{:else if field.field_type === 'url'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="url"
				class="cf-input"
				placeholder={field.placeholder ?? ''}
				value={values[field.key] ?? ''}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{:else if field.field_type === 'email'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="email"
				class="cf-input"
				placeholder={field.placeholder ?? ''}
				value={values[field.key] ?? ''}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{:else if field.field_type === 'phone'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="tel"
				class="cf-input"
				placeholder={field.placeholder ?? ''}
				value={values[field.key] ?? ''}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{:else if field.field_type === 'color'}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="color"
				class="cf-color"
				value={values[field.key] ?? '#000000'}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{:else if field.field_type === 'repeater'}
			{@const itemFields = repeaterItemFields(field)}
			<span class="cf-label">{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</span>
			<div class="cf-repeater">
				{#if !itemFields.length && optionSource(field)}
					<MultiAutocomplete
						id={field.key}
						placeholder={field.placeholder ?? field.label}
						emptyMessage={t('common.no_results', 'No results found')}
						fetcher={(q) => suggestItems(field, q)}
						initialFetcher={() => suggestItems(field, '')}
						values={repeaterStrings(field.key)}
						labels={sourceLabels(field)}
						onchange={(items) => setField(field.key, items)}
						clearLabel={t('common.clear', 'Clear')}
						loadingLabel={t('common.loading', 'Loading...')}
						removeLabel={t('common.remove', 'Remove')}
						maxValues={optionSource(field) === 'tags' ? maxTagItems : undefined}
						addActionLabel={optionSource(field) === 'tags' ? t('create.action.add_tag', 'Add tag "{query}"') : undefined}
						onAdd={optionSource(field) === 'tags' ? addTagOption : undefined}
					/>
				{:else}
				{#each (Array.isArray(values[field.key]) ? (values[field.key] as unknown[]) : []) as item, idx (idx)}
					{#if itemFields.length}
						<!-- Structured item: labeled card, sub-fields in a
						     two-column grid (`full` items span both columns). -->
						<div class="cf-repeater-card">
							<div class="cf-repeater-card-head">
								<span class="cf-repeater-card-index">{repeaterItemLabel(field, idx)}</span>
								<button type="button" class="cf-repeater-remove" onclick={() => repeaterRemove(field.key, idx)} aria-label={t('common.remove', 'Remove')}>×</button>
							</div>
							<div class="cf-repeater-grid">
								{#each itemFields as sf (sf.key)}
									{#if sf.type === 'textarea'}
										<label class="cf-repeater-field" class:cf-repeater-field-full={sf.full}>
											<span class="cf-repeater-field-label">{sf.label}</span>
											<textarea
												class="cf-input cf-repeater-textarea"
												rows="2"
												value={typeof item === 'object' && item !== null ? ((item as Record<string, unknown>)[sf.key] as string ?? '') : ''}
												oninput={(e) => repeaterSetItem(field.key, idx, sf, e.currentTarget.value)}
											></textarea>
										</label>
									{:else if sf.type === 'repeater'}
										<!-- Nested string-list sub-field (e.g. what_to_bring). -->
										<div class="cf-repeater-field" class:cf-repeater-field-full={sf.full}>
											<span class="cf-repeater-field-label">{sf.label}</span>
											<div class="cf-subrepeater">
												{#each repeaterSubList(item, sf.key) as sub, sIdx (sIdx)}
													<div class="cf-subrepeater-row">
														<input
															type="text"
															class="cf-input"
															value={sub}
															oninput={(e) => repeaterSubSet(field.key, idx, sf.key, sIdx, e.currentTarget.value)}
														/>
														<button
															type="button"
															class="cf-repeater-remove"
															onclick={() => repeaterSubRemove(field.key, idx, sf.key, sIdx)}
															aria-label={t('common.remove', 'Remove')}
														>×</button>
													</div>
												{/each}
												<button
													type="button"
													class="cf-repeater-add"
													onclick={() => repeaterSubAdd(field.key, idx, sf.key)}
												>+ {t('common.add', 'Add')}</button>
											</div>
										</div>
									{:else if sf.type === 'minmax'}
										<!-- Paired range inputs → {min,max,...} on the sub-key;
										     the 'currency' part is a managed-currency
										     autocomplete (code stored, symbol chip). -->
										<div class="cf-repeater-field" class:cf-repeater-field-full={sf.full}>
											<span class="cf-repeater-field-label">{sf.label}</span>
											<div class="cf-minmax">
												{#each repeaterMinMaxParts(sf) as part (part)}
													{@const mm = repeaterMinMax(item, sf)}
													{#if part === 'currency'}
														<div class="cf-minmax-cur">
															<Autocomplete
																placeholder={repeaterMinMaxPlaceholder(part)}
																emptyMessage={t('common.no_results', 'No results found')}
																fetcher={(q) => Promise.resolve(minmaxCurrencyItems(q))}
																initialFetcher={() => Promise.resolve(minmaxCurrencyItems(''))}
																selectedId={mm['currency']?.trim() ? mm['currency'].trim().toUpperCase() : null}
																selectedLabel={minmaxCurrencyChip(mm)}
																onSelect={(it) => repeaterSetMinMax(field.key, idx, sf, 'currency', it.id)}
																onClear={() => repeaterSetMinMax(field.key, idx, sf, 'currency', '')}
																allowFreeText
																compact
															/>
														</div>
													{:else}
														<input
															type="number"
															class="cf-input"
															step="any"
															placeholder={repeaterMinMaxPlaceholder(part)}
															value={mm[part] ?? ''}
															oninput={(e) => repeaterSetMinMax(field.key, idx, sf, part, e.currentTarget.value)}
														/>
													{/if}
												{/each}
											</div>
										</div>
									{:else}
										<label class="cf-repeater-field" class:cf-repeater-field-full={sf.full}>
											<span class="cf-repeater-field-label">{sf.label}</span>
											<input
												type={repeaterInputType(sf)}
												class="cf-input"
												value={typeof item === 'object' && item !== null ? ((item as Record<string, unknown>)[sf.key] as string ?? '') : ''}
												oninput={(e) => repeaterSetItem(field.key, idx, sf, e.currentTarget.value)}
											/>
										</label>
									{/if}
								{/each}
							</div>
						</div>
					{:else}
						<div class="cf-repeater-row">
							<input
								type="text"
								class="cf-input"
								placeholder={field.placeholder ?? 'Add item...'}
								value={typeof item === 'string' ? item : ''}
								oninput={(e) => repeaterSet(field.key, idx, e.currentTarget.value)}
							/>
							<button type="button" class="cf-repeater-remove" onclick={() => repeaterRemove(field.key, idx)} aria-label={t('common.remove', 'Remove')}>×</button>
						</div>
					{/if}
				{/each}
				<button type="button" class="cf-repeater-add" onclick={() => repeaterAdd(field.key, itemFields)}>+ {t('common.add', 'Add')}</button>
				{/if}
			</div>
		{:else if field.field_type === 'group'}
			<!-- Group: a labelled container for sub-fields. The sub-fields are
			rendered as separate custom_fields rows by the parent, so this is a
			visual label only. -->
			<div class="cf-group-label">{field.label}</div>
		{:else if MEDIA_FIELD_TYPES.has(field.field_type)}
			<!-- §80 — media picker: thumbnail strip of current refs + an
			     add button opening the shared library/upload/stock modal. -->
			{@const items = mediaItemsOf(field)}
			<span class="cf-label">{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</span>
			<div class="cf-media">
				{#each items as m, i (m.id + '-' + i)}
					<span class="cf-media-thumb">
						{#if m.url}
							<img src={m.url} alt={m.alt ?? ''} loading="lazy" />
						{:else}
							<span class="cf-media-nothumb">{m.alt || m.id.slice(0, 8)}</span>
						{/if}
						<button
							type="button"
							class="cf-media-remove"
							aria-label={t('common.remove', 'Remove')}
							onclick={() => mediaRemoveItem(field, i)}
						><X size={12} /></button>
					</span>
				{/each}
				{#if field.field_type !== 'image_single' || items.length === 0}
					<button
						type="button"
						class="cf-media-add"
						onclick={() => (mediaPickerKey = field.key)}
					>
						<ImagePlus size={15} />
						{t('common.add_image', 'Add image')}
					</button>
				{/if}
			</div>
		{:else}
			<label class="cf-label" for={field.key}>{field.label}{#if field.is_required}<span class="cf-required">*</span>{/if}</label>
			<input
				id={field.key}
				type="text"
				class="cf-input"
				placeholder={field.placeholder ?? ''}
				value={values[field.key] ?? ''}
				oninput={(e) => setField(field.key, e.currentTarget.value)}
			/>
		{/if}
	</div>
{/each}
</div>

{#if mediaPickerKey}
	{@const pickerField = fields.find((f) => f.key === mediaPickerKey)}
	{#if pickerField}
		<MediaLibraryModal
			allowedType={pickerField.field_type === 'media' ? '' : 'image'}
			onSelect={(asset) => {
				mediaAddItem(pickerField, asset);
				mediaPickerKey = null;
			}}
			onClose={() => (mediaPickerKey = null)}
		/>
	{/if}
{/if}

<style>
	.cf-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
		gap: 12px;
	}
	.cf-field {
		display: flex;
		flex-direction: column;
		gap: 4px;
		min-width: 0;
	}
	/* Full-width field types span all grid columns. */
	.cf-field-full {
		grid-column: 1 / -1;
	}
	.cf-label {
		font-size: 0.75rem;
		font-weight: 500;
		color: var(--color-muted);
	}
	.cf-required {
		color: var(--destructive, #dc2626);
		margin-inline-start: 2px;
	}
	.cf-input {
		width: 100%;
		height: 2.375rem;
		padding: 0 14px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		background: var(--color-surface);
		color: var(--color-text);
		font-size: 0.875rem;
		outline: none;
		transition: border-color 0.15s, box-shadow 0.15s;
	}
	.cf-input::placeholder {
		color: var(--color-muted);
	}
	.cf-input:focus {
		border-color: var(--color-primary);
		box-shadow: 0 0 0 3px color-mix(in srgb, var(--color-primary) 15%, transparent);
	}
	.cf-money-wrap {
		position: relative;
	}
	.cf-money-active .cf-input {
		padding-inline-end: 2.25rem;
	}
	.cf-price-currency {
		font-weight: 400;
		color: var(--color-muted);
	}
	.cf-money-symbol {
		position: absolute;
		inset-inline-end: 12px;
		top: 50%;
		transform: translateY(-50%);
		font-size: 0.875rem;
		color: var(--color-muted);
		pointer-events: none;
	}
	.cf-textarea {
		resize: vertical;
		height: auto;
		min-height: 60px;
		font-family: inherit;
	}
	.cf-checkbox {
		display: flex;
		align-items: center;
		gap: 8px;
		font-size: 0.875rem;
		color: var(--color-text);
		cursor: pointer;
	}
	.cf-checkbox input {
		width: 16px;
		height: 16px;
		accent-color: var(--color-primary);
		cursor: pointer;
	}
	.cf-multiselect {
		display: flex;
		flex-direction: column;
		gap: 6px;
		max-height: 160px;
		overflow-y: auto;
		padding: 8px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		background: var(--color-surface);
	}
	.cf-price-range {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 8px;
	}
	.cf-price-bound {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	.cf-price-bound-label {
		font-size: 10px;
		font-weight: 500;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--color-muted);
	}
	.cf-color {
		width: 100%;
		height: 2.375rem;
		padding: 4px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		background: var(--color-surface);
		cursor: pointer;
	}
	.cf-repeater {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.cf-repeater-row {
		display: flex;
		gap: 6px;
		align-items: center;
	}
	.cf-repeater-row .cf-input {
		min-width: 0;
	}
	/* Structured items render as labeled cards — a two-column sub-field
	   grid keeps seven-field repeaters readable instead of cramped on a
	   single line. Fields marked `full` span both columns. */
	.cf-repeater-card {
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		padding: 10px;
		background: var(--color-surface);
	}
	.cf-repeater-card-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		margin-bottom: 8px;
	}
	.cf-repeater-card-index {
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--color-muted);
	}
	.cf-repeater-grid {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 8px;
	}
	.cf-repeater-field {
		display: flex;
		flex-direction: column;
		gap: 4px;
		min-width: 0;
	}
	.cf-repeater-field-full {
		grid-column: 1 / -1;
	}
	.cf-repeater-field-label {
		font-size: 0.75rem;
		font-weight: 500;
		color: var(--color-muted);
	}
	.cf-repeater-textarea {
		height: auto;
		min-height: 3.5rem;
		padding: 8px 14px;
		resize: vertical;
	}
	/* Nested string-list sub-field (type:'repeater' inside item_fields). */
	.cf-subrepeater {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}
	.cf-subrepeater-row {
		display: flex;
		gap: 6px;
		align-items: center;
	}
	.cf-subrepeater-row .cf-input {
		min-width: 0;
	}
	/* Min/max sub-field — one input per declared part, equal shares. */
	.cf-minmax {
		display: flex;
		gap: 6px;
		align-items: center;
	}
	.cf-minmax .cf-input {
		flex: 1 1 0;
		min-width: 0;
	}
	/* The currency autocomplete is a component, not a .cf-input — size its
	   wrapper to a minmax part share. */
	.cf-minmax-cur {
		flex: 1 1 0;
		min-width: 0;
	}
	@media (max-width: 560px) {
		.cf-repeater-grid {
			grid-template-columns: 1fr;
		}
	}
	.cf-repeater-remove {
		flex-shrink: 0;
		width: 32px;
		height: 32px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		background: var(--color-surface);
		color: var(--color-destructive, #dc2626);
		font-size: 1.25rem;
		line-height: 1;
		cursor: pointer;
		display: flex;
		align-items: center;
		justify-content: center;
	}
	.cf-repeater-remove:hover {
		background: var(--color-destructive-muted, #fef2f2);
	}
	.cf-repeater-add {
		align-self: flex-start;
		padding: 4px 12px;
		border: 1px dashed var(--color-border);
		border-radius: var(--radius);
		background: transparent;
		color: var(--color-muted);
		font-size: 0.8125rem;
		cursor: pointer;
	}
	.cf-repeater-add:hover {
		border-color: var(--color-primary);
		color: var(--color-primary-text);
	}
	.cf-group-label {
		font-size: 0.8125rem;
		font-weight: 600;
		color: var(--color-text);
		text-transform: uppercase;
		letter-spacing: 0.04em;
		padding: 4px 0;
		border-bottom: 1px solid var(--color-border);
		margin-bottom: 2px;
	}
	/* §80 media fields — thumbnail strip + picker trigger. */
	.cf-media {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
		align-items: center;
	}
	.cf-media-thumb {
		position: relative;
		width: 72px;
		height: 72px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		overflow: hidden;
		background: var(--color-bg);
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}
	.cf-media-thumb img {
		width: 100%;
		height: 100%;
		object-fit: cover;
		display: block;
	}
	.cf-media-nothumb {
		font-size: 0.65rem;
		color: var(--color-muted);
		padding: 4px;
		text-align: center;
		word-break: break-all;
	}
	.cf-media-remove {
		position: absolute;
		top: 2px;
		inset-inline-end: 2px;
		width: 18px;
		height: 18px;
		border: none;
		border-radius: 50%;
		background: rgba(0, 0, 0, 0.65);
		color: #fff;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		cursor: pointer;
		line-height: 1;
	}
	.cf-media-add {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		height: 72px;
		padding: 0 14px;
		border: 1px dashed var(--color-border);
		border-radius: var(--radius);
		background: transparent;
		color: var(--color-muted);
		font-size: 0.8rem;
		cursor: pointer;
		transition: border-color 0.15s, color 0.15s;
	}
	.cf-media-add:hover {
		border-color: var(--color-primary);
		color: var(--color-primary-text);
	}
</style>
