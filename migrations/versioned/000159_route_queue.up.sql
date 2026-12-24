-- Negative due_at means terminal or legacy. Legacy runs have no verified submitter.
ALTER TABLE document_library_route_runs ADD COLUMN due_at BIGINT NOT NULL DEFAULT -1;
ALTER TABLE document_library_route_runs ADD COLUMN actor TEXT NOT NULL DEFAULT '';
ALTER TABLE document_library_route_runs ADD COLUMN auto_link BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX idx_route_due ON document_library_route_runs(due_at,started) WHERE due_at >= 0;
