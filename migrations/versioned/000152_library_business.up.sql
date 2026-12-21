ALTER TABLE document_library_documents ADD COLUMN business_metadata TEXT NOT NULL DEFAULT '{}';
CREATE INDEX idx_library_copy ON document_library_links (tenant_id, knowledge_id, knowledge_base_id);
