CREATE TABLE document_library_documents (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    title VARCHAR(512) NOT NULL,
    current_version INTEGER NOT NULL DEFAULT 0,
    tags JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_by VARCHAR(36) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_doc_library_documents_tenant_updated
    ON document_library_documents (tenant_id, updated_at DESC);

CREATE TABLE document_library_versions (
    id VARCHAR(36) PRIMARY KEY,
    document_id VARCHAR(36) NOT NULL REFERENCES document_library_documents(id) ON DELETE CASCADE,
    tenant_id BIGINT NOT NULL,
    version INTEGER NOT NULL,
    file_name VARCHAR(512) NOT NULL,
    file_type VARCHAR(32) NOT NULL DEFAULT '',
    file_size BIGINT NOT NULL DEFAULT 0,
    file_hash VARCHAR(64) NOT NULL DEFAULT '',
    object_path TEXT NOT NULL,
    search_text_path TEXT NOT NULL DEFAULT '',
    parse_status VARCHAR(32) NOT NULL DEFAULT 'ready',
    created_by VARCHAR(36) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (document_id, version)
);

CREATE INDEX idx_doc_library_versions_tenant_hash
    ON document_library_versions (tenant_id, file_hash);

CREATE TABLE document_library_terms (
    tenant_id BIGINT NOT NULL,
    document_id VARCHAR(36) NOT NULL REFERENCES document_library_documents(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    term VARCHAR(128) NOT NULL,
    PRIMARY KEY (document_id, version, term)
);

CREATE INDEX idx_doc_library_terms_lookup
    ON document_library_terms (tenant_id, term, document_id, version);

CREATE TABLE document_library_links (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    document_id VARCHAR(36) NOT NULL REFERENCES document_library_documents(id) ON DELETE CASCADE,
    knowledge_base_id VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL DEFAULT '',
    synced_version INTEGER NOT NULL DEFAULT 0,
    pending_version INTEGER NOT NULL DEFAULT 0,
    sync_status VARCHAR(32) NOT NULL DEFAULT 'pending',
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (document_id, knowledge_base_id)
);

CREATE INDEX idx_doc_library_links_tenant_kb
    ON document_library_links (tenant_id, knowledge_base_id);
