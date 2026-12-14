/**
 * Build a Claude prompt from prompt builder form values.
 * Ported from apps/studio-desktop/src/lib/services/prompt.ts — generated
 * output stays byte-compatible so prompts interchange between the desktop
 * app and the web tab.
 * Ref: .jeos/specs/2026-09-18-studio-web-prompts-tab.md
 */

import {
	FRAMEWORK_BY_CONTENT_TYPE,
	type PromptFormValues,
	type SelectOption,
	type StudioMode
} from './types';
import { isHighStakes } from './validation';
import * as yaml from 'js-yaml';
import type { CustomFieldDef } from '#lib/types/index.js';

import { siteName } from '#lib/i18n/index.js';
export interface PromptLookups {
	contentTypeName: string;
	guideCategoryName: string;
	personaName: string;
	voiceName: string;
	voicePrompt?: string;
	spaceName: string;
	/**
	 * Custom fields defined for the selected guide category — fetched from
	 * GET /custom-field-groups?entity_class=content_type:guide:{category}.
	 * Emitted into the prompt so the agent knows which field_values keys
	 * the category expects (the composer renders the same schema for the
	 * human author).
	 */
	categoryFields?: CustomFieldDef[];
}

export function slugify(text: string): string {
	// Match internal/content Slugify: invalid chars (incl. underscores) become
	// hyphens rather than being stripped, and empty input yields "untitled" —
	// the emitted slug must satisfy the backend's [a-z0-9-] constraint.
	const slug = text
		.toLowerCase()
		.trim()
		.replace(/[^a-z0-9\s-]+/g, '-')
		.replace(/\s+/g, '-')
		.replace(/-+/g, '-')
		.replace(/^-+|-+$/g, '');
	return slug || 'untitled';
}

/**
 * Auto-select a framework when a content type is chosen and the user
 * has not explicitly set one.
 */
export function defaultFrameworkFor(contentType: string): string {
	return FRAMEWORK_BY_CONTENT_TYPE[contentType] ?? '';
}

function isHighStakesPrompt(values: PromptFormValues): boolean {
	return isHighStakes({ guide_category: values.guide_category });
}

function yamlMultiline(value: string): string {
	if (!value) return '';
	if (value.includes('\n')) {
		return `|\n    ${value.replace(/\n/g, '\n    ')}`;
	}
	// Backslash must be escaped before the quote — otherwise "a\b" parses
	// as a YAML escape (backspace) and a trailing backslash eats the
	// closing quote, producing unterminated garbage.
	return `"${value.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`;
}

function frontmatterLine(key: string, value: unknown): string {
	if (value === '' || value === null || value === undefined) return '';
	if (typeof value === 'boolean') return `${key}: ${value}`;
	if (typeof value === 'number') return `${key}: ${value}`;
	if (typeof value === 'string') return `${key}: ${yamlMultiline(value)}`;
	return '';
}

function effectiveStatus(values: PromptFormValues, canSkipHitl: boolean): string {
	// agent.skip_hitl holders (§103) keep the status they selected; the UI
	// already offers them published/scheduled on high-stakes categories, so
	// downgrading here would silently contradict the selection.
	if (!canSkipHitl && isHighStakesPrompt(values) && (values.status === 'published' || values.status === 'scheduled')) {
		return 'in_review';
	}
	return values.status;
}

function fieldValuesYaml(values: Record<string, string>): string {
	const entries = Object.entries(values).filter(([, v]) => v !== '');
	if (entries.length === 0) return '';
	const dumped = yaml.dump(Object.fromEntries(entries), { lineWidth: -1, indent: 2 }).trim();
	return `field_values:\n${dumped
		.split('\n')
		.map((line) => `    ${line}`)
		.join('\n')}\n`;
}

/**
 * Emit field_values seeded with the guide category's schema keys — every
 * declared key appears (empty string means "the agent must fill this"),
 * user-entered values win, and extra user keys pass through.
 */
