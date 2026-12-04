import { api } from '#lib/api/client.js';
import { classifyError } from '#lib/api/create.js';

import type { MeProfile, PrivacySettings } from '#lib/types/index.js';

export { classifyError };

/**
 * Client mutation wrappers for the user hub. Each returns the standard
 * ClientResult envelope ({ data, error, status }) so DirtyForm can classify
 * failures and optimisticAction can roll back.
 *
 * Ref: japaconnect-engineering/sections/50-current-user.md
 */

/* ---- profile / account / privacy (Plan 1) ---- */
export const patchProfile = (v: Partial<MeProfile>) => {
	// All keys are already snake_case (matching backend json tags).
	// PATCH /me/profile returns { data: { status: "updated" } }, not the
	// profile — the MeProfile generic was a contract lie that callers
	// (correctly) never read.
	return api.patch<{ status: string }>('/me/profile', v);
};
export const patchAccount = (v: Record<string, unknown>) => api.patch<MeProfile>('/me/account', v);
export const patchPrivacy = (v: PrivacySettings) => api.patch<PrivacySettings>('/me/privacy', v);
export const getPrivacyOptions = () =>
	api.get<{ dm_privacy: string[]; profile_visibility: string[] }>('/me/privacy/options');

/* ---- preferences (language / dark_mode) — PUT /me/preferences ---- */
export const putPreferences = (v: Record<string, unknown>) => api.put('/me/preferences', v);

/* ---- security ---- */
export const changePassword = (current: string, next: string) =>
	api.post('/me/change-password', { current_password: current, new_password: next });
export const totpStatus = () => api.get<{ enabled: boolean }>('/me/totp/status');
export const totpEnable = () => api.post<{ secret: string; otpauth_url: string }>('/me/totp/enable');
export const totpConfirm = (code: string) =>
	api.post<{ backup_codes: string[] }>('/me/totp/confirm', { code });
export const totpDisable = (code: string) => api.delete('/me/totp', { code });
export const revokeSession = (id: string) => api.delete(`/me/sessions/${id}`);
export const revokeOtherSessions = () => api.delete('/me/sessions');

/* ---- connected accounts ---- */
export const unlinkAccount = (provider: string) => api.delete(`/me/connected-accounts/${provider}`);

/* ---- connected apps (§120 OAuth agent grants) ---- */
export const revokeOAuthGrant = (clientId: string) => api.delete(`/me/oauth/grants/${clientId}`);

/* ---- notifications ---- */
export const patchNotifications = (v: Record<string, unknown>) =>
	api.patch('/me/notification-preferences', v);

/* ---- devices (mobile push tokens) ---- */
export const listDevices = () => api.get<import('#lib/types/index.js').DeviceInfo[]>('/me/devices');
export const deleteDevice = (deviceID: string) =>
	api.delete(`/me/devices/${encodeURIComponent(deviceID)}`);

/* ---- browser push subscriptions ---- */
export const getVapidKey = () => api.get<{ publicKey: string }>('/push/vapid-key');
export const getPushTokens = () => api.get<Array<{ id: string; endpoint: string }>>('/me/push-tokens');
export const subscribePush = (body: { endpoint: string; p256dh: string; auth: string }) =>
	api.post('/me/push-tokens', body);
export const deletePushToken = (id: string) => api.delete(`/me/push-tokens/${id}`);

/* ---- api keys ---- */
export const createApiKey = (v: { name: string; scopes: string[] }) =>
	api.post<{ id: string; key: string }>('/me/api-keys', v);
// Browser-extension mint (Section 47 v1.3) — narrow read scopes are fixed
// server-side; install_id is optional (the page can't know the extension's
// generated ID).
export const createExtensionToken = (v?: { install_id?: string }) =>
	api.post<{ id: string; key: string }>('/me/extension-tokens', v ?? {});
export const rotateApiKey = (id: string) => api.post<{ key: string }>(`/me/api-keys/${id}/rotate`);
export const updateApiKey = (id: string, v: { name?: string; scopes?: string[] }) =>
	api.patch(`/me/api-keys/${id}`, v);
