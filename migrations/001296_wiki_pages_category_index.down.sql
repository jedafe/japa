-- +migrate NoTransaction
DROP INDEX CONCURRENTLY IF EXISTS idx_wiki_pages_category_active;
