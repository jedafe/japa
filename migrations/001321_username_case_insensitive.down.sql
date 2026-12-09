DROP INDEX IF EXISTS idx_username_redirects_lower;
DROP INDEX IF EXISTS idx_users_username_global;
CREATE UNIQUE INDEX idx_users_username_global ON public.users USING btree (username);