export const revokeApiKey = (id: string) => api.delete(`/me/api-keys/${id}`);

/* ---- affiliate ---- */
// Ref: japaconnect-engineering/sections/56-user-affiliate-program.md.
// The backend CreateLinkInput expects { product_type, destination_url,
// description? } — NOT { target_url, label }. The previous mismatch caused
// every create to 400 with missing_field (BUG-014).
export const createAffiliate = (v: {
	product_type: string;
	destination_url: string;
	description?: string;
}) => api.post('/me/affiliate-links', v);
export const deleteAffiliate = (id: string) => api.delete(`/me/affiliate-links/${id}`);
export const enrollAffiliate = () => api.post('/affiliate-program/enroll');

/* ---- wallet / subscription ---- */
export const getCurrencyPreference = () => api.get<{ preferred_currency: string }>('/me/preferences/currency');
export const setCurrencyPreference = (currencyCode: string) =>
	api.patch<{ preferred_currency: string }>('/me/preferences/currency', { currency_code: currencyCode });

// Public currency list — managed in Control → Currencies (Section 58).
// Uses the unauthenticated reference endpoint so symbol lookup also works
// for guests and pre-auth surfaces.
export const listCurrencies = () =>
	api.get<Array<{ code: string; name: string; symbol: string }>>('/currencies');
export const listCreditPacks = () => api.get<Array<unknown>>('/wallet/credit-packs');
// Rule 9: financial endpoints require an Idempotency-Key. Callers pass a
// stable key per attempt intent (minted when the user opens the confirm
// flow / first submits) so a retried request replays instead of
// re-executing — a fresh key per call would defeat the middleware.
/**
 * Mint-or-reuse an Idempotency-Key per attempt scope. Build the scope from
 * the action + submitted params (e.g. `purchase|${packId}|${amount}`):
 * retries of the same intent reuse the key and replay server-side, while a
 * changed body or a new action gets a fresh key and executes. Call
 * `drop(scope)` on success so a future identical intent re-executes.
 */
export function createIdemKeys() {
	const keys = new Map<string, string>();
	return {
		for(scope: string): string {
			let key = keys.get(scope);
			if (!key) {
				key = crypto.randomUUID();
				keys.set(scope, key);
			}
			return key;
		},
		drop(scope: string): void {
			keys.delete(scope);
		}
	};
}

export const purchaseCredits = (body: { pack_id?: string; credit_amount?: number; currency?: string; provider?: string }, idemKey?: string) =>
	api.post<{ checkout_url?: string }>('/wallet/purchase-credits', body, {
		'Idempotency-Key': idemKey ?? crypto.randomUUID()
	});

export const listWithdrawalProviders = () => api.get<string[]>('/wallet/withdraw/providers');

// §128 stablecoin wallet — provision is a member-driven bootstrap; the
// delegated-signer activation ceremony is a separate member-auth step.
export const provisionStablecoinWallet = () =>
	api.post<{ status?: string }>('/me/stablecoin-wallet/provision', {});

// Fiat top-up — returns the Crossmint-hosted checkout URL; USDC/USDT is
// delivered directly to the member's wallet address (§128, no custody).
export const createStablecoinOnramp = (body: { asset: string; fiat_currency?: string }, idemKey?: string) =>
	api.post<{ url?: string; token?: string; id?: string }>('/me/funding/onramp-session', body, {
		'Idempotency-Key': idemKey ?? crypto.randomUUID()
	});

// POST /auth/step-up (SEC-W-015) mints a short-lived, single-use scoped
// token after fresh password/TOTP verification. Its response is top-level,
// not the standard { data } envelope, so read the raw envelope.
export const requestStepUp = async (body: { password?: string; code?: string }) => {
	const res = await api.postEnvelope<never>('/auth/step-up', body);
	const envelope = res.envelope as { step_up_token?: string; expires_in?: number } | null;
	return {
		...res,
		data: envelope?.step_up_token ? { step_up_token: envelope.step_up_token, expires_in: envelope.expires_in ?? 0 } : null
	};
};

