CREATE TABLE IF NOT EXISTS wiki_fact_reviews (
 id TEXT PRIMARY KEY, tenant_id BIGINT NOT NULL, knowledge_base_id TEXT NOT NULL, page_id TEXT NOT NULL,
 previous_id TEXT NOT NULL, actor TEXT NOT NULL, state TEXT NOT NULL, version INTEGER NOT NULL,
 fingerprint TEXT NOT NULL, payload TEXT NOT NULL, created_at TIMESTAMP NOT NULL,
 UNIQUE(tenant_id, knowledge_base_id, page_id, previous_id)
);
CREATE INDEX IF NOT EXISTS wiki_fact_reviews_page ON wiki_fact_reviews(tenant_id, knowledge_base_id, page_id, created_at);
