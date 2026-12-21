ALTER TABLE document_library_routing ADD COLUMN model_id VARCHAR(128) NOT NULL DEFAULT '';
ALTER TABLE document_library_routing ADD COLUMN prompt TEXT NOT NULL DEFAULT '';
ALTER TABLE document_library_routing ADD COLUMN advisor_rule TEXT NOT NULL DEFAULT '';
ALTER TABLE document_library_routing ADD COLUMN media_rule TEXT NOT NULL DEFAULT '';
ALTER TABLE document_library_routing ADD COLUMN threshold INTEGER NOT NULL DEFAULT 90;

CREATE TABLE document_library_route_runs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    document_id VARCHAR(36) NOT NULL REFERENCES document_library_documents(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    model TEXT NOT NULL DEFAULT '',
    started BIGINT NOT NULL DEFAULT 0,
    result TEXT NOT NULL,
    kind VARCHAR(16) NOT NULL
);
CREATE INDEX idx_document_route_history ON document_library_route_runs(tenant_id, document_id, version, started);
INSERT INTO document_library_route_runs (id,tenant_id,document_id,version,result,kind)
SELECT id,tenant_id,id,current_version,routing,'legacy' FROM document_library_documents
WHERE routing <> '' AND recycled_at IS NULL;
