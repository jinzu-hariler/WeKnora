CREATE TABLE document_library_documents (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    title TEXT NOT NULL,
    current_version INTEGER NOT NULL DEFAULT 0,
    tags TEXT NOT NULL DEFAULT '[]',
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_doc_library_documents_tenant_updated
    ON document_library_documents (tenant_id, updated_at DESC);

CREATE TABLE document_library_versions (
    id TEXT PRIMARY KEY,
    document_id TEXT NOT NULL REFERENCES document_library_documents(id) ON DELETE CASCADE,
    tenant_id INTEGER NOT NULL,
    version INTEGER NOT NULL,
    file_name TEXT NOT NULL,
    file_type TEXT NOT NULL DEFAULT '',
    file_size INTEGER NOT NULL DEFAULT 0,
    file_hash TEXT NOT NULL DEFAULT '',
    object_path TEXT NOT NULL,
    search_text_path TEXT NOT NULL DEFAULT '',
    parse_status TEXT NOT NULL DEFAULT 'ready',
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (document_id, version)
);

CREATE INDEX idx_doc_library_versions_tenant_hash
    ON document_library_versions (tenant_id, file_hash);

CREATE TABLE document_library_terms (
    tenant_id INTEGER NOT NULL,
    document_id TEXT NOT NULL REFERENCES document_library_documents(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    term TEXT NOT NULL,
    PRIMARY KEY (document_id, version, term)
);

CREATE INDEX idx_doc_library_terms_lookup
    ON document_library_terms (tenant_id, term, document_id, version);

CREATE TABLE document_library_links (
    id TEXT PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    document_id TEXT NOT NULL REFERENCES document_library_documents(id) ON DELETE CASCADE,
    knowledge_base_id TEXT NOT NULL,
    knowledge_id TEXT NOT NULL DEFAULT '',
    synced_version INTEGER NOT NULL DEFAULT 0,
    pending_version INTEGER NOT NULL DEFAULT 0,
    sync_status TEXT NOT NULL DEFAULT 'pending',
    last_error TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (document_id, knowledge_base_id)
);

CREATE INDEX idx_doc_library_links_tenant_kb
    ON document_library_links (tenant_id, knowledge_base_id);
