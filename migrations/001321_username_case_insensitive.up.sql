-- §50 case-insensitive username amendment: uniqueness and resolution are
-- case-insensitive while storage stays case-preserving. The case-sensitive
-- unique index let Alice/alice coexist and made mixed-case profiles
-- unreachable through the lowercased frontend edge.
DROP INDEX IF EXISTS idx_users_username_global;
CREATE UNIQUE INDEX idx_users_username_global ON public.users USING btree (lower(username));

-- Redirect rows resolve case-insensitively too; the lower-unique constraint
-- prevents case-variant rows from making a former handle ambiguous.
CREATE UNIQUE INDEX IF NOT EXISTS idx_username_redirects_lower ON public.username_redirects USING btree (lower(username));
