-- §43 word-floor parity correction: Go's strings.Fields splits on the full
-- Unicode White_Space property (U+0085 NEL, U+00A0 NBSP, U+1680, U+2000-200A,
-- U+2028/2029, U+202F, U+205F, U+3000 — verified against unicode.IsSpace),
-- but PostgreSQL's \s misses several of them in UTF-8 databases (measured:
-- NBSP and NEL do NOT split, U+2028 does). A revision whose word count
-- hinges on non-breaking spaces therefore straddled the floor differently
-- in the SQL batch gates than in the Go reference (bots.TipTapText +
-- strings.Fields) the reader's dto.Indexable uses. Normalizing every
-- Unicode White_Space rune to a plain space before the \s+ split makes the
-- two counting paths exact — the floor contract is one lattice, not two
-- near-identical ones.
CREATE OR REPLACE FUNCTION wiki_revision_word_count(doc jsonb) RETURNS integer
LANGUAGE plpgsql IMMUTABLE AS $func$
DECLARE
    normalized text;
BEGIN
    -- translate() maps each Unicode White_Space rune to a plain space;
    -- ASCII whitespace already matches \s and needs no mapping.
    normalized := translate(
        wiki_tiptap_text(doc),
        chr(133) || chr(160) || chr(5760) ||
        chr(8192) || chr(8193) || chr(8194) || chr(8195) || chr(8196) ||
        chr(8197) || chr(8198) || chr(8199) || chr(8200) || chr(8201) || chr(8202) ||
        chr(8232) || chr(8233) || chr(8239) || chr(8287) || chr(12288),
        repeat(' ', 19)
    );
    normalized := btrim(normalized);
    IF length(normalized) = 0 THEN
        RETURN 0;
    END IF;
    RETURN array_length(regexp_split_to_array(normalized, '\s+'), 1);
END
$func$;
