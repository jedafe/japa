-- Ref: .jeos/sections/68-ai-personas.md (voice resolution)
-- Empty or whitespace-only persona voice overrides are cleared overrides, not
-- meaningful prompts. COALESCE would otherwise treat '' as authoritative and
-- permanently mask the linked shared voice.
UPDATE ai_personas
SET voice_prompt = NULL
WHERE voice_prompt IS NOT NULL
  AND btrim(voice_prompt) = '';
