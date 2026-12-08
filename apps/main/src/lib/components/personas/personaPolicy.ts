import type { PersonaActivityPolicy, PersonaActivityPolicyInput } from '#lib/api/personas.js';

/** Fully populated policy form shape — the loose API type marks every key
 * optional because stored personas may predate newer policy fields. */
export type PersonaPolicyForm = PersonaActivityPolicy & PersonaActivityPolicyInput;

/**
 * §68 documented orchestration defaults. Returned fresh on every call so a
 * form can mutate arrays/maps without leaking them into the next persona.
 */
export function defaultPersonaActivityPolicy(): PersonaPolicyForm {
	return {
		actions_per_day: 10,
		eligible_content_types: ['blog_post', 'guide', 'discussion', 'forum_thread'],
		eligible_spaces: [],
		eligible_form_slugs: ['feedback', 'community-checkin'],
		allow_triggered_forms: false,
		min_content_age_hours: 1,
		action_budget: {
			comment: 4,
			forum_answer: 2,
			forum_question: 1,
			follow: 5,
			react: 20,
			bookmark: 10,
			form_submit: 2
		},
		avoid_recent_authors: [],
		active_hours_utc: [8, 22],
		avoid_own_content: true
	};
}
