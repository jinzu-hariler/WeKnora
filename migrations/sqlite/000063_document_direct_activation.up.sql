-- Only advance the latest usable original. Keep historical review records,
-- including explicit rejections. No KB or agent rows are changed here.
UPDATE document_library_versions
SET effective_at = CURRENT_TIMESTAMP, approval_status = 'automatic'
WHERE approval_status IN ('pending','approved') AND parse_status = 'ready'
  AND effective_at IS NULL AND object_path <> ''
  AND EXISTS (
      SELECT 1 FROM document_library_documents d
      WHERE d.id = document_library_versions.document_id
        AND d.tenant_id = document_library_versions.tenant_id
        AND d.current_version = document_library_versions.version
        AND d.effective_version < d.current_version
        AND d.recycled_at IS NULL AND NOT d.purging
  );

UPDATE document_library_documents
SET effective_version = current_version, revision = revision + 1
WHERE effective_version < current_version AND recycled_at IS NULL AND NOT purging
  AND EXISTS (
      SELECT 1 FROM document_library_versions v
      WHERE v.tenant_id = document_library_documents.tenant_id
        AND v.document_id = document_library_documents.id
        AND v.version = document_library_documents.current_version
        AND v.approval_status = 'automatic' AND v.effective_at IS NOT NULL
        AND v.parse_status = 'ready'
  );
