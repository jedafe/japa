// @japaconnect/ui — shared Svelte 5 component library for all JapaConnect apps.
// Per-app ui/ directories keep thin wrappers that inject their i18n `t()`.

export { default as Autocomplete } from './Autocomplete.svelte';
export type { AutocompleteItem } from './Autocomplete.svelte';
export { default as AutocompleteSelect } from './AutocompleteSelect.svelte';
export { default as MultiAutocomplete } from './MultiAutocomplete.svelte';
export { default as EmptyState } from './EmptyState.svelte';
export { default as LoadingSkeleton } from './LoadingSkeleton.svelte';
export { default as Avatar } from './Avatar.svelte';
export { default as Modal } from './Modal.svelte';
export { default as ToastHost } from './ToastHost.svelte';
export { toast, getToasts, dismissToast } from './toast.svelte';
export type { ToastItem, ToastVariant } from './toast.svelte';
export { default as ConfirmHost } from './ConfirmHost.svelte';
export { confirmDialog, getConfirmRequest, answerConfirm } from './confirm.svelte';
export type { ConfirmOptions } from './confirm.svelte';
export { default as Menu } from './Menu.svelte';
export { default as MenuItem } from './MenuItem.svelte';
export { default as MenuSeparator } from './MenuSeparator.svelte';

export { staticAutocompleteFetcher, autocompleteItems } from './autocomplete';
export { resolveLucideIcon } from './icon';
export type { IconComponent } from './icon';
export { buildThemeOverrides } from './theme';
export { normalizeSlugInput, normalizeUsernameInput, suggestSlug } from './slug';
export { profileEducationOptions, profileProfessionOptions } from './profileFieldOptions';
export type { ThemeSettings } from './theme';

// Reusable TipTap rich-text editor (extracted from apps/main PostEditor —
// sections/15-tiptap-rich-text.md). Feature nodes, suggestion pickers, and
// modals are opt-in via props so each app keeps its own API surface.
export { default as RichTextEditor } from './editor/RichTextEditor.svelte';
export { default as EmojiPicker } from './editor/EmojiPicker.svelte';
export { default as EditorInsertModal } from './editor/EditorInsertModal.svelte';
export { default as LinkPreviewCard } from './editor/LinkPreviewCard.svelte';
// Media library picker + lightbox (ported from apps/main MediaLibraryModal —
// §34 media, ADR-034). Hosts inject fetchItems/onUpload/stock API callbacks.
export { default as MediaPickerModal } from './media/MediaPickerModal.svelte';
export { default as MediaLightbox } from './media/MediaLightbox.svelte';
// Structured JSON editor — replaces raw JSON textareas in admin/control
// configuration forms with object rows, array repeaters and typed inputs.
export { default as JsonValueEditor } from './json/JsonValueEditor.svelte';
export { default as SystemOneExtractionDiagnostics } from './SystemOneExtractionDiagnostics.svelte';
export { hasSystemOneExtractionDiagnostics, SYSTEMONE_EXTRACTION_ASSIST_SCHEMA } from './systemoneDiagnostics';
export type { JsonEditorLabels } from './json/types';
export { convertImageToModernFormat } from './media/imageConvert';
export { mediaSized, mediaSrcSet } from './media/resize';
export type { MediaSizeOpts } from './media/resize';
export { buildEditorExtensions } from './editor/extensions';
export type { EditorExtensionOptions } from './editor/extensions';
export { createSuggestionRenderer } from './editor/suggestionRenderer';
export { SLASH_BLOCKS } from './editor/slashMenu';
export type { SlashBlock, SlashBlockContext } from './editor/slashMenu';
export { LinkPreviewNode } from './editor/linkPreviewNode';
export { VideoNode } from './editor/nodes/VideoNode';
export { FAQ_NODES, FaqNode, FaqItemNode, FaqSummaryNode, FaqContentNode } from './editor/nodes/FaqNode';
export type {
	EditorFeatures,
	EditorMode,
	EditorSearchHit,
	EditorTranslator,
	LinkPreviewData
} from './editor/types';
export type {
	MediaPickerItem,
	StockApi,
	StockPhoto,
	StockProvider,
	StockSearchResult
} from './media/types';
export type { LightboxItem } from './media/MediaLightbox.svelte';
