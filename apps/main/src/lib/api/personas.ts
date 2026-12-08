/**
 * Persona API client — delegated authorship (spec §1.8).
 * Feeds the "Interact as" picker: personas the operator may drive via
 * author_id/actor_id overrides. GET /me/personas is gated server-side on
 * content.assign_author — callers without it get a 403, which the store
 * degrades to an empty list.
 */
import { api } from '#lib/api/client.js';

/** GET /me/personas row — slim payload for pickers. */
export interface AssignablePersona {
	/** ai_personas.id */
	id: string;
	/** Backing bot user id — the value sent as author_id/actor_id. */
	user_id: string;
	/** Display name (user_profiles.display_name ?? username). */
	name: string;
	username: string;
	avatar_url?: string | null;
	geo_space_id?: string | null;
	geo_space_name?: string | null;
}

export async function listAssignablePersonas(): Promise<AssignablePersona[]> {
	const res = await api.get<AssignablePersona[]>('/me/personas');
	return res.data ?? [];
}

export interface PersonaActivityPolicy {
	actions_per_day?: number;
	eligible_content_types?: string[];
	eligible_spaces?: string[];
	eligible_form_slugs?: string[];
	allow_triggered_forms?: boolean;
	min_content_age_hours?: number;
	action_budget?: Record<string, number>;
	avoid_recent_authors?: string[];
	active_hours_utc?: [number, number];
	avoid_own_content?: boolean;
	[key: string]: unknown;
}

/**
 * Admin persona detail — GET /admin/personas/{id}. Only resolvable by
 * viewers holding persona.manage (the route enforces it); the profile
 * page surfaces an Edit affordance when PublicUser.persona_id is set.
 */
export interface PersonaDetail {
	id: string;
	user_id: string;
	disclosure_mode: string;
	autonomy_mode: string;
	voice_id?: string;
	voice_name?: string;
	voice_prompt?: string | null;
	voice_prompt_override?: string | null;
	activity_policy?: PersonaActivityPolicy;
	status: string;
	backing_username: string;
	profile_name: string;
	profile_slug?: string;
	profile_tagline?: string | null;
	geo_space_id?: string;
	geo_space_name?: string | null;
	geo_space_slug?: string | null;
	geo_space_level?: string | null;
	avatar_url?: string | null;
	cover_url?: string | null;
	avatar_media_id?: string;
	header_media_id?: string;
	profession?: string | null;
	location?: string | null;
	website_url?: string | null;
	education?: string | null;
	interests?: string[];
	tips_enabled?: boolean;
	points_balance?: number;
	created_at?: string;
	updated_at?: string;
}

/** GET /admin/personas row — list projection plus activity stats (§68). */
export interface PersonaListItem extends PersonaDetail {
	total_actions?: number;
	last_action_at?: string | null;
}

/** Mandatory activity-policy shape accepted by POST /admin/personas. */
export interface PersonaActivityPolicyInput {
	actions_per_day: number;
	eligible_content_types: string[];
	eligible_spaces: string[];
	eligible_form_slugs: string[];
	allow_triggered_forms: boolean;
	min_content_age_hours: number;
	action_budget: Record<string, number>;
	avoid_recent_authors: string[];
	active_hours_utc: [number, number];
	avoid_own_content: boolean;
}

/** POST /admin/personas item — the backend accepts a batch array (§68). */
export interface CreatePersonaInput {
	name: string;
	slug: string;
	tagline?: string;
	voice_id?: string;
	voice_prompt?: string;
	disclosure_mode: string;
	autonomy_mode: string;
	activity_policy: PersonaActivityPolicyInput;
	geo_space?: string;
}

export interface ProvisionPersonaResult {
	input: CreatePersonaInput;
	id?: string;
	error?: string;
}

/** PATCH /admin/personas/{id} body — send only changed fields. */
export interface UpdatePersonaInput {
	name?: string;
	tagline?: string;
	username?: string;
	disclosure_mode?: string;
	autonomy_mode?: string;
	voice_id?: string;
	voice_prompt?: string;
	activity_policy?: PersonaActivityPolicy;
	status?: string;
	avatar_url?: string;
	avatar_media_id?: string;
	cover_url?: string;
	header_media_id?: string;
	profession?: string;
	location?: string;
	website_url?: string;
	education?: string;
	interests?: string[];
	tips_enabled?: boolean;
	geo_space?: string;
}

export async function getPersona(id: string): Promise<PersonaDetail | null> {
	const res = await api.get<PersonaDetail>(`/admin/personas/${id}`);
	return res.data ?? null;
}

export async function updatePersona(
	id: string,
	body: UpdatePersonaInput
): Promise<{ ok: boolean; error?: string }> {
	const res = await api.patch<PersonaDetail>(`/admin/personas/${id}`, body);
	if (res.error) return { ok: false, error: res.error.message };
	return { ok: true };
}

/** Provision one persona through the backend's transactional batch route. */
export async function createPersona(
	input: CreatePersonaInput
): Promise<{ ok: boolean; id?: string; error?: string }> {
	const res = await api.post<ProvisionPersonaResult[]>('/admin/personas', [input]);
	if (res.error) return { ok: false, error: res.error.message };
	const row = res.data?.[0];
	if (row?.error) return { ok: false, error: row.error };
	return { ok: true, id: row?.id };
}
