<script lang="ts">
	import { siteName } from '#lib/stores/site.svelte.js';
	// /wallet/payout-config — §58 payout-provider and withdrawal-fee-tier
	// operational configuration. The backend uses these rows when members save
	// methods and when withdrawal quotes are calculated.
	import { EntityPage, type EntityPageConfig, type FieldDef } from '#lib/components/entity/index.js';
	import { walletApi } from '#lib/api.js';
	import { t } from '#lib/stores/i18n.svelte.js';

	type Provider = {
		id: string;
		type: string;
		name: string;
		is_active: boolean;
		is_default: boolean;
		config?: Record<string, unknown>;
		supported_currencies?: string[];
	};

	type Tier = {
		id: string;
		min_amount: number;
		max_amount?: number | null;
		fee_type: string;
		fee_value: number;
		tier_mode: string;
		is_active: boolean;
		position: number;
	};

	const providerFields: FieldDef[] = [
		{ key: 'type', label: t('wallet_config.type', 'Type'), type: 'text', required: true, disabledWhen: () => true, lockedHelp: t('wallet_config.type_locked', 'Provider type is immutable after creation.') },
		{ key: 'name', label: t('wallet_config.name', 'Name'), type: 'text', required: true },
		{ key: 'is_active', label: t('common.active', 'Active'), type: 'checkbox' },
		{ key: 'is_default', label: t('wallet_config.default', 'Default'), type: 'checkbox' },
		{ key: 'supported_currencies_text', label: t('wallet_config.currencies', 'Supported currencies'), type: 'text', help: t('wallet_config.currencies_hint', 'Comma-separated ISO currency/asset codes. Empty means unrestricted.') },
		{ key: 'config', label: t('wallet_config.config', 'Config JSON'), type: 'json' }
	];

	const tierFields: FieldDef[] = [
		{ key: 'min_amount', label: t('wallet_config.min_amount', 'Minimum amount'), type: 'number', required: true },
		{ key: 'max_amount', label: t('wallet_config.max_amount', 'Maximum amount'), type: 'number', help: t('wallet_config.max_amount_hint', '0 or empty means no upper bound.') },
		{ key: 'fee_type', label: t('wallet_config.fee_type', 'Fee type'), type: 'select', required: true, options: [
			{ value: 'percentage', label: t('wallet_config.percentage', 'Percentage (basis points)') },
			{ value: 'fixed', label: t('wallet_config.fixed', 'Fixed minor units') }
		] },
		{ key: 'fee_value', label: t('wallet_config.fee_value', 'Fee value'), type: 'number', required: true },
		{ key: 'tier_mode', label: t('wallet_config.tier_mode', 'Tier mode'), type: 'select', required: true, options: [
			{ value: 'credit', label: t('wallet.credits', 'Credits') },
			{ value: 'fiat', label: t('wallet_config.fiat', 'Fiat') }
		] },
		{ key: 'position', label: t('wallet_config.position', 'Position'), type: 'number' },
		{ key: 'is_active', label: t('common.active', 'Active'), type: 'checkbox' }
	];

	function currenciesText(row: Provider): string {
		return (row.supported_currencies ?? []).join(', ');
	}
	function parseCurrencies(value: unknown): string[] {
		return String(value ?? '').split(',').map((v) => v.trim()).filter(Boolean);
	}
	function parseConfig(value: unknown): Record<string, unknown> | undefined {
		if (!value) return {};
		if (typeof value === 'object') return value as Record<string, unknown>;
		try { return JSON.parse(String(value)); } catch { return undefined; }
	}

	const providerConfig: EntityPageConfig = {
		title: t('wallet_config.providers_title', 'Payout Providers'),
		description: t('wallet_config.providers_desc', 'Configure which payout rails members can save and withdrawals can use.'),
		createPermission: 'wallet.payout_provider.manage',
		pageSize: 25,
		fields: providerFields,
		columns: [
			{ key: 'type', label: t('wallet_config.type', 'Type'), render: (v: string) => `<span class="font-mono text-xs">${v}</span>` },
			{ key: 'name', label: t('wallet_config.name', 'Name') },
			{ key: 'is_active', label: t('common.active', 'Active'), render: (v: boolean) => v ? t('common.yes', 'Yes') : t('common.no', 'No') },
			{ key: 'is_default', label: t('wallet_config.default', 'Default'), render: (v: boolean) => v ? t('common.yes', 'Yes') : '—' },
			{ key: 'supported_currencies', label: t('wallet_config.currencies', 'Currencies'), render: (_: unknown, row: Provider) => currenciesText(row) || t('wallet_config.unrestricted', 'Unrestricted') }
		],
		load: async () => {
			const res = await walletApi.listPayoutProviders();
			if (!res.ok) throw new Error(res.error ?? t('common.error', 'Failed to load payout providers'));
			const data = ((res.data as Provider[]) ?? []).map((p) => ({ ...p, supported_currencies_text: currenciesText(p) }));
			return { data, total: data.length, totalPages: 1 };
		},
		create: async (body) => {
			const config = parseConfig(body.config);
			if (!config) return { ok: false, error: t('wallet_config.invalid_json', 'Config must be valid JSON') };
			const res = await walletApi.createPayoutProvider({
				type: String(body.type ?? '').trim(), name: String(body.name ?? '').trim(),
				is_active: body.is_active !== false, is_default: !!body.is_default,
				config, supported_currencies: parseCurrencies(body.supported_currencies_text)
			});
			return res.ok ? { ok: true } : { ok: false, error: res.error };
		},
		update: async (id, body) => {
			const config = parseConfig(body.config);
			if (!config) return { ok: false, error: t('wallet_config.invalid_json', 'Config must be valid JSON') };
			const res = await walletApi.updatePayoutProvider(id, {
				name: String(body.name ?? '').trim(), is_active: !!body.is_active, is_default: !!body.is_default,
				config, supported_currencies: parseCurrencies(body.supported_currencies_text)
			});
			return res.ok ? { ok: true } : { ok: false, error: res.error };
		}
	};

	const tierConfig: EntityPageConfig = {
		title: t('wallet_config.tiers_title', 'Withdrawal Fee Tiers'),
		description: t('wallet_config.tiers_desc', 'Configure the fee schedule applied to new withdrawal calculations. Existing withdrawals keep their snapshotted fee.'),
		createPermission: 'wallet.withdraw.manage',
		pageSize: 25,
		fields: tierFields,
		columns: [
			{ key: 'min_amount', label: t('wallet_config.min_amount', 'Min') },
			{ key: 'max_amount', label: t('wallet_config.max_amount', 'Max'), render: (v: number | null) => v ? String(v) : '∞' },
			{ key: 'tier_mode', label: t('wallet_config.tier_mode', 'Mode') },
			{ key: 'fee_type', label: t('wallet_config.fee_type', 'Type') },
			{ key: 'fee_value', label: t('wallet_config.fee_value', 'Value') },
			{ key: 'position', label: t('wallet_config.position', 'Position') },
			{ key: 'is_active', label: t('common.active', 'Active'), render: (v: boolean) => v ? t('common.yes', 'Yes') : t('common.no', 'No') }
		],
		load: async () => {
			const res = await walletApi.listWithdrawalFeeTiers();
			if (!res.ok) throw new Error(res.error ?? t('common.error', 'Failed to load fee tiers'));
			const data = (res.data as Tier[]) ?? [];
			return { data, total: data.length, totalPages: 1 };
		},
		create: async (body) => {
			const res = await walletApi.createWithdrawalFeeTier(tierBody(body));
			return res.ok ? { ok: true } : { ok: false, error: res.error };
		},
		update: async (id, body) => {
			const res = await walletApi.updateWithdrawalFeeTier(id, tierBody(body));
			return res.ok ? { ok: true } : { ok: false, error: res.error };
		},
		remove: async (id) => {
			const res = await walletApi.deleteWithdrawalFeeTier(id);
			return res.ok ? { ok: true } : { ok: false, error: res.error };
		}
	};

	function tierBody(body: any) {
		const max = Number(body.max_amount ?? 0);
		return {
			min_amount: Number(body.min_amount ?? 0), max_amount: max > 0 ? max : null,
			fee_type: String(body.fee_type ?? 'percentage'), fee_value: Number(body.fee_value ?? 0),
			tier_mode: String(body.tier_mode ?? 'credit'), is_active: body.is_active !== false,
			position: Number(body.position ?? 0)
		};
	}
</script>

<svelte:head><title>{t('wallet_config.title', 'Payout Configuration')} — {siteName()} Admin</title></svelte:head>

<div class="space-y-10">
	<EntityPage config={providerConfig} />
	<EntityPage config={tierConfig} />
</div>
