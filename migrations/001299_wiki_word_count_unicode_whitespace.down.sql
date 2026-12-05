-- Restores the 001297 counting form (ASCII-only \s splitting).
CREATE OR REPLACE FUNCTION wiki_revision_word_count(doc jsonb) RETURNS integer
LANGUAGE sql IMMUTABLE AS $func$
    SELECT CASE
        WHEN length(btrim(wiki_tiptap_text(doc))) = 0 THEN 0
        ELSE array_length(regexp_split_to_array(btrim(wiki_tiptap_text(doc)), '\s+'), 1)
    END
$func$;
