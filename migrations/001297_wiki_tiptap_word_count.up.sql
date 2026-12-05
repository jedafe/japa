-- §80 corrected word counting amendment: the jsonpath ** accessor matches
-- each TipTap text leaf once per array-unwrapping expansion, so hand-written
-- SQL word counts doubled (worse at deeper nesting) and batch indexability
-- gates disagreed with the Go reference count. These immutable functions
-- share one correct implementation across every SQL consumer.

-- wiki_tiptap_text mirrors bots.TipTapText exactly: bare JSON strings pass
-- through; object trees emit text-node values in document order, descending
-- content arrays recursively.
CREATE OR REPLACE FUNCTION wiki_tiptap_text(doc jsonb) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS $func$
DECLARE
    result text := '';
    child  jsonb;
    piece  text;
BEGIN
    IF doc IS NULL THEN
        RETURN '';
    END IF;

    IF jsonb_typeof(doc) = 'string' THEN
        RETURN doc #>> '{}';
    END IF;

    IF jsonb_typeof(doc) = 'object' THEN
        IF doc ? 'text' AND jsonb_typeof(doc -> 'text') = 'string' THEN
            result := doc ->> 'text';
        END IF;

        IF doc ? 'content' AND jsonb_typeof(doc -> 'content') = 'array' THEN
            FOR child IN SELECT value FROM jsonb_array_elements(doc -> 'content') LOOP
                piece := wiki_tiptap_text(child);
                IF piece <> '' THEN
                    result := result || CASE WHEN result = '' THEN '' ELSE ' ' END || piece;
                END IF;
            END LOOP;
        END IF;
    END IF;

    RETURN result;
END
$func$;

-- wiki_revision_word_count matches strings.Fields semantics: split on
-- whitespace runs, never count empties (the pre-fix string_to_array form
-- counted empty elements for repeated spaces AND missed newline splits).
CREATE OR REPLACE FUNCTION wiki_revision_word_count(doc jsonb) RETURNS integer
LANGUAGE sql IMMUTABLE AS $func$
    SELECT CASE
        WHEN length(btrim(wiki_tiptap_text(doc))) = 0 THEN 0
        ELSE array_length(regexp_split_to_array(btrim(wiki_tiptap_text(doc)), '\s+'), 1)
    END
$func$;