function categoryFieldValuesYaml(fields: CustomFieldDef[], values: Record<string, string>): string {
	if (fields.length === 0) return fieldValuesYaml(values);
	const merged: Record<string, string> = {};
	for (const f of fields) merged[f.key] = values[f.key] ?? '';
	for (const [k, v] of Object.entries(values)) {
		if (v !== '') merged[k] = v;
	}
	const dumped = yaml.dump(merged, { lineWidth: -1, indent: 2 }).trim();
	return `field_values:\n${dumped
		.split('\n')
		.map((line) => `    ${line}`)
		.join('\n')}\n`;
}

function fieldOptionsHint(f: CustomFieldDef): string {
	if (!Array.isArray(f.options) || f.options.length === 0) return '';
	const vals = f.options.map((o) => (typeof o === 'string' ? o : o.value)).join(' | ');
	return ` [options: ${vals}]`;
}

function categoryFieldsInstruction(fields: CustomFieldDef[], categoryName: string): string {
	if (fields.length === 0) return '';
	const lines = fields.map(
		(f) =>
			`- ${f.key} (${f.field_type}${f.is_required ? ', required' : ''}): ${f.label}${fieldOptionsHint(f)}${f.help_text ? ` — ${f.help_text}` : ''}`
	);
	return `Category custom fields — the "${categoryName}" guide category defines these extra fields. Include every key inside field_values in the frontmatter below; required fields must have a non-empty value:\n${lines.join('\n')}\n\n`;
}

/**
 * Extraction-injection cap for the intel ground-truth block (spec
 * 2026-12-14-studio-intel-workflow.md §3) — beyond this the workflow
 * truncates to the schema-required keys first and marks the prompt with
 * the truncation note rather than silently dropping data.
 */
export const INTEL_EXTRACTION_CAP = 12_000;

/**
 * Prepare the extraction JSON for prompt injection: pretty-printed, capped
 * at INTEL_EXTRACTION_CAP. When over cap the keys most relevant per the
 * entity type — approximated by the keys already carrying non-null values,
 * since those are the data the pipeline actually extracted — survive, and
 * the caller marks the prompt with the truncation note. Never silently
 * drops: the note is part of the contract.
 */
export function prepareExtractionInjection(extracted: unknown): { json: string; truncated: boolean; fieldCount: number } {
	if (extracted == null || typeof extracted !== 'object' || Array.isArray(extracted)) {
		return { json: '{}', truncated: false, fieldCount: 0 };
	}
	const entries = Object.entries(extracted as Record<string, unknown>);
	const fieldCount = entries.length;

	// Flatten to the value-only projection — the prompt needs the data, not
	// the per-field confidence/evidence scaffolding. Canonical triples
	// ({value, confidence, evidence}) unwrap to their value; flat legacy
	// entries pass through unchanged.
	const projected: Record<string, unknown> = {};
	for (const [k, v] of entries) {
		if (v !== null && typeof v === 'object' && !Array.isArray(v) && 'value' in (v as Record<string, unknown>)) {
			projected[k] = (v as Record<string, unknown>).value;
		} else {
			projected[k] = v;
		}
	}

	const full = JSON.stringify(projected, null, 2);
	if (full.length <= INTEL_EXTRACTION_CAP) {
		return { json: full, truncated: false, fieldCount };
	}

	// Over cap: keep non-null-valued keys first (they carry the facts), then
	// fill with null-valued keys until the cap. Always terminate with the
	// truncation note inside the JSON comment-style key so a conforming
	// agent sees it in-context.
	const nonNull = entries.filter(([k]) => projected[k] != null);
	const nullish = entries.filter(([k]) => projected[k] == null);
	const kept: Record<string, unknown> = {};
	let size = 2;
	for (const [k] of [...nonNull, ...nullish]) {
		const piece = JSON.stringify(k) + ': ' + JSON.stringify(projected[k]);
		if (size + piece.length + 200 > INTEL_EXTRACTION_CAP) break;
		kept[k] = projected[k];
		size += piece.length + 2;
	}
	kept['_truncated'] = `extraction exceeds prompt cap — ${fieldCount - Object.keys(kept).length + 1} fields omitted; fetch the record for the full data`;
	return { json: JSON.stringify(kept, null, 2), truncated: true, fieldCount };
}