export const calculateWithdrawal = (body: { credit_amount: number; currency_code?: string }) =>
	api.post<{
		credit_amount: number;
		currency_code: string;
		credits_per_unit: number;
		fiat_amount: number;
		fee_amount: number;
		fee_basis: string;
		fee_rate: number;
		net_amount: number;
	}>('/wallet/withdraw/calculate', body);

export const createWithdrawal = (body: { credit_amount: number; currency_code?: string; payout_method_id?: string; step_up_token?: string }, idemKey?: string) =>
	api.post<{
		id: string;
		credit_amount: number;
		currency_code: string;
		credits_per_unit: number;
		fiat_amount: number;
		fee_amount: number;
		net_amount: number;
		status: string;
		payout_provider?: string | null;
	}>(
		'/me/wallet/withdraw',
		body,
		{
			'Idempotency-Key': idemKey ?? crypto.randomUUID()
		}
	);

export const createWithdrawalMethod = (body: {
	provider: string;
	label?: string;
	account: string;
	currency_code: string;
	is_default?: boolean;
	metadata?: unknown;
	step_up_token?: string;
}, idempotencyKey?: string) =>
	api.post<{
		id: string;
		provider: string;
		label?: string | null;
		account: string;
		currency_code: string;
		is_verified: boolean;
		is_default: boolean;
		is_active: boolean;
		metadata?: unknown;
	}>('/me/wallet/withdrawal-methods', body, idempotencyKey ? { 'Idempotency-Key': idempotencyKey } : undefined);

export const updateWithdrawalMethod = (id: string, body: { is_default?: boolean; is_active?: boolean }) =>
	api.patch<{
		id: string;
		provider: string;
		label?: string | null;
		account: string;
		currency_code?: string | null;
		is_default: boolean;
		is_active: boolean;
	}>(`/me/wallet/withdrawal-methods/${id}`, body);

export const cancelSubscription = (idemKey?: string) =>
	api.post('/me/subscription/cancel', undefined, {
		'Idempotency-Key': idemKey ?? crypto.randomUUID()
	});
export const reactivateSubscription = (idemKey?: string) =>
	api.post('/me/subscription/reactivate', undefined, {
		'Idempotency-Key': idemKey ?? crypto.randomUUID()
	});

export interface PaymentProvider {
	id: string;
	name: string;
	description: string;
	enabled: boolean;
	/** §17/ADR-012: provider can run subscription (recurring) checkout — stripe/paystack only. */
	recurring?: boolean;
}

export const listPaymentProviders = () => api.get<PaymentProvider[]>('/payment-providers');

export interface SubscriptionCheckout {
	checkout_url: string;
}

export const createSubscription = (plan: string, provider: string, idemKey?: string) =>
	api.post<SubscriptionCheckout>('/subscriptions', { plan, provider }, {
		'Idempotency-Key': idemKey ?? crypto.randomUUID()
	});

/* ---- danger ---- */
export const exportData = () => api.post('/me/data-export');
export const cancelDataExport = () => api.delete('/me/data-export');
// POST /me/deactivate requires { password } — the backend verifies the
// credential before soft-deactivating so a stolen session token alone
// cannot deactivate the account (Section 50 / DeactivateAccount handler).
export const deactivateAccount = (password: string) => api.post('/me/deactivate', { password });
export const deleteAccount = () => api.delete('/me');

/* ---- content manager (dashboard) ---- */
export const publishContent = (id: string) => api.post(`/content/${id}/publish`);
export const archiveContent = (id: string) => api.post(`/content/${id}/archive`);
export const deleteContent = (id: string) => api.delete(`/content/${id}`);

