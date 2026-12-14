import * as yaml from 'js-yaml';
import { describe, it, expect, beforeEach } from 'vitest';
import { slugify, buildProjectInstruction, buildPrompt, type PromptLookups } from './prompt';
import { promptFromDefaults, DEFAULT_PROMPT_VALUES, type PromptFormValues } from './types';
import { loadStudioDefaults, saveStudioDefaults } from './defaults';

describe('slugify', () => {
	it('converts titles to lowercase slugs', () => {
		expect(slugify('Moving to Canada')).toBe('moving-to-canada');
	});

	it('removes special characters', () => {
		expect(slugify('Housing & Rent in Toronto!!!')).toBe('housing-rent-in-toronto');
	});

	it('trims leading and trailing hyphens', () => {
		expect(slugify('  --Hello World--  ')).toBe('hello-world');
	});
});

describe('promptFromDefaults', () => {
	it('applies defaults over DEFAULT_PROMPT_VALUES', () => {
		const values = promptFromDefaults({
			default_content_type: 'blog_post',
			default_guide_category: '',
			default_persona_id: 'p-123',
			default_voice_id: 'v-123',
			default_space_id: 's-123',
			default_status: 'in_review',
			default_visibility: 'private',
			default_tags: ['relocation']
		});
		expect(values.content_type).toBe('blog_post');
		expect(values.persona_id).toBe('p-123');
		expect(values.space_id).toBe('s-123');
		expect(values.status).toBe('in_review');
		expect(values.visibility).toBe('private');
		expect(values.tags).toEqual(['relocation']);
	});

	it('keeps fallbacks when no defaults are set', () => {
		const values = promptFromDefaults({});
		expect(values).toEqual(DEFAULT_PROMPT_VALUES);
	});
});

describe('studio web defaults (localStorage)', () => {
	beforeEach(() => {
		localStorage.clear();
	});

	it('round-trips defaults via japa-studio:web-settings', () => {
		saveStudioDefaults({ default_content_type: 'guide', default_tags: ['a', 'b'] });
		expect(localStorage.getItem('japa-studio:web-settings')).toBeTruthy();
		const loaded = loadStudioDefaults();
		expect(loaded.default_content_type).toBe('guide');
		expect(loaded.default_tags).toEqual(['a', 'b']);
	});

	it('returns empty object when unset or corrupt', () => {
		expect(loadStudioDefaults()).toEqual({});
		localStorage.setItem('japa-studio:web-settings', '{broken');
		expect(loadStudioDefaults()).toEqual({});
	});
});

describe('buildProjectInstruction', () => {
	it('wraps the prompt in a project instruction header', () => {
		const prompt = 'Write about Canada.';
		const instruction = buildProjectInstruction(prompt);
		expect(instruction).toContain('# Japa Content Studio — Project Instructions');
		expect(instruction).toContain(prompt);
	});
});

