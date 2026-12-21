-- Preserve versions already used by knowledge bases on rollback. The prior
-- application understands 'legacy' for active versions without a reviewer.
UPDATE document_library_versions SET approval_status = 'legacy'
WHERE approval_status = 'automatic';
