ALTER TABLE document_library_documents ADD COLUMN folder_path TEXT NOT NULL DEFAULT '';
ALTER TABLE document_library_documents ADD COLUMN recycled_at TIMESTAMPTZ;
ALTER TABLE document_library_documents ADD COLUMN recycled_by VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE document_library_documents ADD COLUMN purging BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE document_library_documents ADD COLUMN revision INTEGER NOT NULL DEFAULT 0;
CREATE INDEX idx_doc_library_workspace ON document_library_documents (tenant_id, recycled_at, updated_at);