describe('buildPrompt', () => {
	const baseValues: PromptFormValues = {
		...DEFAULT_PROMPT_VALUES,
		topic: 'Moving to Canada',
		title: 'Moving to Canada',
		content_type: 'guide',
		status: 'published',
		visibility: 'public'
	};

	const lookups: PromptLookups = {
		contentTypeName: 'Guide',
		guideCategoryName: '',
		personaName: 'Ada',
		voiceName: '',
		voicePrompt: '',
		spaceName: ''
	};

	it('includes required frontmatter fields', () => {
		const prompt = buildPrompt(baseValues, lookups);
		expect(prompt).toContain('jc-content/guide/moving-to-canada.md');
		expect(prompt).toContain('title:');
		expect(prompt).toContain('slug:');
		expect(prompt).toContain('content_type:');
	});

	it('forces high-stakes content to in_review', () => {
		const values = { ...baseValues, guide_category: 'visa' };
		const prompt = buildPrompt(values, lookups);
		expect(prompt).toContain('status: "in_review"');
	});

	it('keeps the selected high-stakes status when canSkipHitl', () => {
		const values = { ...baseValues, guide_category: 'visa' };
		const prompt = buildPrompt(values, lookups, undefined, true);
		expect(prompt).toContain('status: "published"');
	});

	it('does not emit placeholder ID fields', () => {
		const values: PromptFormValues = { ...baseValues, space_id: '', persona_id: '', voice_id: '' };
		const prompt = buildPrompt(values, lookups);
		expect(prompt).not.toContain('SPACE-ID-HERE');
		expect(prompt).not.toContain('PERSONA-ID-HERE');
		expect(prompt).not.toContain('VOICE-ID-HERE');
	});

	it('emits configured space, persona and voice ids', () => {
		const values: PromptFormValues = {
			...baseValues,
			space_id: 'space-1',
			persona_id: 'persona-1',
			voice_id: 'voice-1'
		};
		const prompt = buildPrompt(values, lookups);
		expect(prompt).toContain('space_id: "space-1"');
		expect(prompt).toContain('persona_id: "persona-1"');
		expect(prompt).toContain('voice_id: "voice-1"');
	});

	it('omits zero-value content constraints from the prompt body', () => {
		const prompt = buildPrompt(baseValues, lookups);
		expect(prompt).not.toContain('Minimum word count:');
		expect(prompt).not.toContain('Minimum number of H2 headings:');
		expect(prompt).not.toContain('Minimum total paragraphs');
		expect(prompt).not.toContain('At least');
		expect(prompt).not.toContain('internal links in the form');
		expect(prompt).not.toContain('high-quality external links');
	});

	it('includes content constraints when values are greater than zero', () => {
		const values: PromptFormValues = {
			...baseValues,
			min_words: 800,
			paragraph_count: 5,
			heading_count: 5,
			min_paragraphs_per_heading: 2,
			external_links: 2,
			internal_links: 1
		};
		const prompt = buildPrompt(values, lookups);
		expect(prompt).toContain('Minimum word count: 800');
		expect(prompt).toContain('Minimum number of H2 headings: 5');
		expect(prompt).toContain('Headings count excludes introduction, conclusion, FAQs, and key takeaways.');
		expect(prompt).toContain('At least 2 paragraphs per heading.');
		expect(prompt).toContain('Minimum total paragraphs (approximate): 5.');
		expect(prompt).toContain('Include 1 internal links in the form');
		expect(prompt).toContain('Include 2 high-quality external links');
	});

	it('omits persona and voice in member mode', () => {
		const values: PromptFormValues = {
			...baseValues,
			space_id: 'space-1',
			persona_id: 'persona-1',
			voice_id: 'voice-1'
		};
		const prompt = buildPrompt(values, lookups, 'member');
		expect(prompt).toContain('space_id: "space-1"');
		expect(prompt).not.toContain('persona_id:');
		expect(prompt).not.toContain('voice_id:');
		expect(prompt).toContain('Japa.to member writing under your own profile');
	});

	it('emits the guide category custom-field schema into the prompt', () => {
		const values: PromptFormValues = { ...baseValues, guide_category: 'relocation' };
		const prompt = buildPrompt(values, {
			...lookups,
			guideCategoryName: 'Relocation',
			categoryFields: [
				{
					id: 'f1',
					key: 'moving_from',
					label: 'Moving from',
					field_type: 'text',
					is_required: true
				},
				{
					id: 'f2',
					key: 'visa_type',
					label: 'Visa type',
					field_type: 'select',
					is_required: false,
					options: ['f1', 'h1b', 'pr']
				}
			]
		});
		expect(prompt).toContain('Category custom fields — the "Relocation" guide category');
		expect(prompt).toContain('- moving_from (text, required): Moving from');
		expect(prompt).toContain('- visa_type (select): Visa type [options: f1 | h1b | pr]');
		// Schema keys are seeded into the field_values block for the agent to fill
		expect(prompt).toContain('field_values:');
		expect(prompt).toContain("moving_from: ''");
		expect(prompt).toContain("visa_type: ''");
	});

	it('seeds user-entered field_values over empty schema keys', () => {
		const values: PromptFormValues = {
			...baseValues,
			guide_category: 'relocation',
			field_values: { moving_from: 'Lagos', extra_key: 'kept' }
		};
		const prompt = buildPrompt(values, {
			...lookups,
			guideCategoryName: 'Relocation',
			categoryFields: [
				{ id: 'f1', key: 'moving_from', label: 'Moving from', field_type: 'text', is_required: true }
			]
		});
		expect(prompt).toContain('moving_from: Lagos');
		expect(prompt).toContain('extra_key: kept');
	});

	it('emits no field_values block when there is no schema and no values', () => {
		const prompt = buildPrompt(baseValues, lookups);
		expect(prompt).not.toContain('field_values:');
	});
});

