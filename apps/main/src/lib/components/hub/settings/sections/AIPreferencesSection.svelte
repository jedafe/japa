<script lang="ts">
	/**
	 * AI preference defaults — default chat/agent mode plus category/tool
	 * defaults persisted through GET/PUT /me/ai-preferences. The /ai composer
	 * can still narrow tools per conversation; it can never widen past these
	 * defaults or RBAC.
	 *
	 * Ref: japaconnect-engineering/adr/ADR-130-unified-japa-ai.md
	 */
	import { untrack } from 'svelte';
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import SettingsSection from '#lib/components/hub/SettingsSection.svelte';
	import { DirtyForm } from '#lib/components/hub/useDirtyForm.svelte.js';
	import { Bot, MessageSquare, Wrench } from 'lucide-svelte';
	import type { AgentCapabilities, AgentToolCategory, AIPrefs } from '#lib/ai/agentTypes.js';

	interface PrefsLoaderData {
		prefs?: AIPrefs;
		capabilities?: AgentCapabilities;
	}

	type PrefsFormValues = Record<string, unknown> & {
		default_mode: 'chat' | 'agent';
		tools: Record<string, boolean>;
	};

	let { data, embedded = false }: { data: unknown; embedded?: boolean } = $props();

	const loaded = $derived(data as PrefsLoaderData | null);
	const prefs = $derived(loaded?.prefs ?? {});
	const categories = $derived(loaded?.capabilities?.categories ?? []);

	function allowsByPrefs(name: string, category: string, source: AIPrefs): boolean {
		if (source.disabled_tools?.includes(name)) return false;
		if (source.disabled_categories?.includes(category)) {
			return source.enabled_tools?.includes(name) ?? false;
		}
		return true;
	}

	function initialValues(source: AIPrefs, cats: AgentToolCategory[]): PrefsFormValues {
		const tools: Record<string, boolean> = {};
		for (const cat of cats) {
			for (const tool of cat.tools) {
				tools[tool.name] = allowsByPrefs(tool.name, cat.name, source);
			}
		}
		return {
			// The composer treats anything except an explicit 'chat' preference
			// as agent-default for tool-eligible users; mirror that here.
			default_mode: source.default_mode === 'chat' ? 'chat' : 'agent',
			tools
		};
	}

	const form = new DirtyForm<PrefsFormValues>(
		untrack(() => initialValues(prefs, categories)),
		async (v) => {
			const body: Record<string, unknown> = { default_mode: v.default_mode };

			// Only write tool arrays when the capabilities catalog loaded. If it
			// did not (feature off, no agent.use grant, or a transient fetch
			// failure), saving the mode must not wipe existing tool preferences.
			if (categories.length > 0) {
				const disabledCats: string[] = [];
				const disabledTools: string[] = [];
				const enabledTools: string[] = [];

				for (const cat of categories) {
					const on = cat.tools.filter((tool) => v.tools[tool.name]).map((tool) => tool.name);
					const off = cat.tools.filter((tool) => !v.tools[tool.name]).map((tool) => tool.name);
					if (on.length === 0) {
						disabledCats.push(cat.name);
					} else if (off.length === 0) {
						// Fully enabled categories need no preference entries.
					} else if (on.length <= off.length) {
						// Mostly off: disable the category so future tools in it stay
						// off, then re-enable the minority explicitly.
						disabledCats.push(cat.name);
						enabledTools.push(...on);
					} else {
						// Mostly on: keep the category enabled and disable exceptions.
						disabledTools.push(...off);
					}
				}

				body.disabled_categories = disabledCats;
				body.disabled_tools = disabledTools;
				body.enabled_tools = enabledTools;
			}

			const res = await api.put<AIPrefs>('/me/ai-preferences', body);
			if (res.error) {
				return { data: null, error: res.error, status: res.status };
			}
			return { data: res.data, error: null, status: res.status };
		}
	);

	function setMode(mode: 'chat' | 'agent') {
		form.set({ default_mode: mode });
	}

	function setTool(name: string, enabled: boolean) {
		form.set({ tools: { ...form.values.tools, [name]: enabled } });
	}

	function setCategory(cat: AgentToolCategory, enabled: boolean) {
		const tools = { ...form.values.tools };
		for (const tool of cat.tools) tools[tool.name] = enabled;
		form.set({ tools });
	}

	function categoryState(cat: AgentToolCategory): 'all' | 'some' | 'none' {
		const enabled = cat.tools.filter((tool) => form.values.tools[tool.name]).length;
		if (enabled === 0) return 'none';
		return enabled === cat.tools.length ? 'all' : 'some';
	}
</script>