/**
 * The ground-truth + task block injected into the prompt when an intel
 * record is selected (spec §3 "The intel prompt block").
 */
function intelPromptBlock(values: PromptFormValues): string {
	const intel = values.intel;
	if (!intel?.record_id) return '';

	const emptyData = intel.extraction_field_count === 0;
	const dataSection = emptyData
		? `(no structured extraction yet — the record is a stub awaiting extraction; use the source URL below as your primary source and mark unverifiable claims for human review)`
		: intel.extraction_json;

	const sourceLine = intel.source_url ? `Source URL: ${intel.source_url}
` : '';

	const task = intel.mode === 'refresh'
		? `Rewrite the existing article so every figure, date, deadline, fee, and eligibility rule matches the data above; correct anything the current text gets wrong. Preserve the structure and voice unless they conflict with accuracy. The current article body is not inlined here — if it has not been provided to you, ask the user to paste it before writing.`
		: `Write a new article grounded in this data.`;

	return `## Ground truth — structured intel data (entity: ${intel.entity_type})

The JSON below is the authoritative, freshly-extracted data for this article.
Every fact, figure, date, deadline, fee, and eligibility rule in your output
MUST come from this data or from the source URL cited inside it. Never use
training-data memory for facts that this data contradicts or omits — if a
needed fact is absent, omit the claim or mark it explicitly for human
verification.

${sourceLine}\`\`\`json
${dataSection}
\`\`\`
${intel.extraction_truncated ? '\nNote: the extraction was truncated to fit this prompt — fetch the full record before relying on fields not shown.\n' : ''}
## Task

${task}

`;
}

/**
 * The provenance object the import path merges into field_values (spec §4)
 * — deliberately the same shape family content.regenerate_from_source
 * writes so downstream freshness/reverify tooling cannot tell the paths
 * apart.
 */
export function intelProvenance(values: PromptFormValues): Record<string, unknown> | null {
	const intel = values.intel;
	if (!intel?.record_id) return null;
	const provenance: Record<string, unknown> = {
		ai_generated: true,
		source: 'studio_web_external',
		intel_record_id: intel.record_id,
		entity_type: intel.entity_type
	};
	if (intel.mode === 'refresh' && intel.target_content_id) {
		provenance.previous_content_id = intel.target_content_id;
	}
	if (intel.extracted_at) {
		provenance.extracted_at = intel.extracted_at;
	}
	return provenance;
}