describe('generated frontmatter block', () => {
	// Regression: frontmatterLine() emits no trailing newline, so two calls on
	// one template line concatenate ("a: 1b: 2"). Parse the emitted block with
	// a real YAML loader instead of substring checks.
	const lookups: PromptLookups = {
		contentTypeName: 'Guide',
		guideCategoryName: 'Visa',
		personaName: 'Ada',
		voiceName: 'Warm',
		voicePrompt: '',
		spaceName: ''
	};

	function emittedFrontmatter(prompt: string): Record<string, unknown> {
		const m = prompt.match(/```yaml\n---\n([\s\S]*?)\n---\n```/);
		expect(m).toBeTruthy();
		return yaml.load(m![1]) as Record<string, unknown>;
	}

	it('keeps guide_category and source_country on separate lines', () => {
		const prompt = buildPrompt(
			{ ...DEFAULT_PROMPT_VALUES, title: 'T', content_type: 'guide', guide_category: 'visa', source_country: 'ng', status: 'in_review' },
			lookups,
			'operator',
			true
		);
		const fm = emittedFrontmatter(prompt);
		expect(fm.guide_category).toBe('visa');
		expect(fm.source_country).toBe('ng');
	});

	it('keeps persona_id, voice_id and status on separate lines (operator mode)', () => {
		const prompt = buildPrompt(
			{ ...DEFAULT_PROMPT_VALUES, title: 'T', content_type: 'guide', persona_id: 'p1', voice_id: 'v1', status: 'in_review' },
			lookups,
			'operator'
		);
		const fm = emittedFrontmatter(prompt);
		expect(fm.persona_id).toBe('p1');
		expect(fm.voice_id).toBe('v1');
		expect(fm.status).toBe('in_review');
	});

	it('round-trips titles containing backslashes and quotes', () => {
		const prompt = buildPrompt(
			{ ...DEFAULT_PROMPT_VALUES, title: 'C:\\new "quoted" path', content_type: 'guide', status: 'in_review' },
			lookups,
			'operator'
		);
		const fm = emittedFrontmatter(prompt);
		expect(fm.title).toBe('C:\\new "quoted" path');
	});
});

describe('intel prompt block (spec 2026-12-14-studio-intel-workflow)', () => {
	const lookups: PromptLookups = {
		contentTypeName: 'Guide',
		guideCategoryName: '',
		personaName: 'Test Persona',
		voiceName: '',
		spaceName: ''
	};

	function intelValues(overrides: Partial<PromptFormValues['intel'] & object> = {}): PromptFormValues {
		const values = structuredClone(DEFAULT_PROMPT_VALUES);
		values.title = 'Scholarship X in Canada';
		values.content_type = 'guide';
		values.intel = {
			record_id: 'rec-1',
			entity_type: 'scholarship',
			record_status: 'published',
			extraction_json: JSON.stringify({ amount: { value: '$10,000' }, deadline: { value: '2026-03-01' } }, null, 2),
			extraction_field_count: 2,
			extraction_truncated: false,
			target_content_id: '',
			target_content_title: '',
			mode: 'create',
			source_url: 'https://example.edu/scholarship-x',
			extracted_at: '2026-01-01T00:00:00Z',
			...overrides
		};
		return values;
	}

	it('injects the ground-truth block when an intel record is selected', () => {
		const out = buildPrompt(intelValues(), lookups);
		expect(out).toContain('## Ground truth — structured intel data (entity: scholarship)');
		expect(out).toContain('Never use');
		expect(out).toContain('training-data memory');
		expect(out).toContain('https://example.edu/scholarship-x');
	});

	it('instructs refresh tasks to correct figures and ask for the body', () => {
		const out = buildPrompt(intelValues({ mode: 'refresh', target_content_id: 'c-1' }), lookups);
		expect(out).toContain('Rewrite the existing article so every figure');
		expect(out).toContain('ask the user to paste it');
		// The generic "write a new article" instruction must not contradict
		// the refresh task.
		expect(out).not.toContain('Write a new article on the topic.');
	});

	it('frames create tasks as grounded generation', () => {
		const out = buildPrompt(intelValues({ mode: 'create' }), lookups);
		expect(out).toContain('Write a new article grounded in this data.');
	});

	it('omits the block entirely in freeform mode', () => {
		const values = structuredClone(DEFAULT_PROMPT_VALUES);
		values.title = 'Plain article';
		const out = buildPrompt(values, lookups);
		expect(out).not.toContain('Ground truth');
		expect(out).not.toContain('_ai_provenance');
	});

	it('embeds _ai_provenance in the frontmatter field_values', () => {
		const out = buildPrompt(intelValues({ mode: 'refresh', target_content_id: 'c-9' }), lookups);
		expect(out).toContain('_ai_provenance');
		expect(out).toContain('intel_record_id');
		expect(out).toContain('rec-1');
		expect(out).toContain('previous_content_id');
		expect(out).toContain('studio_web_external');
	});

	it('marks empty extractions instead of fabricating data', () => {
		const out = buildPrompt(intelValues({ extraction_field_count: 0, extraction_json: '{}' }), lookups);
		expect(out).toContain('no structured extraction yet');
	});

	it('notes truncation when the extraction exceeds the cap', () => {
		const out = buildPrompt(intelValues({ extraction_truncated: true }), lookups);
		expect(out).toContain('truncated');
	});
});

