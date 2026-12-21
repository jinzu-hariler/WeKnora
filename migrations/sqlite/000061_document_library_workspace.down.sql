DROP INDEX idx_doc_library_workspace;
ALTER TABLE document_library_documents DROP COLUMN revision;
ALTER TABLE document_library_documents DROP COLUMN purging;
ALTER TABLE document_library_documents DROP COLUMN recycled_by;
ALTER TABLE document_library_documents DROP COLUMN recycled_at;
ALTER TABLE document_library_documents DROP COLUMN folder_path;