/* ---- relationships (dashboard) ---- */
export const leaveSpace = (slug: string) => api.delete(`/spaces/${slug}/leave`);
export const unfollowTag = (slug: string) => api.delete(`/tags/${slug}/follow`);
export const unblockUser = (id: string) => api.delete(`/users/${id}/block`);
export const blockUser = (id: string) => api.post(`/users/${id}/block`);
export const muteUser = (id: string) => api.post(`/users/${id}/mute`);
export const unmuteUser = (id: string) => api.delete(`/users/${id}/mute`);
export const unmuteSpace = (slug: string) => api.delete(`/spaces/${slug}/mute`);

export type FollowableType = 'user' | 'organization' | 'space' | 'tag' | 'source';

export interface FollowToggleResponse {
	following?: boolean;
	is_following?: boolean;
	follower_count?: number;
}

export const toggleFollow = (
	type: FollowableType,
	id: string,
	slug: string | undefined,
	currently: boolean
) => {
	const target = type === 'space' || type === 'tag' || type === 'source' ? (slug || id) : id;
	// Follows always act as the operator: buttons show the operator's state
	// regardless of the "Interact as" selection, so toggles never forward
	// actor_id (spec §31 follow-system amendment).
	switch (type) {
		case 'user':
			return currently
			? api.delete<FollowToggleResponse>(`/users/${target}/follow`)
				: api.post<FollowToggleResponse>(`/users/${target}/follow`);
		case 'organization':
			return currently
			? api.delete<FollowToggleResponse>(`/organizations/${target}/follow`)
				: api.post<FollowToggleResponse>(`/organizations/${target}/follow`);
		case 'space':
			return currently
			? api.delete<FollowToggleResponse>(`/spaces/${target}/follow`)
				: api.post<FollowToggleResponse>(`/spaces/${target}/follow`);
		case 'tag':
			return currently
			? api.delete<FollowToggleResponse>(`/tags/${target}/follow`)
				: api.post<FollowToggleResponse>(`/tags/${target}/follow`);
		case 'source':
			return currently
			? api.delete<FollowToggleResponse>(`/sources/${target}/follow`)
				: api.post<FollowToggleResponse>(`/sources/${target}/follow`);
	}
};

/* ---- reports (Section 51) ---- */
export const reportUser = (id: string, body: { reason: string; notes?: string; evidence_urls?: string[] }) =>
	api.post<{ id: string }>(`/users/${id}/report`, body);
export const reportContent = (id: string, body: { reason: string; notes?: string; evidence_urls?: string[] }) =>
	api.post<{ id: string }>(`/content/${id}/report`, body);
export const reportComment = (id: string, body: { reason: string; notes?: string; evidence_urls?: string[] }) =>
	api.post<{ id: string }>(`/comments/${id}/report`, body);
export const reportSpace = (id: string, body: { reason: string; notes?: string; evidence_urls?: string[] }) =>
	api.post<{ id: string }>(`/spaces/${id}/report`, body);
export const reportSource = (slug: string, body: { reason: string; notes?: string; evidence_urls?: string[] }) =>
	api.post<{ id: string }>(`/sources/${slug}/report`, body);
/** Section 51 — POST /thread/replies/{id}/report (entity_type 'forum_reply'). */
export const reportForumReply = (id: string, body: { reason: string; notes?: string; evidence_urls?: string[] }) =>
	api.post<{ id: string }>(`/thread/replies/${id}/report`, body);
/** Section 48 — POST /dm/conversations/{id}/messages/{mid}/report */
export const reportDMMessage = (conversationId: string, messageId: string, body: { reason: string; notes?: string; evidence_urls?: string[] }) =>
	api.post<{ id: string }>(`/dm/conversations/${conversationId}/messages/${messageId}/report`, body);

/* ---- newsletter preferences (Section 62, ADR-080) ---- */
export const patchNewsletterPreferences = (v: { digest_enabled?: boolean; campaign_enabled?: boolean }) =>
	api.patch<{ digest_enabled: boolean; campaign_enabled: boolean }>('/newsletter/preferences', v);

export const unsubscribeNewsletter = (email: string) =>
	api.delete<{ unsubscribed: boolean }>(`/newsletter/unsubscribe?email=${encodeURIComponent(email)}`);


