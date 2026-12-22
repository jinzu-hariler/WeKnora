CREATE TABLE document_media_agents (
    tenant_id BIGINT PRIMARY KEY,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    model_id VARCHAR(36) NOT NULL DEFAULT '',
    prompt TEXT NOT NULL DEFAULT '',
    provider_id VARCHAR(36) NOT NULL DEFAULT '',
    public_names TEXT NOT NULL DEFAULT ''
);
CREATE TABLE document_media_runs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    version_id VARCHAR(36) NOT NULL REFERENCES document_library_versions(id) ON DELETE CASCADE,
    started BIGINT NOT NULL,
    elapsed_ms BIGINT NOT NULL,
    model_id VARCHAR(36) NOT NULL,
    kind VARCHAR(16) NOT NULL,
    problem VARCHAR(100) NOT NULL,
    search_state VARCHAR(32) NOT NULL
);
CREATE INDEX document_media_runs_recent ON document_media_runs(tenant_id,started DESC);
