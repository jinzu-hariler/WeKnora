DROP INDEX IF EXISTS idx_library_pending_source;
DROP INDEX IF EXISTS uq_library_source_item;
ALTER TABLE document_library_pending DROP COLUMN source_info;
ALTER TABLE document_library_pending DROP COLUMN source_key;
ALTER TABLE document_library_documents DROP COLUMN source_info;
ALTER TABLE document_library_documents DROP COLUMN source_key;
UPDATE data_sources SET status='paused', deleted_at=CURRENT_TIMESTAMP WHERE library_owner_id<>'' AND deleted_at IS NULL;
ALTER TABLE data_sources DROP COLUMN library_owner_id;
