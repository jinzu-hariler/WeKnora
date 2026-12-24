DROP INDEX IF EXISTS idx_route_due;
ALTER TABLE document_library_route_runs DROP COLUMN auto_link;
ALTER TABLE document_library_route_runs DROP COLUMN actor;
ALTER TABLE document_library_route_runs DROP COLUMN due_at;
