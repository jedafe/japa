<script lang="ts">
	// MediaPickerModal — reusable media library picker (§34, ADR-034), ported
	// from the main app's MediaLibraryModal so every surface shares the same
	// picker. Host apps inject the API surface (fetchItems / onUpload / stock)
	// and their i18n `t`; the modal owns no client so it stays app-agnostic.
	import { Dialog } from 'bits-ui';
	import { untrack } from 'svelte';
	import { X, Search, Loader2, ImagePlus, Upload, Download, Check, Maximize2, Pencil, Trash2 } from 'lucide-svelte';
	import MediaLightbox, { type LightboxItem } from './MediaLightbox.svelte';
	import { convertImageToModernFormat } from './imageConvert';
	import type { MediaPickerItem, StockApi, StockPhoto, StockProvider } from './types';
	import type { EditorTranslator } from '../editor/types';

	interface Props {
		/** Called with the selected media when the user confirms. */
		onSelect: (item: MediaPickerItem) => void;
		/** Called when the modal is dismissed (cancel / overlay / X). */
		onClose: () => void;
		/** MIME type filter passed to the library fetch (default: image). */
		allowedType?: string;
		/** Initial active tab when opening the modal. */
		initialTab?: 'library' | 'upload' | 'stock';
		/** Backend upload context ('avatar'/'document' swap the allowlist). */
		uploadContext?: 'media' | 'avatar' | 'document';
		/** Host: list the caller's own media library (GET /me/media). */
		fetchItems: (params: { type?: string; q?: string }) => Promise<MediaPickerItem[]>;
		/** Host: upload pipeline (initiate → presigned PUT → confirm → fetch).
		 *  The file arrives already converted to WebP where beneficial.
		 *  Omit to hide the Upload tab. */
		onUpload?: (file: File, context: 'media' | 'avatar' | 'document') => Promise<MediaPickerItem>;
		/** Host: stock-photo provider APIs — omit to hide the Stock tab. */
		stock?: StockApi;
		/** Host: persist metadata edits for a library item (PATCH /media/{id}).
		 *  When provided, each library thumbnail gets an edit button that opens
		 *  the alt-text/title editor above the grid. Omit to hide it. */
		onUpdate?: (id: string, updates: { alt_text?: string | null; caption?: string | null }) => Promise<void>;
		/** Host: delete a library item (DELETE /media/{id}, ownership-scoped).
		 *  When provided, each library thumbnail gets a delete button that
		 *  opens an inline confirm step. Omit to hide it. */
		onDelete?: (id: string) => Promise<void>;
		/** i18n translator injected by the host app. */
		t?: EditorTranslator;
	}

	let {
		onSelect,
		onClose,
		allowedType = 'image',
		initialTab = 'library',
		uploadContext = 'media',
		fetchItems,
		onUpload,
		stock,
		onUpdate,
		onDelete,
		t = (_k, fb) => fb ?? _k
	}: Props = $props();

	type Tab = 'library' | 'upload' | 'stock';
	let tab = $state<Tab>(untrack(() => initialTab));
	let items = $state<MediaPickerItem[]>([]);
	let loading = $state(false);
	// For upload: 'image' -> 'image/*,.heic,.heif', '' -> '*/*' so the dashboard can
	// accept all media types while editor pickers can remain image-centric.
	// The explicit HEIC extensions cover pickers where image/* excludes them.
	let uploadAccept = $derived(
		allowedType
			? allowedType.includes('/')
				? allowedType
				: allowedType === 'image'
					? 'image/*,.heic,.heif'
					: `${allowedType}/*`
			: '*/*'
	);
	let error = $state<string | null>(null);
	let search = $state('');
	let searchTimer: ReturnType<typeof setTimeout> | null = null;
	let selectedId = $state<string | null>(null);
	let uploading = $state(false);
	let uploadError = $state<string | null>(null);

	// --- Library item metadata editor (alt text + title/caption) ---
	let editAlt = $state('');
	let editCaption = $state('');
	let editSaving = $state(false);
	let editError = $state<string | null>(null);
	let editSaved = $state(false);
	let selectedItem = $derived(items.find((i) => i.id === selectedId) ?? null);
	// The edit/delete panel only opens via the thumbnail action buttons —
	// clicking a thumbnail just (de)selects it for the Select button.
	let panelMode = $state<'edit' | 'delete' | null>(null);
	// Snapshot of the picked item so confirmSelection still works when the
	// item is absent from the current items list (library refresh race
	// after upload, or a stale list).
	let pickedItem = $state<MediaPickerItem | null>(null);

	// --- Selected-item delete (inline two-step confirm) ---
	let deleteConfirming = $state(false);
	let deleting = $state(false);
	let deleteError = $state<string | null>(null);

	// --- Stock tab state ---
	let stockProviders = $state<StockProvider[]>([]);
	let stockProvidersLoaded = $state(false);
	let stockResults = $state<StockPhoto[]>([]);
	let stockLoading = $state(false);
	let stockQuery = $state('');
	let stockTimer: ReturnType<typeof setTimeout> | null = null;
	let stockPage = $state(1);
	let stockHasMore = $state(false);
	let stockProviderFilter = $state<string>(''); // '' = all providers
	let stockError = $state<string | null>(null);
	let importingIds = $state<Set<string>>(new Set());
	let importedIds = $state<Set<string>>(new Set());

	// --- Lightbox preview (stock photos) ---
	let lightboxOpen = $state(false);
	let lightboxItems = $state<LightboxItem[]>([]);
	let lightboxIndex = $state(0);

	function openPreview(previewItems: LightboxItem[], index = 0) {
		lightboxItems = previewItems;
		lightboxIndex = Math.max(0, Math.min(index, previewItems.length - 1));
		lightboxOpen = previewItems.length > 0;
	}

	// Load the user's media library on mount. untrack keeps `search` (read
	// via loadLibrary's default param) out of this effect's dependencies —
	// otherwise every keystroke would re-run it and fire an immediate fetch
	// on top of the debounced one in onSearchInput.
	$effect(() => {
		untrack(() => loadLibrary());
	});

	function loadLibrary(q = search) {
		loading = true;
		error = null;
		fetchItems({ type: allowedType, q: q || undefined })
			.then((list) => {
				items = list;
			})
			.catch((e) => {
				error = e instanceof Error ? e.message : t('media.picker.load_failed', 'Failed to load media');
				items = [];
			})
			.finally(() => {
				loading = false;
			});
	}

	function onSearchInput(v: string) {
		search = v;
		if (searchTimer) clearTimeout(searchTimer);
		searchTimer = setTimeout(() => loadLibrary(v), 350);
	}

	// Fallback label derived from the filename — strips the extension and
	// normalises separators so "japa-guide_hero.webp" → "japa guide hero".
	// Used to pre-fill the alt/title fields when the image has none stored,
	// giving the user a starting point instead of a blank field.
	function filenameLabel(filename?: string): string {
		const base = (filename ?? '').replace(/\.[^.]+$/, '');
		return base.replace(/[-_]+/g, ' ').trim();
	}

	function clearSelection() {
		selectedId = null;
		pickedItem = null;
		panelMode = null;
		deleteConfirming = false;
		deleteError = null;
	}

	// Pre-fill the edit fields from the item, falling back to a label derived
	// from the filename when the image has no stored alt text/title.
	function primeEditFields(item: MediaPickerItem) {
		const fallback = filenameLabel(item.filename);
		editAlt = item.alt_text?.trim() || fallback;
		editCaption = item.caption?.trim() || fallback;
		editError = null;
		editSaved = false;
		deleteConfirming = false;
		deleteError = null;
	}

	function selectItem(item: MediaPickerItem) {
		// Clicking the already-selected thumbnail toggles it off, same as
		// clicking the empty grid area around the thumbs.
		if (selectedId === item.id) {
			clearSelection();
			return;
		}
		selectedId = item.id ?? null;
		pickedItem = item;
		primeEditFields(item);
		panelMode = null;
	}

	// Thumbnail pencil button — select the item and reveal the alt/title
	// editor (the only way the panel opens). Re-clicking the pencil on the
	// item already being edited is a no-op so unsaved field edits aren't
	// silently discarded by re-priming.
	function openEditPanel(item: MediaPickerItem) {
		if (selectedId === item.id && panelMode === 'edit') return;
		selectedId = item.id ?? null;
		pickedItem = item;
		primeEditFields(item);
		panelMode = 'edit';
	}

	// Thumbnail trash button — select the item and go straight to the
	// delete-confirm step. primeEditFields also clears any stale
	// editSaved/editError so a leftover "Saved" can't render under
	// the confirm row.
	function openDeleteConfirm(item: MediaPickerItem) {
		selectedId = item.id ?? null;
		pickedItem = item;
		primeEditFields(item);
		deleteConfirming = true;
		panelMode = 'delete';
	}

	async function saveEdit() {
		if (!onUpdate || !selectedId) return;
		// Capture the target id before the await — if the user selects a
		// different item while the PATCH is in flight, re-reading selectedId
		// here would apply this item's updates to the wrong list entry.
		const id = selectedId;
		editSaving = true;
		editError = null;
		try {
			// Send '' (not null) for cleared fields — the backend PATCH uses
			// COALESCE(@field, field) so a JSON null means "keep existing" and
			// would silently discard the user's attempt to clear the value.
			const updates = { alt_text: editAlt.trim(), caption: editCaption.trim() };
			await onUpdate(id, updates);
			items = items.map((i) => (i.id === id ? { ...i, ...updates } : i));
			if (pickedItem?.id === id) pickedItem = { ...pickedItem, ...updates };
			if (selectedId === id) editSaved = true;
		} catch (err) {
			editError = err instanceof Error ? err.message : t('media.picker.edit_failed', 'Could not save changes');
		} finally {
			editSaving = false;
		}
	}

	// Remove the selected library item via the host's DELETE endpoint, then
	// drop it from the grid and clear the selection.
	async function deleteSelected() {
		if (!onDelete || !selectedId) return;
		deleting = true;
		deleteError = null;
		const id = selectedId;
		try {
			await onDelete(id);
			items = items.filter((i) => i.id !== id);
			// Only clear the selection/panel/confirm if it still points at
			// the deleted item — the user may have selected (or opened the
			// confirm for) another thumbnail while the request was in flight.
			if (selectedId === id) {
				selectedId = null;
				pickedItem = null;
				panelMode = null;
				deleteConfirming = false;
			}
		} catch (err) {
			deleteError = err instanceof Error ? err.message : t('media.picker.delete_failed', 'Could not delete media');
		} finally {
			deleting = false;
		}
	}

	function confirmSelection() {
		const picked = items.find((i) => i.id === selectedId) ?? (pickedItem?.id === selectedId ? pickedItem : null);
		if (picked) onSelect(picked);
	}

	async function handleUpload(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		if (!file || !onUpload) return;
		uploading = true;
		uploadError = null;
		try {
			const convertedFile = await convertImageToModernFormat(file);
			const uploadedAsset = await onUpload(convertedFile, uploadContext);
			// Switch to the library tab and highlight the freshly uploaded
			// asset — the user confirms with Select (or opens the edit panel
			// first) instead of the upload auto-inserting into the post.
			// Clearing the search keeps an active filter from hiding the
			// new item (which would leave Select enabled but dead); the
			// pending debounce is cancelled so it can't fire the stale
			// query afterwards either.
			if (searchTimer) clearTimeout(searchTimer);
			search = '';
			tab = 'library';
			loadLibrary('');
			selectedId = uploadedAsset.id ?? null;
			pickedItem = uploadedAsset;
			panelMode = null;
		} catch (err) {
			uploadError = err instanceof Error ? err.message : t('media.picker.upload_failed', 'Upload failed');
		} finally {
			uploading = false;
			input.value = '';
		}
	}

	// --- Stock tab logic ---

	function loadStockProviders() {
		if (!stock) return;
		stock
			.listProviders()
			.then((providers) => {
				stockProviders = providers;
				stockProvidersLoaded = true;
			})
			.catch(() => {
				stockProviders = [];
				stockProvidersLoaded = true;
			});
	}

	// Load providers when switching to the stock tab (once).
	$effect(() => {
		if (tab === 'stock' && !stockProvidersLoaded) {
			loadStockProviders();
		}
	});

	// Cancel pending debounced fetches when the modal unmounts so a late
	// timer can't fire a search on a destroyed component.
	$effect(() => {
		return () => {
			if (searchTimer) clearTimeout(searchTimer);
			if (stockTimer) clearTimeout(stockTimer);
		};
	});

	function runStockSearch(q: string) {
		if (!stock) return;
		stockQuery = q;
		stockPage = 1;
		if (stockTimer) clearTimeout(stockTimer);
		if (!q.trim()) {
			stockResults = [];
			stockHasMore = false;
			return;
		}
		stockTimer = setTimeout(() => {
			stockLoading = true;
			stockError = null;
			stock!
				.search({
					q: q.trim(),
					provider: stockProviderFilter || undefined,
					page: stockPage,
					per_page: 20
				})
				.then((res) => {
					stockResults = res.photos ?? [];
					stockHasMore = res.has_next_page ?? false;
				})
				.catch((e) => {
					// Surface the failure — an errored provider (e.g. rate-limited
					// Openverse) must not look like an empty result set.
					stockResults = [];
					stockHasMore = false;
					stockError = e instanceof Error ? e.message : t('media.picker.stock_search_failed', 'Stock search failed');
				})
				.finally(() => {
					stockLoading = false;
				});
		}, 350);
	}

	function loadMoreStock() {
		if (!stock) return;
		stockPage++;
		stockLoading = true;
		stock
			.search({
				q: stockQuery.trim(),
				provider: stockProviderFilter || undefined,
				page: stockPage,
				per_page: 20
			})
			.then((res) => {
				stockResults = [...stockResults, ...(res.photos ?? [])];
				stockHasMore = res.has_next_page ?? false;
			})
			.catch((e) => {
				stockError = e instanceof Error ? e.message : t('media.picker.stock_search_failed', 'Stock search failed');
			})
			.finally(() => {
				stockLoading = false;
			});
	}

	function setStockProviderFilter(name: string) {
		stockProviderFilter = name;
		if (stockQuery.trim()) runStockSearch(stockQuery);
	}

	function importPhoto(photo: StockPhoto) {
		if (!stock) return;
		const key = photo.provider + ':' + photo.id;
		importingIds = new Set([...importingIds, key]);
		stockError = null;
		stock
			.import(photo.provider, photo.id)
			.then((res) => {
				if (res.media_id) {
					importedIds = new Set([...importedIds, key]);
					// Refresh the Library tab so the imported asset shows up.
					loadLibrary();
				}
			})
			.catch((e) => {
				stockError = e instanceof Error ? e.message : t('media.picker.stock_import_failed', 'Import failed');
			})
			.finally(() => {
				const next = new Set(importingIds);
				next.delete(key);
				importingIds = next;
			});
	}