describe('prepareExtractionInjection', () => {
	it('unwraps canonical extraction triples to their values', async () => {
		const { prepareExtractionInjection } = await import('./prompt');
		const triples = {
			amount: { value: 10000, confidence: 0.9, evidence: 'states amount' },
			deadline: { value: '2026-03-01', confidence: 0.8, evidence: 'states deadline' }
		};
		const prep = prepareExtractionInjection(triples);
		const parsed = JSON.parse(prep.json);
		expect(parsed.amount).toBe(10000);
		expect(parsed.deadline).toBe('2026-03-01');
		expect(prep.truncated).toBe(false);
		expect(prep.fieldCount).toBe(2);
	});

	it('passes flat legacy extraction through unchanged', async () => {
		const { prepareExtractionInjection } = await import('./prompt');
		const prep = prepareExtractionInjection({ title: 'Flat', amount: 5000 });
		const parsed = JSON.parse(prep.json);
		expect(parsed.title).toBe('Flat');
		expect(parsed.amount).toBe(5000);
	});

	it('returns empty object shape for non-object extraction', async () => {
		const { prepareExtractionInjection } = await import('./prompt');
		expect(prepareExtractionInjection(null).json).toBe('{}');
		expect(prepareExtractionInjection([1, 2]).fieldCount).toBe(0);
	});

	it('truncates oversize extractions with a note, preferring non-null keys', async () => {
		const { prepareExtractionInjection, INTEL_EXTRACTION_CAP } = await import('./prompt');
		const big: Record<string, unknown> = {};
		for (let i = 0; i < 200; i++) {
			big[`field_${i}`] = { value: 'x'.repeat(200), confidence: 0.5, evidence: 'e' };
		}
		const prep = prepareExtractionInjection(big);
		expect(prep.truncated).toBe(true);
		expect(prep.json.length).toBeLessThanOrEqual(INTEL_EXTRACTION_CAP + 200);
		const parsed = JSON.parse(prep.json);
		expect(parsed._truncated).toBeTruthy();
	});
});

describe('intelProvenance', () => {
	it('builds the canonical-shape provenance for refresh mode', async () => {
		const { intelProvenance } = await import('./prompt');
		const values = structuredClone(DEFAULT_PROMPT_VALUES);
		values.intel = {
			record_id: 'rec-7',
			entity_type: 'scholarship',
			record_status: 'published',
			extraction_json: '{}',
			extraction_field_count: 0,
			extraction_truncated: false,
			target_content_id: 'content-9',
			target_content_title: '',
			mode: 'refresh',
			source_url: '',
			extracted_at: '2026-01-02T00:00:00Z'
		};
		const prov = intelProvenance(values)!;
		expect(prov.ai_generated).toBe(true);
		expect(prov.source).toBe('studio_web_external');
		expect(prov.intel_record_id).toBe('rec-7');
		expect(prov.previous_content_id).toBe('content-9');
		expect(prov.extracted_at).toBe('2026-01-02T00:00:00Z');
	});

	it('omits previous_content_id in create mode and returns null in freeform', async () => {
		const { intelProvenance } = await import('./prompt');
		const values = structuredClone(DEFAULT_PROMPT_VALUES);
		values.intel = {
			record_id: 'rec-8',
			entity_type: 'policy',
			record_status: 'extracted',
			extraction_json: '{}',
			extraction_field_count: 0,
			extraction_truncated: false,
			target_content_id: 'should-not-appear',
			target_content_title: '',
			mode: 'create',
			source_url: '',
			extracted_at: ''
		};
		const prov = intelProvenance(values)!;
		expect(prov.previous_content_id).toBeUndefined();
		expect(intelProvenance(structuredClone(DEFAULT_PROMPT_VALUES))).toBeNull();
	});
});
