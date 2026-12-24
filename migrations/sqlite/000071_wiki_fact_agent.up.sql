CREATE TABLE IF NOT EXISTS wiki_fact_agents (
 tenant_id BIGINT NOT NULL, knowledge_base_id TEXT NOT NULL,
 model_id TEXT NOT NULL DEFAULT '', prompt TEXT NOT NULL DEFAULT '',
 auto_check BOOLEAN NOT NULL DEFAULT FALSE, daily BOOLEAN NOT NULL DEFAULT FALSE,
 hour INTEGER NOT NULL DEFAULT 14, auto_since BIGINT NOT NULL DEFAULT 0, daily_since BIGINT NOT NULL DEFAULT 0,
 lease_until BIGINT NOT NULL DEFAULT 0, PRIMARY KEY(tenant_id,knowledge_base_id)
);
CREATE TABLE IF NOT EXISTS wiki_fact_attempts (
 tenant_id BIGINT NOT NULL, knowledge_base_id TEXT NOT NULL, page_id TEXT NOT NULL,
 version INTEGER NOT NULL, started BIGINT NOT NULL, origin TEXT NOT NULL, problem TEXT NOT NULL,
 PRIMARY KEY(tenant_id,knowledge_base_id,page_id)
);
CREATE INDEX IF NOT EXISTS wiki_fact_review_history ON wiki_fact_reviews(tenant_id,knowledge_base_id,created_at);
