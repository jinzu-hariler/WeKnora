ALTER TABLE data_sources ADD COLUMN library_owner_id VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE document_library_documents ADD COLUMN source_key VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE document_library_documents ADD COLUMN source_info TEXT NOT NULL DEFAULT '';
ALTER TABLE document_library_pending ADD COLUMN source_key VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE document_library_pending ADD COLUMN source_info TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX uq_library_source_item ON document_library_documents (tenant_id, source_key) WHERE source_key <> '';
CREATE INDEX idx_library_pending_source ON document_library_pending (tenant_id, source_key) WHERE source_key <> '';
