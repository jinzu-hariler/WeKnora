CREATE TABLE document_media_exports (
    version_id VARCHAR(36) NOT NULL REFERENCES document_library_versions(id) ON DELETE CASCADE,
    tenant_id BIGINT NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    state VARCHAR(20) NOT NULL DEFAULT 'queued',
    attempts INTEGER NOT NULL DEFAULT 0,
    lease VARCHAR(36) NOT NULL DEFAULT '',
    retry_at BIGINT NOT NULL DEFAULT 0,
    problem VARCHAR(100) NOT NULL DEFAULT '',
    payload TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id,knowledge_id,version_id)
);
