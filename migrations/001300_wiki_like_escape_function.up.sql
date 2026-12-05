-- User-input search terms are concatenated into ILIKE patterns; unescaped
-- %/_ characters in the input otherwise act as wildcards (pattern injection
-- — loose matches, never SQL injection since the value is parameterized).
-- Same escaping precedent as ai_agent.sql, factored into one immutable
-- helper so every wiki search shares it.
CREATE OR REPLACE FUNCTION wiki_like_escape(term text) RETURNS text
LANGUAGE sql IMMUTABLE AS $func$
    SELECT replace(replace(replace(term, chr(92), chr(92) || chr(92)), '%', chr(92) || '%'), '_', chr(92) || '_')
$func$;