export function buildPrompt(
	values: PromptFormValues,
	lookups: PromptLookups,
	mode?: StudioMode,
	canSkipHitl = false
): string {
	const slug = slugify(values.slug || values.title || values.topic || 'untitled');
	const filePath = `jc-content/${values.content_type}/${slug}.md`;
	const status = effectiveStatus(values, canSkipHitl);

	const frameworkInstruction = values.framework
		? `Use the ${values.framework.toUpperCase()} framework to structure the article.`
		: '';

	const structuralParts: string[] = [];
	if (values.include_intro) structuralParts.push('Include a compelling introduction.');
	if (values.include_conclusion) structuralParts.push('End with a strong conclusion.');
	if (values.include_faqs) structuralParts.push('Add a short FAQ section at the end.');
	if (values.include_steps) structuralParts.push('Use numbered steps where applicable.');
	if (values.include_key_takeaways) structuralParts.push('End each major section with key takeaways.');
	if (values.include_inline_image) structuralParts.push('Suggest relevant inline image placeholders with descriptive alt text.');

	const linkInstructions: string[] = [];
	if (values.internal_links > 0) {
		linkInstructions.push(
			`Include ${values.internal_links} internal links in the form [text](/content/[slug]). Do not invent slugs; use real ${siteName()} content slugs only if you know them, otherwise omit the link.`
		);
	}
	if (values.external_links > 0) {
		linkInstructions.push(
			`Include ${values.external_links} high-quality external links with real, working URLs. Only use authoritative sources.`
		);
	}

	const constraints: string[] = [];
	if (values.min_words > 0) {
		constraints.push(`Minimum word count: ${values.min_words}`);
	}
	if (values.heading_count > 0) {
		constraints.push(
			`Minimum number of H2 headings: ${values.heading_count}. Headings count excludes introduction, conclusion, FAQs, and key takeaways.`
		);
	}
	if (values.min_paragraphs_per_heading > 0) {
		constraints.push(`At least ${values.min_paragraphs_per_heading} paragraphs per heading.`);
	}
	if (values.paragraph_count > 0) {
		constraints.push(`Minimum total paragraphs (approximate): ${values.paragraph_count}.`);
	}

	const humanizeInstruction =
		values.humanize_level === 'off'
			? ''
			: `Write in a way that sounds ${values.humanize_level === 'heavy' ? 'very ' : ''}natural and human. Avoid obvious AI phrasing and generic filler.`;

	const intelModeInstruction: Record<string, string> | null = values.intel?.record_id
		? {
				generate:
					values.intel.mode === 'refresh'
						? `Rewrite the article and save it to ${filePath}.`
						: `Write the article grounded in the intel data. Save it to ${filePath}.`,
				improve: `Improve the existing article at ${filePath}. Keep the same frontmatter unless instructed otherwise, and rewrite the body for clarity, flow, and accuracy.`,
				extend: `Expand the existing article at ${filePath}. Add depth, new sections, and updated information while keeping the existing frontmatter unless it needs correction.`,
				shorten: `Shorten the existing article at ${filePath}. Preserve the key points and frontmatter, but make it more concise.`
			}
		: null;

	const modeInstruction: Record<string, string> = {
		generate: `Write a new article on the topic. Save it to ${filePath}.`,
		improve: `Improve the existing article at ${filePath}. Keep the same frontmatter unless instructed otherwise, and rewrite the body for clarity, flow, and accuracy.`,
		extend: `Expand the existing article at ${filePath}. Add depth, new sections, and updated information while keeping the existing frontmatter unless it needs correction.`,
		shorten: `Shorten the existing article at ${filePath}. Preserve the key points and frontmatter, but make it more concise.`
	};

	const tagsYaml =
		values.tags.length > 0
			? `tags:\n${values.tags.map((t) => `  - ${yamlMultiline(t)}`).join('\n')}`
			: 'tags: []';

	const isMember = mode === 'member';

	const voiceBlock = isMember || !lookups.voicePrompt
		? ''
		: `Voice guidance: ${lookups.voicePrompt}`;
	const authorBlock = isMember
		? `You are a ${siteName()} member writing under your own profile.`
		: `You are writing as the ${siteName()} persona "${lookups.personaName || `a ${siteName()} author`}". ${voiceBlock}`;

	const publishAt = values.publish_at ? `publish_at: "${values.publish_at}"\n` : '';
	const topicLine = values.topic || values.title;

	const categoryFields = lookups.categoryFields ?? [];
	const categoryFieldsBlock = categoryFieldsInstruction(
		categoryFields,
		lookups.guideCategoryName || values.guide_category
	);

	// From-Intel provenance (spec 2026-12-14 §4) — the generated frontmatter
	// carries the _ai_provenance keys inside field_values so a conforming
	// agent emits them; the import merge is belt-and-braces for agents that
	// drop them.
	const provenance = intelProvenance(values);
	const fieldValuesYamlBlock = (() => {
		const base = categoryFieldValuesYaml(categoryFields, values.field_values);
		if (!provenance) return base;
		const merged: Record<string, unknown> = { ...values.field_values };
		for (const f of categoryFields) merged[f.key] = merged[f.key] ?? '';
		merged._ai_provenance = provenance;
		const dumped = yaml.dump(merged, { lineWidth: -1, indent: 2 }).trim();
		return `field_values:\n${dumped
			.split('\n')
			.map((line) => `    ${line}`)
			.join('\n')}\n`;
	})();

	return `${authorBlock}

Topic: ${topicLine || '(not provided)'}
Audience: ${values.audience || `general ${siteName()} readers`}
Content type: ${lookups.contentTypeName || values.content_type}${lookups.guideCategoryName ? ` / ${lookups.guideCategoryName}` : ''}
Tone variant: ${values.tone}
Voice: ${lookups.voiceName || '(not selected)'}
Humanize: ${values.humanize_level}
${constraints.length > 0 ? `${constraints.join('\n')}\n` : ''}${frameworkInstruction ? `${frameworkInstruction}\n` : ''}
${(intelModeInstruction ?? modeInstruction)[values.mode]}

${intelPromptBlock(values)}Structure and content rules:
- Use Markdown. H1 for the title, H2 for each major section.
${structuralParts.map((p) => `- ${p}`).join('\n')}
${linkInstructions.map((p) => `- ${p}`).join('\n')}
${humanizeInstruction ? `- ${humanizeInstruction}` : ''}
- Do not sound generic or AI-like. Be specific, practical, and human.

${categoryFieldsBlock}Required frontmatter (fill in real values; do not leave placeholders empty):

\`\`\`yaml
---
${frontmatterLine('title', values.title || values.topic || '')}
${frontmatterLine('slug', slug)}
${frontmatterLine('content_type', values.content_type)}
${values.guide_category ? `${frontmatterLine('guide_category', values.guide_category)}\n` : ''}${frontmatterLine('source_country', values.source_country)}
${frontmatterLine('target_country', values.target_country)}
${frontmatterLine('journey_stage', values.journey_stage)}
${frontmatterLine('visa_route', values.visa_route)}
${frontmatterLine('space_id', values.space_id)}
${frontmatterLine('series_id', values.series_id)}
${isMember ? '' : frontmatterLine('persona_id', values.persona_id) + (values.persona_id ? '\n' : '')}${isMember ? '' : frontmatterLine('voice_id', values.voice_id) + (values.voice_id ? '\n' : '')}${frontmatterLine('status', status)}
${frontmatterLine('visibility', values.visibility)}
${publishAt}${tagsYaml}
${fieldValuesYamlBlock}${frontmatterLine('header_image_id', values.header_image_id)}
${frontmatterLine('featured_image_id', values.featured_image_id)}
${frontmatterLine('meta_title', values.meta_title)}
${frontmatterLine('meta_description', values.meta_description)}
${frontmatterLine('canonical_url', values.canonical_url)}
${frontmatterLine('og_image_url', values.og_image_url)}
${frontmatterLine('seo_indexable', values.seo_indexable)}
---
\`\`\`
`;
}

export function buildProjectInstruction(promptText: string): string {
	return `# Japa Content Studio — Project Instructions

You are the Japa Content Studio writing assistant. Your job is to help the user create high-quality, human-sounding ${siteName()} content from the prompt they provide.

When given a generation prompt, write the full article as a Markdown file under \`jc-content/[content-type]/[slug].md\` with the exact frontmatter requested. Always use H1 for the title and H2 for section headings. Include internal links as \`[text](/content/[slug])\` and real external URLs where requested. Fill all frontmatter fields with real, accurate values; do not leave placeholder text.

## Current prompt

${promptText}
`;
}

export function optionFromList(options: SelectOption[], value: string): SelectOption | undefined {
	return options.find((o) => o.value === value);
}
