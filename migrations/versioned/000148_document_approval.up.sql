ALTER TABLE document_library_documents ADD COLUMN effective_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE document_library_versions ADD COLUMN content_hash VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE document_library_versions ADD COLUMN approval_status VARCHAR(16) NOT NULL DEFAULT 'pending';
ALTER TABLE document_library_versions ADD COLUMN reviewed_by VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE document_library_versions ADD COLUMN reviewed_at TIMESTAMPTZ;
ALTER TABLE document_library_versions ADD COLUMN review_note TEXT NOT NULL DEFAULT '';
ALTER TABLE document_library_versions ADD COLUMN effective_at TIMESTAMPTZ;
ALTER TABLE document_library_versions ADD COLUMN activated_by VARCHAR(36) NOT NULL DEFAULT '';
CREATE INDEX idx_doc_library_content_hash ON document_library_versions (tenant_id, content_hash);
-- Preserve previously published originals without inventing reviewer identities.
UPDATE document_library_versions SET approval_status = 'legacy';
UPDATE document_library_documents
SET effective_version = current_version
WHERE EXISTS (
    SELECT 1 FROM document_library_links l
    WHERE l.document_id = document_library_documents.id
      AND l.tenant_id = document_library_documents.tenant_id
      AND (l.synced_version = document_library_documents.current_version
        OR l.pending_version = document_library_documents.current_version)
);
-- Unpublished originals still require a decision. Older versions stay historical.
UPDATE document_library_versions SET approval_status = 'pending'
WHERE EXISTS (
    SELECT 1 FROM document_library_documents d
    WHERE d.id = document_library_versions.document_id
      AND d.tenant_id = document_library_versions.tenant_id
      AND d.current_version = document_library_versions.version AND d.effective_version = 0
);
