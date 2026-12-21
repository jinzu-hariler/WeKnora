ALTER TABLE document_library_documents ADD COLUMN routing TEXT NOT NULL DEFAULT '';
CREATE TABLE document_library_routing (
    tenant_id BIGINT PRIMARY KEY,
    mode VARCHAR(16) NOT NULL,
    advisor_id VARCHAR(36) NOT NULL,
    media_id VARCHAR(36) NOT NULL
);
