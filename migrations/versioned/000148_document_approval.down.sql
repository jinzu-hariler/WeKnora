DROP INDEX idx_doc_library_content_hash;
ALTER TABLE document_library_versions DROP COLUMN activated_by;
ALTER TABLE document_library_versions DROP COLUMN effective_at;
ALTER TABLE document_library_versions DROP COLUMN review_note;
ALTER TABLE document_library_versions DROP COLUMN reviewed_at;
ALTER TABLE document_library_versions DROP COLUMN reviewed_by;
ALTER TABLE document_library_versions DROP COLUMN approval_status;
ALTER TABLE document_library_versions DROP COLUMN content_hash;
ALTER TABLE document_library_documents DROP COLUMN effective_version;