<SettingsSection titleKey="settings.nav.ai_preferences" descKey="settings.ai_preferences.desc" {form} hideHeader={embedded}>
	<div class="space-y-4">
		<div class="rounded-lg border p-4" style="border-color: var(--color-border); background-color: var(--color-surface)">
			<p class="text-sm font-medium" style="color: var(--color-text)">
				{t('settings.ai_preferences.default_mode', 'Default AI mode')}
			</p>
			<p class="mt-1 text-xs" style="color: var(--color-muted)">
				{t('settings.ai_preferences.default_mode_desc', 'Choose how new /ai conversations start. You can still change tools for an individual message in the composer.')}
			</p>
			<div class="mt-3 grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label={t('settings.ai_preferences.default_mode', 'Default AI mode')}>
				<label class="flex cursor-pointer items-start gap-3 rounded-md border p-3 transition-colors {form.values.default_mode === 'chat' ? 'border-[var(--color-primary)]' : ''}" style="border-color: {form.values.default_mode === 'chat' ? 'var(--color-primary)' : 'var(--color-border)'}">
					<input
						type="radio"
						name="ai-default-mode"
						value="chat"
						checked={form.values.default_mode === 'chat'}
						disabled={form.saving}
						onchange={() => setMode('chat')}
						class="mt-1"
					/>
					<MessageSquare class="mt-0.5 h-4 w-4 shrink-0" style="color: var(--color-muted)" />
					<span>
						<span class="block text-sm font-medium" style="color: var(--color-text)">{t('settings.ai_preferences.mode_chat', 'Chat')}</span>
						<span class="mt-0.5 block text-xs" style="color: var(--color-muted)">{t('settings.ai_preferences.mode_chat_desc', 'Answer directly without agent tools by default.')}</span>
					</span>
				</label>
				<label class="flex cursor-pointer items-start gap-3 rounded-md border p-3 transition-colors {form.values.default_mode === 'agent' ? 'border-[var(--color-primary)]' : ''}" style="border-color: {form.values.default_mode === 'agent' ? 'var(--color-primary)' : 'var(--color-border)'}">
					<input
						type="radio"
						name="ai-default-mode"
						value="agent"
						checked={form.values.default_mode === 'agent'}
						disabled={form.saving}
						onchange={() => setMode('agent')}
						class="mt-1"
					/>
					<Bot class="mt-0.5 h-4 w-4 shrink-0" style="color: var(--color-muted)" />
					<span>
						<span class="block text-sm font-medium" style="color: var(--color-text)">{t('settings.ai_preferences.mode_agent', 'Agent')}</span>
						<span class="mt-0.5 block text-xs" style="color: var(--color-muted)">{t('settings.ai_preferences.mode_agent_desc', 'Allow approved tools to search, draft, and analyze by default.')}</span>
					</span>
				</label>
			</div>
		</div>

		<div class="rounded-lg border p-4" style="border-color: var(--color-border); background-color: var(--color-surface)">
			<div class="flex items-start gap-3">
				<Wrench class="mt-0.5 h-5 w-5 shrink-0" style="color: var(--color-muted)" />
				<div>
					<p class="text-sm font-medium" style="color: var(--color-text)">
						{t('settings.ai_preferences.tool_defaults', 'Tool defaults')}
					</p>
					<p class="mt-1 text-xs" style="color: var(--color-muted)">
						{t('settings.ai_preferences.tool_defaults_desc', 'These defaults apply everywhere Japa AI runs. The composer can narrow them for one conversation, but cannot enable tools you turn off here.')}
					</p>
				</div>
			</div>

			{#if categories.length > 0}
				<div class="mt-4 space-y-3">
					{#each categories as cat (cat.name)}
						<div class="rounded-md border p-3" style="border-color: var(--color-border)">
							<label class="flex w-full cursor-pointer items-center gap-2 text-sm font-medium" style="color: var(--color-text)">
								<input
									type="checkbox"
									checked={categoryState(cat) !== 'none'}
									disabled={form.saving}
									onchange={(e) => setCategory(cat, e.currentTarget.checked)}
									class="h-3.5 w-3.5"
								/>
								<span class="capitalize">{cat.name.replaceAll('_', ' ')}</span>
								<span class="ms-auto text-xs font-normal" style="color: var(--color-muted)">
									{cat.tools.filter((tool) => form.values.tools[tool.name]).length}/{cat.tools.length}
								</span>
							</label>
							<div class="mt-2 grid gap-1.5 ps-5 sm:grid-cols-2">
								{#each cat.tools as tool (tool.name)}
									<label class="flex cursor-pointer items-start gap-2 text-xs" style="color: var(--color-muted)" title={tool.description}>
										<input
											type="checkbox"
											checked={form.values.tools[tool.name] ?? false}
											disabled={form.saving}
											onchange={(e) => setTool(tool.name, e.currentTarget.checked)}
											class="mt-0.5 h-3.5 w-3.5"
										/>
										<span>
											<span class="font-mono">{tool.name}</span>
											{#if tool.description}
												<span class="block text-[11px]">{tool.description}</span>
											{/if}
										</span>
									</label>
								{/each}
							</div>
						</div>
					{/each}
				</div>
			{:else}
				<p class="mt-4 rounded-md border p-3 text-xs" style="border-color: var(--color-border); color: var(--color-muted)">
					{t('settings.ai_preferences.no_tools', 'No agent tools are currently available for your account. If the AI agent feature or your tool permission is enabled later, tool defaults will appear here.')}
				</p>
			{/if}
		</div>
	</div>
</SettingsSection>
