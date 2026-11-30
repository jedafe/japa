/**
 * Convert a `datetime-local` input value ("YYYY-MM-DDTHH:mm") to a UTC
 * ISO 8601 instant. The bare input string is browser-local wall time —
 * it must be resolved to an instant here, where the user's timezone is
 * known, because the API stores publish_at as a timestamptz.
 * Values already carrying a zone/seconds pass through unchanged.
 */
export function localDateTimeToIso(value: string | null | undefined): string | null {
	if (!value) return null;
	if (/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(value)) {
		const d = new Date(value);
		return isNaN(d.getTime()) ? value : d.toISOString();
	}
	return value;
}

/**
 * Inverse of localDateTimeToIso — convert an ISO 8601 instant (e.g. an
 * API timestamptz like "2026-10-15T11:00:00+01:00") to the
 * `datetime-local` input format "YYYY-MM-DDTHH:mm" in the browser's
 * local timezone. Unparseable values return null so the input clears
 * instead of tripping the browser's format validation.
 */
export function isoToLocalDateTime(value: string | null | undefined): string | null {
	if (!value) return null;
	const d = new Date(value);
	if (isNaN(d.getTime())) return null;
	const pad = (n: number) => String(n).padStart(2, '0');
	return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/**
 * Calendar destination-timezone helpers (§86/ADR-094). Calendar entries are
 * wall times in the DESTINATION's timezone — "visa window opens Oct 1, 9am"
 * means 9am in the destination country. The API stores instants plus the
 * entry's IANA zone; rendering converts back into that zone so every viewer
 * sees the destination-local wall time regardless of their own timezone.
 * Write paths send the raw datetime-local wall value to the API, which is
 * authoritative for the zone — no client-side wall→instant conversion is
 * needed (or possible without the zone data).
 */

/** Wall-clock parts of an instant in a specific IANA timezone. */
export function zonedWallParts(
	instant: Date,
	tz: string
): { year: number; month: number; day: number; hour: number; minute: number } | null {
	try {
		const parts = new Intl.DateTimeFormat('en-US', {
			timeZone: tz || 'UTC',
			year: 'numeric',
			month: '2-digit',
			day: '2-digit',
			hour: '2-digit',
			minute: '2-digit',
			hourCycle: 'h23'
		}).formatToParts(instant);
		const get = (type: string) => Number(parts.find((p) => p.type === type)?.value ?? '0');
		return {
			year: get('year'),
			month: get('month'),
			day: get('day'),
			hour: get('hour') % 24,
			minute: get('minute')
		};
	} catch {
		return null;
	}
}

/**
 * Convert an ISO instant to the `datetime-local` input format in the given
 * timezone — the inverse of what the API does on write. Used to seed edit
 * forms so the input shows the destination-local wall time.
 */
export function isoToZonedDateTime(value: string | null | undefined, tz: string): string {
	if (!value) return '';
	const d = new Date(value);
	if (isNaN(d.getTime())) return '';
	const wall = zonedWallParts(d, tz);
	if (!wall) return '';
	const pad = (n: number) => String(n).padStart(2, '0');
	return `${wall.year}-${pad(wall.month)}-${pad(wall.day)}T${pad(wall.hour)}:${pad(wall.minute)}`;
}

/**
 * The destination-local calendar day ("YYYY-MM-DD") of an instant in the
 * given timezone — the key calendar grids index entries by, so an entry
 * lands on the same wall day for every viewer.
 */
export function zonedDayKey(value: string | Date, tz: string): string {
	const d = typeof value === 'string' ? new Date(value) : value;
	if (isNaN(d.getTime())) return '';
	const wall = zonedWallParts(d, tz);
	if (!wall) return '';
	const pad = (n: number) => String(n).padStart(2, '0');
	return `${wall.year}-${pad(wall.month)}-${pad(wall.day)}`;
}
