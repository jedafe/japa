-- 001364 down — remove the platform system bot. Fails if rows already
-- reference it as author/uploader; that is intentional: reassign or soft-
-- delete dependent rows before rolling back.
DELETE FROM public.users WHERE id = 'a6c51235-d472-4efc-97d0-80c3cba20394';
