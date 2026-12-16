// Shared parsing helpers for the extraction-assist diagnostic envelopes
// persisted on intel_records.confidence/evidence (ADR-145). The envelopes are
// diagnostics only; canonical extraction values remain in intel_records.extracted.

export const SYSTEMONE_EXTRACTION_ASSIST_SCHEMA = 'intel.systemone_extraction_assist/v1';

export function parseJsonObject(value: unknown): Record<string, unknown> | null {
	if (value == null || value === '') return null;

	if (typeof value === 'string') {
		try {
			const parsed: unknown = JSON.parse(value);
			return parseJsonObject(parsed);
		} catch {
			return null;
		}
	}

	if (typeof value === 'object' && !Array.isArray(value)) {
		return value as Record<string, unknown>;
	}

	return null;
}

export function hasSystemOneExtractionDiagnostics(confidence: unknown): boolean {
	return parseJsonObject(confidence)?.schema === SYSTEMONE_EXTRACTION_ASSIST_SCHEMA;
}