</script>

<Dialog.Root open={true} onOpenChange={(v) => { if (!v) onClose(); }}>
	<Dialog.Portal>
		<Dialog.Overlay class="mpm-overlay" />
		<Dialog.Content class="mpm-content">
			<header class="modal-header">
				<h2 class="modal-title">{t('media.picker.title', 'Media Library')}</h2>
				<Dialog.Close class="mpm-close" aria-label={t('common.close', 'Close')}>
					<X size={18} />
				</Dialog.Close>
			</header>

			<!-- Tabs -->
			<div class="modal-tabs">
				<button
					type="button"
					class="modal-tab"
					class:active={tab === 'library'}
					onclick={() => (tab = 'library')}
				>
					{t('media.picker.tab_library', 'Library')}
				</button>
				{#if onUpload}
					<button
						type="button"
						class="modal-tab"
						class:active={tab === 'upload'}
						onclick={() => (tab = 'upload')}
					>
						<Upload size={14} />
						{t('media.picker.tab_upload', 'Upload New')}
					</button>
				{/if}
				{#if stock}
					<button
						type="button"
						class="modal-tab"
						class:active={tab === 'stock'}
						onclick={() => (tab = 'stock')}
					>
						<Search size={14} />
						{t('media.picker.tab_stock', 'Stock')}
					</button>
				{/if}
			</div>

			{#if tab === 'library'}
				<!-- Search bar -->
				<div class="modal-search">
					<Search size={16} class="modal-search-icon" />
					<input
						type="text"
						class="modal-search-input"
						placeholder={t('media.picker.search_placeholder', 'Search by filename…')}
						value={search}
						oninput={(e) => onSearchInput(e.currentTarget.value)}
					/>
				</div>

				{#if selectedItem && panelMode}
					<!-- Item action panel — opened by the thumbnail edit/delete
					     buttons (never by clicking the image itself). 'edit' shows
					     the alt/title editor (PATCH /media/{id} via host onUpdate)
					     plus a Delete button; 'delete' goes straight to the inline
					     confirm (host onDelete). -->
					<div class="media-edit">
						{#if panelMode === 'edit'}
							<div class="media-edit-row">
								{#if onUpdate}
									<label class="media-edit-label">
										<span>{t('media.picker.alt_text', 'Alt text')}</span>
										<input
											type="text"
											class="media-edit-input"
											bind:value={editAlt}
											oninput={() => (editSaved = false)}
											placeholder={t('media.picker.alt_placeholder', 'Describe the image for screen readers')}
										/>
									</label>
									<label class="media-edit-label">
										<span>{t('media.picker.caption', 'Title')}</span>
										<input
											type="text"
											class="media-edit-input"
											bind:value={editCaption}
											oninput={() => (editSaved = false)}
											placeholder={t('media.picker.caption_placeholder', 'Optional caption/title')}
										/>
									</label>
									<button
										type="button"
										class="btn-primary media-edit-save"
										disabled={editSaving}
										onclick={saveEdit}
									>
										{#if editSaving}<Loader2 class="mpm-spin" size={14} />{/if}
										{t('media.picker.save', 'Save')}
									</button>
								{/if}
								{#if onDelete}
									<button
										type="button"
										class="media-edit-delete"
										disabled={deleting}
										onclick={() => {
											// Clear a stale "Saved"/error so it can't render
											// alongside the confirm row.
											editSaved = false;
											editError = null;
											deleteConfirming = true;
										}}
									>
										<Trash2 size={14} />
										{t('media.picker.delete', 'Delete')}
									</button>
								{/if}
							</div>
						{/if}
						{#if deleteConfirming}
							<div class="media-edit-confirm">
								<span class="media-edit-confirm-text">
									{t('media.picker.delete_confirm', 'Delete this image? This cannot be undone.')}
								</span>
								<button
									type="button"
									class="media-edit-confirm-yes"
									disabled={deleting}
									onclick={deleteSelected}
								>
									{#if deleting}<Loader2 size={13} class="mpm-spin" />{/if}
									{t('media.picker.delete', 'Delete')}
								</button>
								<button
									type="button"
									class="media-edit-confirm-no"
									disabled={deleting}
									onclick={() => {
										deleteConfirming = false;
										// 'delete' mode has no fields to return to —
										// close the panel rather than leave an empty box.
										if (panelMode === 'delete') panelMode = null;
									}}
								>
									{t('media.picker.cancel', 'Cancel')}
								</button>
							</div>
						{/if}
						{#if editError}
							<div class="media-edit-error">{editError}</div>
						{:else if deleteError}
							<div class="media-edit-error">{deleteError}</div>
						{:else if editSaved}
							<div class="media-edit-saved">{t('media.picker.saved', 'Saved')}</div>
						{/if}
					</div>
				{/if}

				<!-- Grid — a click that lands on the wrap (padding/gaps between
				     thumbs, empty state area) clears the selection and hides the
				     edit panel. Keyboard users get the same via the selected
				     thumbnail's toggle button, so this stays pointer-only. -->
				<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
				<div
					class="modal-grid-wrap"
					onclick={(e) => {
						if (!(e.target as HTMLElement).closest('.media-thumb')) clearSelection();
					}}
				>
					{#if loading}
						<div class="modal-state">
							<Loader2 size={24} class="mpm-spin" />
							<span>{t('media.picker.loading', 'Loading your media…')}</span>
						</div>
					{:else if error}
						<div class="modal-state modal-state-error">{error}</div>
					{:else if items.length === 0}
						<div class="modal-state">{t('media.picker.empty', 'No media found. Upload a new image or try a different search.')}</div>
					{:else}
						<div class="modal-grid">
							{#each items as item (item.id ?? item.url)}
								<!-- media-thumb is a div wrapper so the edit/delete
								     action buttons and the attribution links can sit
								     inside it without nesting interactive elements in
								     the select button. The button's own padding covers
								     the whole thumb area so there is no dead zone. -->
								<div
									class="media-thumb"
									class:selected={selectedId === item.id}
								>
									<button
										type="button"
										class="media-thumb-btn"
										aria-pressed={selectedId === item.id}
										onclick={() => selectItem(item)}
									>
										<img src={item.url} alt={item.alt_text ?? item.filename ?? ''} loading="lazy" />
										<!-- Saved title (caption) overrides the filename as the
										     thumbnail label once set. -->
										{#if item.caption || item.filename}
											<span class="media-thumb-name">{item.caption || item.filename}</span>
										{/if}
									</button>
									{#if item.source_photographer}
										<span class="stock-attribution">
											{#if item.source_photographer_url}
												<a href={item.source_photographer_url} target="_blank" rel="noreferrer">{item.source_photographer}</a>
											{:else}
												{item.source_photographer}
											{/if}
											{#if item.source_license && (item.source_license === 'cc-by' || item.source_license === 'cc-by-sa' || item.source_license === 'cc0')}
												<a href={item.source_license_url ?? '#'} target="_blank" rel="noreferrer" class="license-badge">{item.source_license.toUpperCase()}</a>
											{/if}
										</span>
									{/if}
									{#if onUpdate || onDelete}
										<div class="media-thumb-actions">
											{#if onUpdate}
												<button
													type="button"
													class="media-thumb-action"
													title={t('media.picker.edit', 'Edit')}
													aria-label={t('media.picker.edit', 'Edit')}
													onclick={() => openEditPanel(item)}
												>
													<Pencil size={13} />
												</button>
											{/if}
											{#if onDelete}
												<button
													type="button"
													class="media-thumb-action media-thumb-action-danger"
													title={t('media.picker.delete', 'Delete')}
													aria-label={t('media.picker.delete', 'Delete')}
													onclick={() => openDeleteConfirm(item)}
												>
													<Trash2 size={13} />
												</button>
											{/if}
										</div>
									{/if}
								</div>
							{/each}
						</div>
					{/if}
				</div>

				<!-- Footer -->
				<footer class="modal-footer">
					<button type="button" class="btn-secondary" onclick={onClose}>
						{t('media.picker.cancel', 'Cancel')}
					</button>
					<button
						type="button"
						class="btn-primary"
						disabled={!selectedId}
						onclick={confirmSelection}
					>
						{t('media.picker.select', 'Select')}
					</button>
				</footer>
			{:else if tab === 'upload'}
				<!-- Upload tab -->
				<div class="modal-upload-area">
					<label class="upload-dropzone" class:busy={uploading}>
						{#if uploading}
							<Loader2 size={28} class="mpm-spin" />
							<span>{t('media.picker.uploading', 'Uploading…')}</span>
						{:else}
							<ImagePlus size={28} />
							<span>{t('media.picker.upload_placeholder', 'Click to upload an image')}</span>
						{/if}
						<input
							type="file"
							accept={uploadAccept}
							class="hidden-input"
							onchange={handleUpload}
							disabled={uploading}
						/>
					</label>
					{#if uploadError}
						<span class="upload-error">{uploadError}</span>
					{/if}
				</div>
			{:else if tab === 'stock'}
				<!-- Stock tab -->
				<div class="stock-panel">
					{#if !stockProvidersLoaded}
						<div class="modal-state">
							<Loader2 size={24} class="mpm-spin" />
							<span>{t('media.picker.loading', 'Loading your media…')}</span>
						</div>
					{:else if stockProviders.length === 0}
						<div class="modal-state">
							<span>{t('media.picker.stock_no_providers', 'No stock providers available. Contact your administrator.')}</span>
						</div>
					{:else}
						<!-- Search bar -->
						<div class="modal-search">
							<Search size={16} class="modal-search-icon" />
							<input
								type="text"
								class="modal-search-input"
								placeholder={t('media.picker.stock_search_placeholder', 'Search stock photos...')}
								oninput={(e) => runStockSearch(e.currentTarget.value)}
							/>
						</div>

						<!-- Provider chips -->
						<div class="stock-providers">
							<button
								type="button"
								class="chip"
								class:active={stockProviderFilter === ''}
								onclick={() => setStockProviderFilter('')}
							>{t('media.picker.stock_all_providers', 'All')}</button>
							{#each stockProviders as p (p.name)}
								<button
									type="button"
									class="chip"
									class:active={stockProviderFilter === p.name}
									onclick={() => setStockProviderFilter(p.name)}
								>{p.display_name}</button>
							{/each}
						</div>

						{#if stockError}
							<div class="stock-error">{stockError}</div>
						{/if}

						<!-- Results grid -->
						<div class="modal-grid-wrap">
							{#if stockLoading && stockResults.length === 0}
								<div class="modal-state">
									<Loader2 size={24} class="mpm-spin" />
									<span>{t('media.picker.loading', 'Loading your media…')}</span>
								</div>
							{:else if stockResults.length === 0 && stockQuery}
								<div class="modal-state">
									<span>{t('media.picker.stock_no_results', 'No results found')}</span>
								</div>
							{:else if stockResults.length === 0}
								<div class="modal-state">
									<span>{t('media.picker.stock_empty', 'Search for photos to import.')}</span>
								</div>
							{:else}
								<div class="stock-grid">
									{#each stockResults as photo (photo.provider + ':' + photo.id)}
										{@const pkey = photo.provider + ':' + photo.id}
										<div class="stock-card">
											<img src={photo.thumbnail_url} alt={photo.description ?? ''} loading="lazy" />
											<button
												type="button"
												class="stock-preview-btn"
												aria-label={t('media.picker.stock_preview', 'Preview')}
												onclick={() =>
													openPreview(
														stockResults.map(
															(p): LightboxItem => ({
																id: `${p.provider}:${p.id}`,
																url: p.full_url,
																alt_text: p.description ?? null,
																caption: p.photographer ? `Photo by ${p.photographer}` : null,
																mime_type: 'image/'
															})
														),
														stockResults.indexOf(photo)
													)}
											>
												<Maximize2 size={14} />
											</button>
											<div class="stock-card-overlay">
												<span class="stock-photographer">{photo.photographer}</span>
												{#if photo.license && (photo.license === 'cc-by' || photo.license === 'cc-by-sa' || photo.license === 'cc0')}
													<a href={photo.license_url ?? '#'} target="_blank" class="stock-license-badge" rel="noreferrer">
														{photo.license.toUpperCase()}
													</a>
												{/if}
												{#if importedIds.has(pkey)}
													<span class="stock-imported"><Check size={14} /> {t('media.picker.stock_imported', 'Imported')}</span>
												{:else if importingIds.has(pkey)}
													<Loader2 size={16} class="mpm-spin" />
												{:else}
													<button type="button" class="stock-import-btn" onclick={() => importPhoto(photo)}>
														<Download size={14} />
														{t('media.picker.stock_import', 'Import')}
													</button>
												{/if}
											</div>
										</div>
									{/each}
								</div>
								{#if stockHasMore}
									<button type="button" class="stock-load-more" onclick={loadMoreStock} disabled={stockLoading}>
										{stockLoading ? t('media.picker.loading', 'Loading your media…') : t('media.picker.load_more', 'Load more')}
									</button>
								{/if}
							{/if}
						</div>
					{/if}
				</div>
			{/if}
		</Dialog.Content>
	</Dialog.Portal>
</Dialog.Root>

{#if lightboxOpen}
	<MediaLightbox bind:open={lightboxOpen} items={lightboxItems} bind:index={lightboxIndex} {t} />
{/if}

<style>
	:global(.mpm-overlay) {
		position: fixed;
		inset: 0;
		z-index: 200;
		background: rgb(0 0 0 / 0.5);
		backdrop-filter: blur(2px);
	}
	:global(.mpm-content) {
		position: fixed;
		inset-inline-start: 50%;
		top: 50%;
		z-index: 201;
		display: flex;
		max-height: 85vh;
		max-height: 85dvh;
		width: calc(100% - 2rem);
		max-width: 720px;
		transform: translate(-50%, -50%);
		flex-direction: column;
		overflow: hidden;
		border-radius: var(--radius-card, 12px);
		background: var(--color-surface);
		box-shadow: 0 25px 50px -12px rgb(0 0 0 / 0.25);
	}
	:global(.mpm-close) {
		display: flex;
		height: 32px;
		width: 32px;
		cursor: pointer;
		align-items: center;
		justify-content: center;
		border: none;
		border-radius: var(--radius, 6px);
		background: transparent;
		color: var(--color-muted, var(--color-text-subtle));
		transition: background-color 0.15s, color 0.15s;
	}
	:global(.mpm-close:hover) {
		background: var(--color-surface-subtle);
		color: var(--color-text);
	}
	:global(.mpm-spin) {
		animation: mpm-rotate 0.8s linear infinite;
	}
	@keyframes mpm-rotate { to { transform: rotate(360deg); } }

	.modal-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 1rem 1.25rem;
		border-bottom: 1px solid var(--color-border);
	}
	.modal-title {
		margin: 0;
		font-size: 1.125rem;
		font-weight: 600;
		color: var(--color-text);
	}
	.modal-tabs {
		display: flex;
		gap: 2px;
		padding: 0 1.25rem;
		border-bottom: 1px solid var(--color-border);
	}
	.modal-tab {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 10px 14px;
		border: none;
		border-bottom: 2px solid transparent;
		background: transparent;
		color: var(--color-muted, var(--color-text-subtle));
		font-size: 0.875rem;
		font-weight: 500;
		cursor: pointer;
		transition: color 0.15s, border-color 0.15s;
	}
	.modal-tab:hover {
		color: var(--color-text);
	}
	.modal-tab.active {
		color: var(--color-primary);
		border-bottom-color: var(--color-primary);
	}

	.modal-search {
		position: relative;
		padding: 0.75rem 1.25rem;
	}
	.modal-search :global(.modal-search-icon) {
		position: absolute;
		inset-inline-start: 1.75rem;
		top: 50%;
		transform: translateY(-50%);
		color: var(--color-muted, var(--color-text-subtle));
		pointer-events: none;
	}
	.modal-search-input {
		width: 100%;
		padding: 8px 12px 8px 38px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius, 6px);
		background: var(--color-surface);
		color: var(--color-text);
		font-size: 0.875rem;
		outline: none;
		transition: border-color 0.15s;
	}
	.modal-search-input:focus {
		border-color: var(--color-primary);
	}

	.modal-grid-wrap {
		flex: 1;
		overflow-y: auto;
		padding: 0 1.25rem 0.75rem;
		min-height: 200px;
	}

	.modal-state {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 0.75rem;
		padding: 3rem 1rem;
		color: var(--color-muted, var(--color-text-subtle));
		font-size: 0.875rem;
		text-align: center;
	}
	.modal-state-error {
		color: var(--destructive, var(--color-danger, #dc2626));
	}

	.modal-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(120px, 1fr));
		gap: 10px;
		padding-top: 0.5rem;
	}

	.media-thumb {
		position: relative;
		display: flex;
		flex-direction: column;
		border: 2px solid transparent;
		border-radius: var(--radius, 6px);
		background: var(--color-surface-subtle);
		transition: border-color 0.15s, transform 0.1s;
		overflow: hidden;
	}
	.media-thumb:hover {
		border-color: var(--color-border);
	}
	.media-thumb.selected {
		border-color: var(--color-primary);
		box-shadow: 0 0 0 2px color-mix(in srgb, var(--color-primary) 20%, transparent);
	}
	/* The padding lives on the button (not the wrapper) so the entire
	   visual area — image, label, and the ring around them — is clickable. */
	.media-thumb-btn {
		display: flex;
		flex-direction: column;
		gap: 4px;
		width: 100%;
		padding: 4px;
		border: none;
		background: transparent;
		font: inherit;
		color: inherit;
		cursor: pointer;
	}
	.media-thumb img {
		width: 100%;
		aspect-ratio: 1;
		object-fit: cover;
		border-radius: calc(var(--radius, 6px) - 2px);
		background: var(--color-surface-subtle);
	}
	.media-thumb-actions {
		position: absolute;
		top: 8px;
		inset-inline-end: 8px;
		display: flex;
		gap: 4px;
		opacity: 0;
		/* Hidden buttons must not catch clicks meant for the thumbnail. */
		pointer-events: none;
		transition: opacity 0.15s;
	}
	.media-thumb:hover .media-thumb-actions,
	.media-thumb:focus-within .media-thumb-actions,
	.media-thumb.selected .media-thumb-actions {
		opacity: 1;
		pointer-events: auto;
	}
	/* Touch devices have no hover — keep the buttons visible so the
	   edit/delete affordances are reachable without a prior selection. */
	@media (hover: none) {
		.media-thumb-actions {
			opacity: 1;
			pointer-events: auto;
		}
	}
	.media-thumb-action {
		display: grid;
		place-items: center;
		width: 24px;
		height: 24px;
		border: none;
		border-radius: 50%;
		background: rgb(0 0 0 / 0.55);
		color: #fff;
		cursor: pointer;
		transition: background 0.15s;
	}
	.media-thumb-action:hover {
		background: rgb(0 0 0 / 0.8);
	}
	.media-thumb-action-danger:hover {
		background: var(--destructive, #dc2626);
	}
	.media-thumb-name {
		font-size: 0.7rem;
		color: var(--color-text-subtle);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
		text-align: center;
	}

	.modal-footer {
		display: flex;
		justify-content: flex-end;
		gap: 8px;
		padding: 0.75rem 1.25rem;
		border-top: 1px solid var(--color-border);
	}
	.btn-secondary,
	.btn-primary {
		padding: 8px 16px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius, 6px);
		font-size: 0.875rem;
		font-weight: 500;
		cursor: pointer;
		transition: background 0.15s, border-color 0.15s, opacity 0.15s;
	}
	.btn-secondary {
		background: transparent;
		color: var(--color-text);
	}
	.btn-secondary:hover {
		background: var(--color-surface-subtle);
	}
	.btn-primary {
		background: var(--color-primary);
		border-color: var(--color-primary);
		color: var(--color-primary-contrast, var(--color-on-primary, #fff));
	}
	.media-edit {
		margin: 0 1.25rem 0.75rem;
		padding: 10px 12px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius, 6px);
		background: var(--color-surface-subtle);
	}
	.media-edit-row {
		display: flex;
		flex-wrap: wrap;
		gap: 10px;
		align-items: flex-end;
	}
	.media-edit-label {
		display: flex;
		flex-direction: column;
		gap: 4px;
		flex: 1;
		font-size: 12px;
		color: var(--color-muted, var(--color-text-subtle));
	}
	.media-edit-input {
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: 6px;
		color: var(--color-text);
		font-size: 13px;
		padding: 7px 10px;
		width: 100%;
	}
	.media-edit-input:focus {
		border-color: var(--color-primary);
		outline: none;
	}
	.media-edit-save {
		white-space: nowrap;
	}
	.media-edit-delete {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		padding: 8px 12px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius, 6px);
		background: transparent;
		color: var(--destructive, var(--color-danger, #dc2626));
		font-size: 0.875rem;
		font-weight: 500;
		white-space: nowrap;
		cursor: pointer;
		transition: background 0.15s, border-color 0.15s;
	}
	.media-edit-delete:hover:not(:disabled) {
		border-color: var(--destructive, var(--color-danger, #dc2626));
		background: color-mix(in srgb, var(--destructive, #dc2626) 10%, transparent);
	}
	.media-edit-delete:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.media-edit-confirm {
		display: flex;
		align-items: center;
		gap: 8px;
		margin-top: 8px;
		font-size: 12px;
	}
	.media-edit-confirm-text {
		flex: 1;
		color: var(--color-text);
	}
	.media-edit-confirm-yes,
	.media-edit-confirm-no {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 5px 12px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius, 6px);
		font-size: 12px;
		font-weight: 500;
		white-space: nowrap;
		cursor: pointer;
	}
	.media-edit-confirm-yes {
		background: var(--destructive, #dc2626);
		border-color: var(--destructive, #dc2626);
		color: #fff;
	}
	.media-edit-confirm-yes:hover:not(:disabled) {
		opacity: 0.9;
	}
	.media-edit-confirm-no {
		background: transparent;
		color: var(--color-text);
	}
	.media-edit-confirm-no:hover:not(:disabled) {
		background: var(--color-surface);
	}
	.media-edit-confirm-yes:disabled,
	.media-edit-confirm-no:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.media-edit-error {
		color: var(--destructive, var(--color-danger, #dc2626));
		font-size: 12px;
		margin-top: 8px;
	}
	.media-edit-saved {
		color: var(--color-primary);
		font-size: 12px;
		margin-top: 8px;
	}
	.btn-primary:hover:not(:disabled) {
		background: var(--color-primary-hover, var(--color-primary));
		border-color: var(--color-primary-hover, var(--color-primary));
	}
	.btn-primary:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}

	/* Upload tab */
	.modal-upload-area {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 1rem;
		padding: 2rem 1.25rem;
	}
	.upload-dropzone {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 0.75rem;
		width: 100%;
		max-width: 360px;
		padding: 2.5rem 1.5rem;
		border: 2px dashed var(--color-border);
		border-radius: var(--radius-card, 12px);
		background: var(--color-surface-subtle);
		color: var(--color-muted, var(--color-text-subtle));
		font-size: 0.875rem;
		cursor: pointer;
		transition: border-color 0.15s, color 0.15s;
	}
	.upload-dropzone:hover {
		border-color: var(--color-primary);
		color: var(--color-primary);
	}
	.upload-dropzone.busy {
		opacity: 0.7;
		cursor: progress;
	}
	.hidden-input {
		display: none;
	}
	.upload-error {
		font-size: 0.8rem;
		color: var(--destructive, var(--color-danger, #dc2626));
	}
	.stock-error {
		padding: 0 1.25rem 0.5rem;
		font-size: 0.8rem;
		color: var(--destructive, var(--color-danger, #dc2626));
	}


	/* Stock tab */
	.stock-panel {
		display: flex;
		flex-direction: column;
		flex: 1;
		min-height: 0;
	}
	.stock-providers {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
		padding: 0 1.25rem 0.5rem;
	}
	.chip {
		padding: 4px 10px;
		border: 1px solid var(--color-border);
		border-radius: 999px;
		background: var(--color-surface);
		color: var(--color-muted, var(--color-text-subtle));
		font-size: 0.75rem;
		cursor: pointer;
		transition: background 0.15s, color 0.15s, border-color 0.15s;
	}
	.chip:hover {
		color: var(--color-text);
		border-color: var(--color-text-subtle);
	}
	.chip.active {
		background: var(--color-primary);
		border-color: var(--color-primary);
		color: var(--color-primary-contrast, var(--color-on-primary, #fff));
	}
	.stock-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
		gap: 10px;
		padding-top: 0.5rem;
	}
	.stock-card {
		position: relative;
		border-radius: var(--radius, 6px);
		overflow: hidden;
		background: var(--color-surface-subtle);
		aspect-ratio: 1;
	}
	.stock-card img {
		width: 100%;
		height: 100%;
		object-fit: cover;
		display: block;
	}
	.stock-preview-btn {
		position: absolute;
		top: 6px;
		inset-inline-end: 6px;
		display: grid;
		place-items: center;
		width: 26px;
		height: 26px;
		border: none;
		border-radius: 50%;
		background: rgb(0 0 0 / 0.55);
		color: #fff;
		cursor: pointer;
		opacity: 0;
		/* Hidden button must not catch clicks meant for the card. */
		pointer-events: none;
		transition: opacity 0.15s, background 0.15s;
	}
	.stock-card:hover .stock-preview-btn,
	.stock-preview-btn:focus-visible {
		opacity: 1;
		pointer-events: auto;
	}
	@media (hover: none) {
		.stock-preview-btn {
			opacity: 1;
			pointer-events: auto;
		}
	}
	.stock-preview-btn:hover {
		background: rgb(0 0 0 / 0.75);
	}
	.stock-card-overlay {
		position: absolute;
		inset: auto 0 0 0;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px;
		padding: 6px;
		background: linear-gradient(to top, rgb(0 0 0 / 0.7), transparent);
		color: #fff;
		font-size: 0.7rem;
	}
	.stock-photographer {
		flex: 1;
		min-width: 0;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.stock-license-badge {
		display: inline-block;
		padding: 0 4px;
		border: 1px solid currentColor;
		border-radius: 2px;
		font-size: 0.6rem;
		color: #fff;
		text-decoration: none;
	}
	.stock-license-badge:hover {
		text-decoration: underline;
	}
	.stock-import-btn {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 3px 8px;
		border: none;
		border-radius: var(--radius, 6px);
		background: var(--color-primary);
		color: var(--color-primary-contrast, var(--color-on-primary, #fff));
		font-size: 0.7rem;
		cursor: pointer;
	}
	.stock-import-btn:hover {
		background: var(--color-primary-hover, var(--color-primary));
	}
	.stock-imported {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		color: #4ade80;
		font-size: 0.7rem;
	}
	.stock-load-more {
		display: block;
		margin: 0.75rem auto;
		padding: 6px 16px;
		border: 1px solid var(--color-border);
		border-radius: var(--radius, 6px);
		background: var(--color-surface);
		color: var(--color-text);
		font-size: 0.8rem;
		cursor: pointer;
	}
	.stock-load-more:hover:not(:disabled) {
		background: var(--color-surface-subtle);
	}
	.stock-load-more:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}

	.stock-attribution {
		display: block;
		font-size: 0.625rem;
		color: var(--color-text-subtle, #888);
		margin-top: 2px;
		padding: 0 4px 4px;
		line-height: 1.2;
		text-align: center;
	}
	.stock-attribution a {
		color: inherit;
		text-decoration: none;
	}
	.stock-attribution a:hover {
		text-decoration: underline;
	}
	.license-badge {
		display: inline-block;
		margin-inline-start: 4px;
		padding: 0 3px;
		border: 1px solid currentColor;
		border-radius: 2px;
		font-size: 0.5625rem;
	}

	@media (max-width: 640px) {
		.modal-grid {
			grid-template-columns: repeat(auto-fill, minmax(90px, 1fr));
		}
	}
</style>
